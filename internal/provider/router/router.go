// Package router composes several scene sources behind a single Plex
// provider while keeping each source independently mounted.
//
// Each search is sent to exactly one source. Sources that implement
// provider.MatchClassifier can opt out; the first source that accepts a query
// wins, and a miss from that source is final rather than falling through.
package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// Route pairs a source with the stable name used to prefix its rating keys.
type Route struct {
	Name   string
	Source provider.SceneSource

	// MatchClassifier explicitly supplies match classification. When nil, the
	// router uses Source if it implements provider.MatchClassifier. A source
	// that implements both can be passed once for Source and reused here.
	MatchClassifier provider.MatchClassifier
}

// NewRoute creates a new Route.
func NewRoute(name string, source provider.SceneSource, matchClassifier provider.MatchClassifier) Route {
	return Route{
		Name:            name,
		Source:          source,
		MatchClassifier: matchClassifier,
	}
}

// GetCollectionChildren implements provider.CollectionSource by delegating to
// routes that implement it; returned scenes are prefixed like search results.
func (s *Source) GetCollectionChildren(ctx context.Context, id string, limit, page int) (scene.SearchResult, bool, error) {
	for _, route := range s.routes {
		cs, ok := route.Source.(provider.CollectionSource)
		if !ok {
			continue
		}
		result, found, err := cs.GetCollectionChildren(ctx, id, limit, page)
		if err != nil {
			return scene.SearchResult{}, false, err
		}
		if !found {
			continue
		}
		scenes := make([]scene.Scene, 0, len(result.Scenes))
		for _, sc := range result.Scenes {
			if strings.TrimSpace(sc.GUID) == "" {
				continue
			}
			sc.GUID = s.ratingKey(route.Name, sc.GUID)
			scenes = append(scenes, sc)
		}
		result.Scenes = scenes

		return result, true, nil
	}

	return scene.SearchResult{}, false, nil
}

// Source is a SceneSource that delegates to one of several routes.
//
// Rating keys returned by SearchScenes are prefixed with the route name, so
// GetSceneByID can send a later metadata refresh back to the source that
// produced the scene. Prefixing is scoped to this combined provider; the
// individual providers keep their native rating keys.
type Source struct {
	routes []Route
	names  map[string]int
	logger *slog.Logger
}

// NewSource constructs a router. Routes are matched in order. Put specific
// classifiers first and a catch-all last. Every route needs a unique,
// rating-key-safe name (letters, digits, underscores) and a non-nil source.
func NewSource(logger *slog.Logger, routes ...Route) (*Source, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if len(routes) == 0 {
		return nil, errors.New("router: at least one route is required")
	}

	names := make(map[string]int, len(routes))
	for i := range routes {
		routes[i].Name = strings.TrimSpace(routes[i].Name)
		if routes[i].Name == "" {
			return nil, fmt.Errorf("router: route %d has an empty name", i)
		}
		if !validRouteName(routes[i].Name) {
			return nil, fmt.Errorf("router: route name %q may only contain letters, digits, and underscores", routes[i].Name)
		}
		if routes[i].Source == nil {
			return nil, fmt.Errorf("router: route %q has a nil source", routes[i].Name)
		}

		key := strings.ToLower(routes[i].Name)
		if _, ok := names[key]; ok {
			return nil, fmt.Errorf("router: duplicate route name %q", routes[i].Name)
		}
		names[key] = i
	}

	return &Source{routes: routes, names: names, logger: logger}, nil
}

func validRouteName(name string) bool {
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			continue
		}

		return false
	}

	return true
}

// SearchScenes implements provider.SceneSource.
func (s *Source) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	route, ok := s.routeFor(q)
	if !ok {
		s.logger.Debug("router: no source accepts query", "title", q.Title, "filename", q.Filename, "guid", q.Guid)

		return scene.SearchResult{}, false, nil
	}

	s.logger.Debug("router: routing search", "source", route.Name, "title", q.Title, "filename", q.Filename, "guid", q.Guid)
	result, _, err := route.Source.SearchScenes(ctx, q)
	if err != nil {
		return scene.SearchResult{}, false, err
	}

	scenes := make([]scene.Scene, 0, len(result.Scenes))
	for _, sc := range result.Scenes {
		if strings.TrimSpace(sc.GUID) == "" {
			s.logger.Debug("router: dropping scene with empty guid", "source", route.Name, "title", sc.Title)

			continue
		}
		sc.GUID = s.ratingKey(route.Name, sc.GUID)
		scenes = append(scenes, sc)
	}
	result.Scenes = scenes
	found := len(scenes) > 0

	s.logger.Debug("router: search complete", "source", route.Name, "scenes", len(scenes), "total", result.Total, "found", found)

	return result, found, nil
}

// GetSceneByID implements provider.SceneSource. Prefixed keys go to the named
// route; bare keys are tried in route order for compatibility. The requested
// key is preserved for Plex metadata addressing.
func (s *Source) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return scene.Scene{}, false, nil
	}

	if route, raw, ok := s.parseRatingKey(id); ok {
		s.logger.Debug("router: routing scene lookup", "source", route.Name, "identifier", id, "source_identifier", raw)
		sc, found, err := route.Source.GetSceneByID(ctx, raw)
		if err != nil {
			return scene.Scene{}, false, err
		}
		if !found {
			s.logger.Debug("router: scene not found in routed source", "source", route.Name, "identifier", id)

			return scene.Scene{}, false, nil
		}
		sc.GUID = id

		return sc, true, nil
	}

	for _, route := range s.routes {
		sc, found, err := route.Source.GetSceneByID(ctx, id)
		if err != nil {
			return scene.Scene{}, false, err
		}
		if !found {
			continue
		}
		s.logger.Debug("router: resolved unprefixed scene", "source", route.Name, "identifier", id)
		sc.GUID = id

		return sc, true, nil
	}

	return scene.Scene{}, false, nil
}

// routeFor chooses a source. Classifiers are considered in route order; only
// after no classifier accepts do catch-all sources get a turn.
func (s *Source) routeFor(q scene.SearchQuery) (Route, bool) {
	// A previously identified source wins even if a retry simplifies the
	// title or drops folder hints. This preserves scene source fidelity.
	if hint := strings.ToLower(strings.TrimSpace(q.SourceHint)); hint != "" {
		if idx, ok := s.names[hint]; ok {
			return s.routes[idx], true
		}
	}

	for _, route := range s.routes {
		classifier, ok := matcherFor(route)
		if !ok {
			continue
		}
		if classifier.CanMatch(q) {
			return route, true
		}
	}

	for _, route := range s.routes {
		if _, ok := matcherFor(route); ok {
			continue
		}

		return route, true
	}

	return Route{}, false
}

func matcherFor(route Route) (provider.MatchClassifier, bool) {
	if route.MatchClassifier != nil {
		return route.MatchClassifier, true
	}
	if classifier, ok := route.Source.(provider.MatchClassifier); ok {
		return classifier, true
	}

	return nil, false
}

func (s *Source) parseRatingKey(id string) (Route, string, bool) {
	name, raw, ok := strings.Cut(id, "-")
	if !ok || raw == "" {
		return Route{}, "", false
	}

	idx, ok := s.names[strings.ToLower(name)]
	if !ok {
		return Route{}, "", false
	}

	return s.routes[idx], raw, true
}

func (s *Source) ratingKey(routeName, sourceID string) string {
	return routeName + "-" + sourceID
}

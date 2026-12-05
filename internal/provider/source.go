package provider

import (
	"context"
	"fmt"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// SceneSource is a backend that can find scene metadata.
//
// The design treats "not found" as a first-class outcome, distinct from an
// error, so callers can fall through to other sources. In particular:
//
//   - SearchScenes returns (result, found, error). found reports whether the
//     source produced at least one match; a source that simply has no matching
//     scene returns found=false with a nil error.
//   - GetSceneByID returns (scene, found, error) with the same convention: a
//     source that does not know an identifier returns found=false, nil error.
//
// An error means the source could not answer (transport failure, upstream
// error, malformed response), not that nothing matched.
//
// Implementations MUST return scenes with a non-empty scene.Scene.GUID; scenes
// without a stable source id are dropped (reported as not found) rather than
// emitted. No API-specific "slug" fallback is used.
type SceneSource interface {
	// SearchScenes searches for scenes matching q. found is true when at
	// least one scene was returned.
	SearchScenes(ctx context.Context, q scene.SearchQuery) (result scene.SearchResult, found bool, err error)

	// GetSceneByID retrieves a single scene by the source's scene GUID.
	// found is true when a scene was returned.
	GetSceneByID(ctx context.Context, id string) (sc scene.Scene, found bool, err error)
}

// MatchClassifier is optionally implemented by a SceneSource that only handles
// a subset of match queries. A classifier that reports CanMatch=false must
// return no results for that query without an upstream lookup. Sources that
// support everything can simply not implement this interface, or implement
// CanMatch returning true.
type MatchClassifier interface {
	CanMatch(q scene.SearchQuery) bool
}

// FallthroughSceneSource is a SceneSource implementation that returns the first
// result from a given set of scene sources that match the given input.
type FallthroughSceneSource struct {
	sceneSources []SceneSource
}

// NewFallthroughSceneSource creates a new instance of FallthroughSceneSource.
func NewFallthroughSceneSource(sceneSources ...SceneSource) *FallthroughSceneSource {
	sourcesCopy := make([]SceneSource, len(sceneSources))
	copy(sourcesCopy, sceneSources)

	return &FallthroughSceneSource{
		sceneSources: sourcesCopy,
	}
}

func (f *FallthroughSceneSource) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	for _, sceneSource := range f.sceneSources {
		result, found, err := sceneSource.SearchScenes(ctx, q)
		if err != nil {
			return scene.SearchResult{}, false, fmt.Errorf("failed to search scenes with fallthrough: %w", err)
		} else if found {
			return result, true, nil
		}
	}

	return scene.SearchResult{}, false, nil
}

func (f *FallthroughSceneSource) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	for _, sceneSource := range f.sceneSources {
		result, found, err := sceneSource.GetSceneByID(ctx, id)
		if err != nil {
			return scene.Scene{}, false, fmt.Errorf("failed to retrieve scene by ID '%s' with fallthrough: %w", id, err)
		} else if found {
			return result, true, nil
		}
	}

	return scene.Scene{}, false, nil
}

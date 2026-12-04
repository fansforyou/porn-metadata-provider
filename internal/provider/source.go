package provider

import (
	"context"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// SceneSource is a backend that can find scene metadata.
//
// The design treats "not found" as a first-class outcome, distinct from an
// error, so callers can fall through to other sources. In particular:
//
//   - SearchScenes returns (result, found, error). found reports whether the
//     source produced at least one match; a source that simply has no matching
//     scene returns found=false with a nil error. A chain (see Chain) can then
//     ask the next source instead of failing.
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
	// Name identifies the source (e.g. "porndb"). Services use it as the
	// URL path segment when the provider is mounted at a prefix.
	Name() string

	// Identifier is the Plex provider identifier (GUID scheme) supplied by
	// this source, e.g. "tv.plex.agents.custom.fansforyou.porndb". It MUST be
	// non-empty.
	Identifier() string

	// Title is the human-readable Plex provider title supplied by this
	// source. It MUST be non-empty.
	Title() string

	// SearchScenes searches for scenes matching q. found is true when at
	// least one scene was returned.
	SearchScenes(ctx context.Context, q scene.SearchQuery) (result scene.SearchResult, found bool, err error)

	// GetSceneByID retrieves a single scene by the source's scene GUID.
	// found is true when a scene was returned.
	GetSceneByID(ctx context.Context, id string) (sc scene.Scene, found bool, err error)
}

// Chain combines multiple SceneSources, trying them in order.
//
// A later source is only consulted when earlier sources report found=false.
// A source that returns an error is skipped (the error is remembered) so that
// another source can still match; if no source produces a result, the first
// remembered error is returned. When every source reports not-found, found is
// false with a nil error.
type Chain []SceneSource

// Name implements SceneSource, using the first source's name. A chain is one
// logical provider, so its identity comes from its primary source.
func (c Chain) Name() string {
	if len(c) == 0 {
		return "chain"
	}

	return c[0].Name()
}

// Identifier implements SceneSource, using the first source's identifier.
func (c Chain) Identifier() string {
	if len(c) == 0 {
		return ""
	}

	return c[0].Identifier()
}

// Title implements SceneSource, using the first source's title.
func (c Chain) Title() string {
	if len(c) == 0 {
		return ""
	}

	return c[0].Title()
}

// SearchScenes implements SceneSource, returning the first source's found
// result.
func (c Chain) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	var (
		firstErr   error
		firstRes   scene.SearchResult
		haveResult bool
	)
	for _, src := range c {
		res, found, err := src.SearchScenes(ctx, q)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}

			continue
		}
		if found {
			return res, true, nil
		}
		if !haveResult {
			// Preserve known totals for empty pages (e.g. deep paging) so a
			// single-source chain does not turn a valid empty page into a
			// total-less "no match".
			firstRes = res
			haveResult = true
		}
	}
	if firstErr != nil {
		return scene.SearchResult{}, false, firstErr
	}

	return firstRes, false, nil
}

// GetSceneByID implements SceneSource, returning the first source's found
// result.
func (c Chain) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	var firstErr error
	for _, src := range c {
		sc, found, err := src.GetSceneByID(ctx, id)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}

			continue
		}
		if found {
			return sc, true, nil
		}
	}
	if firstErr != nil {
		return scene.Scene{}, false, firstErr
	}

	return scene.Scene{}, false, nil
}

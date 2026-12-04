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

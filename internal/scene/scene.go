// Package scene defines the provider-agnostic scene domain model.
//
// Metadata backends (The PornDB, PMVHaven, ...) translate their native
// resources into these types; the Plex layer consumes only this model. Keeping
// this separate from any one backend's API types lets additional scene sources
// be added without touching Plex output.
package scene

import (
	"net/url"
	"time"
)

// Scene is a single video scene.
type Scene struct {
	// GUID is the source-unique identifier (e.g. a The PornDB UUID). It is
	// opaque to the Plex layer apart from being used as the Plex ratingKey.
	//
	// REQUIRED: every scene produced by a SceneSource must have a non-empty
	// GUID; sources that cannot provide a stable id should not emit the
	// scene. The id must already be a valid Plex ratingKey: ASCII letters,
	// numbers, dashes and underscores only. The provider drops scenes whose
	// id would otherwise be rewritten, because the rewritten key could not be
	// resolved back to the source id for metadata lookups.
	GUID string
	// Title is the scene title shown by Plex.
	Title string
	// ExternalGUID is a provider-agnostic external identifier mapping in
	// "provider://id" form (e.g. "porndb://external/30668"), if provided.
	// The source constructs it; the Plex layer emits it verbatim and stays
	// ignorant of any particular provider's id scheme. Nil means absent.
	ExternalGUID *string
	// Description is the scene synopsis, if any.
	Description *string
	// Site is the studio/site/network that produced the scene, if any.
	Site *Site
	// Date is the scene's release date, if known. Nil means unknown.
	Date *time.Time
	// Duration is the scene's runtime, if known. Nil means unknown.
	Duration *time.Duration
	// PosterURL is the primary cover image (typically poster/portrait art),
	// if any. It maps to the Plex "thumb" and coverPoster image.
	PosterURL *url.URL
	// BackgroundURL is the wide background/fanart image, if any. It maps to
	// the Plex "art" field and a background image.
	BackgroundURL *url.URL
	// BackImageURL is a back-cover image, if any. It maps to an additional
	// background image.
	BackImageURL *url.URL
	// ExtraImageURLs are any additional artwork URLs, exposed as extra
	// background images.
	ExtraImageURLs []*url.URL
	// Performers are the people who appear in the scene.
	Performers []Performer
	// Tags are genre/category labels.
	Tags []string
	// Directors are the scene's directors.
	Directors []Person
	// Collections are collections this scene belongs to, if any.
	Collections []Collection
}

// Collection is a named grouping a scene belongs to (mapped to a Plex
// collection membership).
type Collection struct {
	// Name is the collection display name.
	Name string
}

// Performer is a person who appears in a scene.
type Performer struct {
	// Name is the performer's display name.
	Name string
	// Character is the credited "as" name when it differs from Name, if any.
	// Plex renders it as the cast member's role. Nil means absent.
	Character *string
	// ImageURL is the performer's primary (typically full-body) image, if
	// any.
	ImageURL *url.URL
	// ThumbnailURL is a thumbnail-sized version of the performer image, if
	// any.
	ThumbnailURL *url.URL
	// FaceURL is a face/headshot crop of the performer, if any. Plex prefers
	// it over ThumbnailURL and ImageURL for the cast thumb.
	FaceURL *url.URL
}

// Person is a credited person.
type Person struct {
	// Name is the credited person's display name.
	Name string
	// FaceURL is a face/headshot or profile picture for the credited person, if any.
	FaceURL *url.URL
}

// Site is a studio / site / network.
type Site struct {
	// Name is the studio/site/network display name.
	Name string
}

// SearchQuery describes a scene search. Fields are best-effort hints; sources
// use what they support.
type SearchQuery struct {
	// Title is the scene title to search for; empty means no title hint.
	Title string
	// RawTitle is the original, untransformed search title as submitted by
	// the caller, before any query normalization. Sources that need to parse
	// the original string should prefer it over Title. Empty means absent.
	RawTitle string
	// Year restricts results to a release year, if > 0.
	Year int
	// Filename is the underlying media file name, if any (already reduced to a
	// base name by the caller or provided raw; sources should tolerate raw).
	Filename string
	// Guid is an external identifier hint for the source (for example an
	// external provider URL); it is not a direct scene id unless the caller
	// scopes it to the source's own GUID scheme.
	Guid string
	// Limit caps the number of results returned; 0 means source default.
	Limit int
	// Page is a 1-based page number; 0 means first page.
	Page int
	// SourceHint names a preferred source for this query when known (for
	// example "onlyfans", "pmvhaven", "porndb"). It preserves scene source
	// fidelity across retries where title/folder hints may be simplified.
	SourceHint string
}

// SearchResult is the outcome of a scene search.
type SearchResult struct {
	// Scenes are the matching scenes, best first.
	Scenes []Scene
	// Total is the total number of matches available across pages, if known.
	Total int
}

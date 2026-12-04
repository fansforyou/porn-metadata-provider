// Package plex defines the Plex Media Provider API data model.
//
// The shapes mirror the Plex Media Provider specification documented in
// docs/MediaProvider.md, docs/Metadata.md and docs/API Endpoints.md of the
// reference TMDB example provider.
package plex

// Metadata type strings.
const (
	TypeMovie      = "movie"
	TypeShow       = "show"
	TypeSeason     = "season"
	TypeEpisode    = "episode"
	TypeCollection = "collection"
)

// Numeric metadata type values used in match requests and Types.
const (
	MetadataTypeMovie      = 1
	MetadataTypeShow       = 2
	MetadataTypeSeason     = 3
	MetadataTypeEpisode    = 4
	MetadataTypeCollection = 18
)

// Feature types.
const (
	FeatureMetadata   = "metadata"
	FeatureMatch      = "match"
	FeatureCollection = "collection"
)

// ContentRatingAdult is the Plex content rating used for adult titles.
const ContentRatingAdult = "XXX"

// MediaProvider is the root object describing a metadata provider.
type MediaProvider struct {
	Identifier string         `json:"identifier"`
	Title      string         `json:"title"`
	Version    string         `json:"version,omitempty"`
	Types      []ProviderType `json:"Types"`
	Feature    []Feature      `json:"Feature"`
}

// MediaProviderResponse wraps a MediaProvider.
type MediaProviderResponse struct {
	MediaProvider MediaProvider `json:"MediaProvider"`
}

// ProviderType declares one supported metadata type.
type ProviderType struct {
	Type   int      `json:"type"`
	Scheme []Scheme `json:"Scheme"`
}

// Scheme declares a GUID scheme.
type Scheme struct {
	Scheme string `json:"scheme"`
}

// Feature declares an API feature.
type Feature struct {
	Type string `json:"type"`
	Key  string `json:"key"`
}

// MediaContainer wraps metadata responses.
type MediaContainer struct {
	Offset     int        `json:"offset"`
	TotalSize  int        `json:"totalSize"`
	Identifier string     `json:"identifier"`
	Size       int        `json:"size"`
	Metadata   []Metadata `json:"Metadata,omitempty"`
	Image      []Image    `json:"Image,omitempty"`
}

// Metadata is a Plex metadata item. Only fields relevant for this provider
// (movie type) are modelled; optional fields are omitted when empty.
type Metadata struct {
	RatingKey string `json:"ratingKey"`
	Key       string `json:"key"`
	Guid      string `json:"guid"`
	Type      string `json:"type"`
	Title     string `json:"title"`

	// GuidArray holds external identifier mappings (Plex "Guid" array).
	GuidArray []Guid `json:"Guid,omitempty"`

	OriginalTitle string `json:"originalTitle,omitempty"`
	TitleSort     string `json:"titleSort,omitempty"`
	Summary       string `json:"summary,omitempty"`
	Tagline       string `json:"tagline,omitempty"`
	Studio        string `json:"studio,omitempty"`

	OriginallyAvailableAt string `json:"originallyAvailableAt,omitempty"`
	Year                  int    `json:"year,omitempty"`

	// Duration in milliseconds.
	Duration int `json:"duration,omitempty"`

	Thumb string `json:"thumb,omitempty"`
	Art   string `json:"art,omitempty"`

	ContentRating string `json:"contentRating,omitempty"`
	IsAdult       bool   `json:"isAdult,omitempty"`

	Image       []Image      `json:"Image,omitempty"`
	Genre       []Tag        `json:"Genre,omitempty"`
	Country     []Tag        `json:"Country,omitempty"`
	Role        []Person     `json:"Role,omitempty"`
	Director    []Person     `json:"Director,omitempty"`
	Producer    []Person     `json:"Producer,omitempty"`
	Writer      []Person     `json:"Writer,omitempty"`
	StudioArray []Tag        `json:"Studio,omitempty"`
	Rating      []Rating     `json:"Rating,omitempty"`
	Collection  []Collection `json:"Collection,omitempty"`
	Similar     []Similar    `json:"Similar,omitempty"`
}

// Image is an image asset.
type Image struct {
	Type string `json:"type"` // background, backgroundSquare, clearLogo, coverPoster, snapshot
	URL  string `json:"url"`
	Alt  string `json:"alt,omitempty"`
}

// Image types.
const (
	ImageBackground       = "background"
	ImageBackgroundSquare = "backgroundSquare"
	ImageClearLogo        = "clearLogo"
	ImageCoverPoster      = "coverPoster"
	ImageSnapshot         = "snapshot"
)

// Tag is a simple named tag (Genre, Country, Studio...).
type Tag struct {
	Tag         string `json:"tag"`
	OriginalTag string `json:"originalTag,omitempty"`
}

// Guid is an external identifier mapping ("provider://id").
type Guid struct {
	ID string `json:"id"`
}

// Person is a cast/crew member.
type Person struct {
	Tag   string `json:"tag"`
	Thumb string `json:"thumb,omitempty"`
	Role  string `json:"role,omitempty"`
	Order int    `json:"order,omitempty"`
}

// Rating is a rating entry.
type Rating struct {
	Image string  `json:"image"`
	Type  string  `json:"type"` // audience or critic
	Value float64 `json:"value"`
}

// Collection is a collection a movie belongs to.
type Collection struct {
	Guid    string `json:"guid"`
	Key     string `json:"key"`
	Tag     string `json:"tag"`
	Summary string `json:"summary,omitempty"`
	Art     string `json:"art,omitempty"`
	Thumb   string `json:"thumb,omitempty"`
}

// Similar is a similar title reference.
type Similar struct {
	Guid string `json:"guid"`
	Tag  string `json:"tag,omitempty"`
}

// MatchRequest is the body of a match feature request.
type MatchRequest struct {
	Type             int    `json:"type"`
	Title            string `json:"title,omitempty"`
	ParentTitle      string `json:"parentTitle,omitempty"`
	GrandparentTitle string `json:"grandparentTitle,omitempty"`
	IncludeChildren  int    `json:"includeChildren,omitempty"`
	EpisodeOrder     string `json:"episodeOrder,omitempty"`
	Year             int    `json:"year,omitempty"`
	Guid             string `json:"guid,omitempty"`
	Index            int    `json:"index,omitempty"`
	ParentIndex      int    `json:"parentIndex,omitempty"`
	Filename         string `json:"filename,omitempty"`
	Date             string `json:"date,omitempty"`
	Manual           int    `json:"manual,omitempty"`
	IncludeAdult     int    `json:"includeAdult,omitempty"`
}

// Paging holds X-Plex-Container-* parameters.
type Paging struct {
	// Start is 0-based internally; Plex media providers send a 1-based start
	// which is normalized by the caller.
	Start int
	Size  int
}

package provider

import (
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/fansforyou/porn-metadata-provider/internal/plex"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// MetadataKeyPrefix is the path prefix for metadata retrieval keys. It is the
// same path the metadata feature is mounted at.
const MetadataKeyPrefix = MetadataFeaturePath

// CollectionsKeyPrefix is the path prefix for collection retrieval keys.
const CollectionsKeyPrefix = "/library/collections"

// CollectionRatingKey returns a rating-key-safe id for a collection name.
func CollectionRatingKey(name string) string {
	slug := strings.ToLower(strings.TrimSpace(name))
	slug = strings.Trim(sanitizeRatingKey(slug), "-")
	if slug == "" {
		slug = "collection"
	}

	return "collection-" + slug
}

// SceneRatingKey returns a sanitized Plex ratingKey for a scene.
//
// Plex ratingKeys may only contain ASCII letters, numbers, dashes and
// underscores. The PornDB id (UUID) already satisfies this; anything else is
// sanitized defensively. Callers must reject scenes whose id would change,
// because the sanitized key would not resolve back to the source id.
func SceneRatingKey(sc scene.Scene) string {
	// sc.GUID is required to be non-empty; no API-specific slug fallback.
	return sanitizeRatingKey(strings.TrimSpace(sc.GUID))
}

var ratingKeyInvalid = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func sanitizeRatingKey(s string) string {
	s = ratingKeyInvalid.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")

	return s
}

// SceneGuid returns the Plex GUID for a scene.
func SceneGuid(identifier, ratingKey string) string {
	return identifier + "://" + plex.TypeMovie + "/" + ratingKey
}

// SceneToPlexMatch maps a scene to a Plex match result. Plex imports the match
// title directly, so it must be the canonical scene title rather than a
// display-only variant such as "Title by Artist".
func SceneToPlexMatch(sc scene.Scene, identifier string, logger *slog.Logger) plex.Metadata {
	return SceneToPlexMetadata(sc, identifier, logger)
}

// SceneToPlexMetadata maps a scene.Scene to a Plex movie Metadata object.
// The key is relative to the provider root URL configured in Plex, so it does
// not include the provider's mount prefix. An optional logger receives debug
// diagnostics about performer picture mapping.
func SceneToPlexMetadata(sc scene.Scene, identifier string, logger *slog.Logger) plex.Metadata {
	ratingKey := SceneRatingKey(sc)
	title := sc.Title
	if title == "" {
		title = "(untitled scene)"
	}

	md := plex.Metadata{
		RatingKey: ratingKey,
		Key:       MetadataKeyPrefix + "/" + ratingKey,
		Guid:      SceneGuid(identifier, ratingKey),
		Type:      plex.TypeMovie,
		Title:     title,

		Summary:               stringValue(sc.Description),
		OriginallyAvailableAt: originallyAvailableAt(sc.Date),
		Year:                  yearFromDate(sc.Date),

		Duration: durationMillis(sc.Duration), // Plex duration is milliseconds

		Thumb: urlValue(sc.PosterURL),
		Art:   urlValue(sc.BackgroundURL),

		IsAdult:       true,
		ContentRating: plex.ContentRatingAdult,

		Image: sceneImages(sc, title),
	}

	applySite(&md, sc.Site)
	applyTags(&md, sc.Tags)
	applyPerformers(&md, sc.Performers, logger)
	applyDirectors(&md, sc.Directors)
	applyCollections(&md, sc.Collections, identifier)
	md.GuidArray = sceneGuids(sc, identifier, ratingKey)

	return md
}

// applyCollections maps scene collections to Plex collection memberships.
func applyCollections(md *plex.Metadata, collections []scene.Collection, identifier string) {
	for _, c := range collections {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		key := CollectionRatingKey(name)
		md.Collection = append(md.Collection, plex.Collection{
			Guid: identifier + "://" + plex.TypeCollection + "/" + key,
			Key:  CollectionsKeyPrefix + "/" + key + "/children",
			Tag:  name,
		})
	}
}

func applySite(md *plex.Metadata, site *scene.Site) {
	if site == nil || site.Name == "" {
		return
	}
	md.Studio = site.Name
	md.StudioArray = append(md.StudioArray, plex.Tag{Tag: site.Name})
}

func applyTags(md *plex.Metadata, tags []string) {
	for _, t := range tags {
		if t == "" {
			continue
		}
		md.Genre = append(md.Genre, plex.Tag{Tag: t})
	}
}

func applyPerformers(md *plex.Metadata, performers []scene.Performer, logger *slog.Logger) {
	for i, p := range performers {
		face := urlValue(p.FaceURL)
		thumbnail := urlValue(p.ThumbnailURL)
		image := urlValue(p.ImageURL)
		// Plex prefers a face/headshot crop, then a thumbnail, then the
		// full image; with none of these the cast entry has no picture.
		thumb := firstNonEmpty(face, thumbnail, image)

		logger.Debug("provider: performer picture mapped",
			"scene", md.RatingKey,
			"name", p.Name,
			"face", face,
			"thumbnail", thumbnail,
			"image", image,
			"thumb_source", performerThumbSource(face, thumbnail, image),
			"thumb", thumb,
			"has_picture", thumb != "",
		)
		if p.Name == "" {
			logger.Debug("provider: performer has no name; cast entry will render without a tag",
				"scene", md.RatingKey, "order", i+1)
		}
		if thumb == "" {
			logger.Debug("provider: performer has no picture; no face/thumbnail/image URL survived mapping",
				"scene", md.RatingKey, "name", p.Name, "order", i+1)
		}

		character := ""
		if p.Character != nil {
			character = strings.TrimSpace(*p.Character)
		}

		md.Role = append(md.Role, plex.Person{
			Tag:   p.Name,
			Role:  character,
			Thumb: thumb,
			Order: i + 1,
		})
	}
}

// performerThumbSource reports which field a cast thumb would be taken from.
func performerThumbSource(face, thumbnail, image string) string {
	switch {
	case face != "":
		return "face"
	case thumbnail != "":
		return "thumbnail"
	case image != "":
		return "image"
	default:
		return "none"
	}
}

func applyDirectors(md *plex.Metadata, directors []scene.Person) {
	for _, d := range directors {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		md.Director = append(md.Director, plex.Person{
			Tag:   name,
			Thumb: urlValue(d.FaceURL),
			Role:  "Director",
		})
	}
}

// sceneGuids builds the Plex "Guid" external-identifier array. Our own scheme
// is included so consumers can round-trip back to this provider. Only
// provider-scoped GUIDs are emitted for the scene itself; the external GUID is
// an informational cross-provider hint.
func sceneGuids(sc scene.Scene, identifier, ratingKey string) []plex.Guid {
	guids := []plex.Guid{{ID: SceneGuid(identifier, ratingKey)}}
	if sc.ExternalGUID != nil {
		guids = append(guids, plex.Guid{ID: *sc.ExternalGUID})
	}

	return guids
}

func sceneImages(sc scene.Scene, title string) []plex.Image {
	var imgs []plex.Image
	seen := map[string]bool{}
	add := func(typ, url string) {
		if url == "" || seen[typ+"|"+url] {
			return
		}
		seen[typ+"|"+url] = true
		imgs = append(imgs, plex.Image{Type: typ, URL: url, Alt: title})
	}
	add(plex.ImageCoverPoster, urlValue(sc.PosterURL))
	add(plex.ImageBackground, urlValue(sc.BackgroundURL))
	add(plex.ImageBackground, urlValue(sc.BackImageURL))
	for _, u := range sc.ExtraImageURLs {
		add(plex.ImageBackground, urlValue(u))
	}

	return imgs
}

func originallyAvailableAt(date *time.Time) string {
	if date == nil || date.IsZero() {
		return ""
	}

	return date.Format("2006-01-02")
}

func yearFromDate(date *time.Time) int {
	if date == nil || date.IsZero() {
		return 0
	}

	return date.Year()
}

func durationMillis(d *time.Duration) int {
	if d == nil {
		return 0
	}

	return int(d.Milliseconds())
}

func urlValue(u *url.URL) string {
	if u == nil {
		return ""
	}

	return u.String()
}

func stringValue(p *string) string {
	if p == nil {
		return ""
	}

	return *p
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}

	return ""
}

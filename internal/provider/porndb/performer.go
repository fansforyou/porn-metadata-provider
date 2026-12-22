package porndb

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
	pmpurl "github.com/fansforyou/porn-metadata-provider/internal/url"
)

// PerformerResolver separates performer resolution from scene mapping: it
// turns a scene-embedded PornDB performer into a scene.Performer, performing
// any needed full-performer lookup and picture backfill. Implementations can
// be injected; NewSource takes a PerformerResolver.
type PerformerResolver interface {
	// ResolvePerformer maps one PornDB performer, returning ok=false when it
	// must be dropped. A returned error drops just that performer.
	ResolvePerformer(ctx context.Context, p openapi.PerformerResource) (scene.Performer, bool, error)
}

// PerformerLookup fetches a full PornDB performer resource by identifier
// (slug, id, or uuid). This is the seam for plugging in caching: a
// caching PerformerLookup can wrap another PerformerLookup (see
// CachingPerformerLookup). A not-found lookup returns ok=false; an error is
// surfaced but does not drop the performer.
type PerformerLookup interface {
	GetPerformer(ctx context.Context, identifier string) (openapi.PerformerResource, bool, error)
}

// pornDBPerformerResolver is the default PerformerResolver, backed by a
// PerformerLookup against The PornDB API.
type pornDBPerformerResolver struct {
	logger *slog.Logger
	lookup PerformerLookup
}

// NewPornDBPerformerResolver builds a PerformerResolver using the given
// PerformerLookup. logger must be non-nil. Inject a caching PerformerLookup
// here (or wrap the resulting PerformerResolver) for follow-up caching.
func NewPornDBPerformerResolver(logger *slog.Logger, lookup PerformerLookup) PerformerResolver {
	return &pornDBPerformerResolver{logger: logger, lookup: lookup}
}

// openAPIPerformerLookup implements PerformerLookup using the generated
// PornDB OpenAPI client.
type openAPIPerformerLookup struct {
	client Client
	logger *slog.Logger
}

// NewOpenAPIPerformerLookup builds a PerformerLookup backed by a PornDB
// OpenAPI client. logger must be non-nil.
func NewOpenAPIPerformerLookup(client Client, logger *slog.Logger) PerformerLookup {
	return openAPIPerformerLookup{client: client, logger: logger}
}

// GetPerformer implements PerformerLookup via GET /performers/{identifier}.
// When direct identifier lookup finds no match, GET /performers can find a
// canonical performer whose per-site name matches identifier.
func (l openAPIPerformerLookup) GetPerformer(ctx context.Context, identifier string) (openapi.PerformerResource, bool, error) {
	performer, found, err := l.getPerformerDirect(ctx, identifier)
	if err != nil || found {
		return performer, found, err
	}

	return l.getPerformerBySiteMatch(ctx, identifier)
}

func (l openAPIPerformerLookup) getPerformerDirect(ctx context.Context, identifier string) (openapi.PerformerResource, bool, error) {
	res, err := l.client.GetPerformer(ctx, openapi.GetPerformerParams{Identifier: identifier})
	if err != nil {
		l.logger.Debug("porndb: performer lookup request error", "identifier", identifier, "err", err)

		return openapi.PerformerResource{}, false, err
	}
	ok, isOK := res.(*openapi.GetPerformerOK)
	if !isOK || ok == nil {
		l.logger.Debug("porndb: performer lookup non-OK response",
			"identifier", identifier, "is_ok", isOK, "response_type", responseTypeName(res))

		return openapi.PerformerResource{}, false, nil
	}
	data, found := ok.Data.Get()
	if !found {
		l.logger.Debug("porndb: performer lookup response has no data", "identifier", identifier, "data_set", ok.Data.Set)

		return openapi.PerformerResource{}, false, nil
	}

	return data, true, nil
}

func (l openAPIPerformerLookup) getPerformerBySiteMatch(ctx context.Context, identifier string) (openapi.PerformerResource, bool, error) {
	name := strings.TrimSpace(identifier)
	if name == "" {
		return openapi.PerformerResource{}, false, nil
	}

	res, err := l.client.ListPerformers(ctx, openapi.ListPerformersParams{
		Q:       openapi.NewOptString(name),
		PerPage: openapi.NewOptInt(20),
	})
	if err != nil {
		l.logger.Debug("porndb: per-site performer search failed; keeping no match", "name", name, "err", err)

		return openapi.PerformerResource{}, false, err
	}
	if res == nil {
		return openapi.PerformerResource{}, false, nil
	}

	var match *openapi.PerformerResource
	for i := range res.Data {
		performer := res.Data[i]
		if !hasMatchingSitePerformer(performer.SitePerformers.Value, name) {
			continue
		}
		if match != nil {
			l.logger.Debug("porndb: per-site performer match is ambiguous; keeping no match",
				"name", name,
				"first_canonical", optStr(match.Name),
				"first_slug", optStr(match.Slug),
				"second_canonical", optStr(performer.Name),
				"second_slug", optStr(performer.Slug),
			)

			return openapi.PerformerResource{}, false, nil
		}

		p := performer
		match = &p
	}

	if match == nil {
		return openapi.PerformerResource{}, false, nil
	}

	l.logger.Debug("porndb: per-site performer match resolved canonical performer",
		"name", name, "canonical", optStr(match.Name), "slug", optStr(match.Slug))

	return *match, true, nil
}

func hasMatchingSitePerformer(sitePerformers []openapi.PerformerSiteResource, query string) bool {
	query = strings.TrimSpace(query)
	if query == "" {
		return false
	}

	for _, sitePerformer := range sitePerformers {
		if strings.EqualFold(strings.TrimSpace(optStr(sitePerformer.Name)), query) {
			return true
		}
	}

	return false
}

// ResolvePerformer maps one PornDB performer, returning ok=false when it must
// be dropped. Debug logs record the raw picture fields and why a performer or
// picture may be lost. When no usable picture survives mapping the scene
// payload, a full performer lookup is performed to backfill picture details.
func (r *pornDBPerformerResolver) ResolvePerformer(ctx context.Context, p openapi.PerformerResource) (scene.Performer, bool, error) {
	name := strings.TrimSpace(optStr(p.Name))
	if name == "" {
		name = strings.TrimSpace(optStr(p.FullName))
	}

	rawFace := strings.TrimSpace(optNilStr(p.Face))
	rawImage := strings.TrimSpace(optNilStr(p.Image))
	rawThumbnail := strings.TrimSpace(optNilStr(p.Thumbnail))

	logPerformerReceived(r.logger, p, name, rawFace, rawImage, rawThumbnail)

	if name == "" {
		// A performer with no name cannot render a cast entry; any
		// picture on it is lost.
		r.logger.Debug("porndb: dropping performer with no name; picture lost",
			"face", rawFace, "image", rawImage, "thumbnail", rawThumbnail,
			"has_picture", rawFace != "" || rawImage != "" || rawThumbnail != "")

		return scene.Performer{}, false, nil
	}

	pics := r.extractPerformerPictures(name, p)
	displayName := r.resolvePerformerDisplayName(ctx, name, p, &pics)

	if !pics.any() {
		r.logger.Debug("porndb: performer has no usable picture URL", "name", name)
	}

	return scene.Performer{
		Name:         displayName,
		Character:    performerCharacterName(p, name, displayName),
		ImageURL:     pics.image,
		ThumbnailURL: pics.thumbnail,
		FaceURL:      pics.face,
	}, true, nil
}

// performerCharacterName returns the site-credited "as" name when it is a
// shortened form of the canonical parent name, e.g. "Abella" when the display
// name is "Abella Danger". Numeric disambiguation suffixes are not credited as
// character names.
func performerCharacterName(p openapi.PerformerResource, name, displayName string) *string {
	if displayName == name {
		return nil
	}
	if _, ok := canonicalNameExtension(name, canonicalParentName(p)); !ok {
		return nil
	}

	character := name

	return &character
}

// resolvePerformerDisplayName returns the mapped name, performing a full
// lookup when picture data is missing or an attached numeric site suffix may
// have a cleaner canonical alias.
func (r *pornDBPerformerResolver) resolvePerformerDisplayName(ctx context.Context, name string, p openapi.PerformerResource, pics *performerPictures) string {
	displayName := performerDisplayName(p, name)
	if r.lookup == nil {
		return displayName
	}

	needsAlias := performerNeedsAliasLookup(p, name)
	if !needsAlias && pics.any() {
		return displayName
	}

	full, found := r.backfillPerformerPictures(ctx, name, p, pics)
	if !found || !needsAlias {
		return displayName
	}
	if alias := performerAliasDisplayName(p, full); alias != "" {
		return alias
	}

	return displayName
}

// trailingNumericDisambiguation matches a whitespace-separated numeric suffix
// PornDB can append to a per-site performer name.
var trailingNumericDisambiguation = regexp.MustCompile(`\s+\d+$`)

// attachedNumericSuffix matches a numeric suffix attached directly to the
// preceding name text, e.g. "Subgirl0831" or "Jack23".
var attachedNumericSuffix = regexp.MustCompile(`^(.+[^\d\s])(\d+)$`)

// performerDisplayName removes a numeric per-site disambiguation suffix only
// when canonical parent data confirms that name itself does not carry that
// number. Legitimate numeric names, numeric characters inside names, and
// attached numeric characters are preserved. When a site uses a shortened
// stage name, the canonical parent name is preferred, e.g. "Abella" for
// "Abella Danger".
func performerDisplayName(p openapi.PerformerResource, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return name
	}

	parentName := canonicalParentName(p)
	if !trailingNumericDisambiguation.MatchString(name) {
		if fullName, ok := canonicalNameExtension(name, parentName); ok {
			return fullName
		}

		return name
	}
	if parentName == "" || strings.EqualFold(parentName, name) {
		return name
	}
	// A site may spell the canonical name with separators, for example
	// "Jack 23" for canonical "Jack23". In that case the number is part
	// of the performer's name, not a disambiguation suffix.
	if performerNameKey(name) == performerNameKey(parentName) {
		return name
	}

	trimmed := strings.TrimSpace(trailingNumericDisambiguation.ReplaceAllString(name, ""))
	if trimmed == "" {
		return name
	}

	return trimmed
}

// canonicalNameExtension returns canonical when name is a complete-word
// prefix of it, e.g. "Abella" for "Abella Danger" or "Malena" for
// "Malena Nazionale". A character-level prefix such as "Ana" for
// "Anastasia" is not enough.
func canonicalNameExtension(name, canonical string) (string, bool) {
	name = strings.TrimSpace(name)
	canonical = strings.TrimSpace(canonical)
	if name == "" || canonical == "" {
		return "", false
	}
	// Numeric names are handled by the disambiguation logic above; never
	// assume that extra words on a parent make a numbered name a shortening.
	if strings.IndexFunc(name, unicode.IsDigit) >= 0 {
		return "", false
	}

	nameWords := strings.Fields(name)
	canonicalWords := strings.Fields(canonical)
	if len(nameWords) >= len(canonicalWords) {
		return "", false
	}

	for i, word := range nameWords {
		if performerNameKey(word) != performerNameKey(canonicalWords[i]) {
			return "", false
		}
	}

	return canonical, true
}

// performerNameKey normalizes a performer name for comparisons that should
// ignore spacing and punctuation but preserve letters and digits.
func performerNameKey(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}

		return -1
	}, name)
}

// attachedNumericBase returns the part of name before a numeric suffix that is
// attached directly to it, e.g. "Subgirl0831" -> "Subgirl". Separated suffixes
// are handled by trailingNumericDisambiguation and are not reported here.
func attachedNumericBase(name string) (string, bool) {
	matches := attachedNumericSuffix.FindStringSubmatch(strings.TrimSpace(name))
	if len(matches) != 3 {
		return "", false
	}

	base := strings.TrimSpace(matches[1])
	if base == "" {
		return "", false
	}

	return base, true
}

// canonicalParentName returns the canonical performer name from a
// scene-embedded per-site performer.
func canonicalParentName(p openapi.PerformerResource) string {
	parent, ok := p.Parent.Get()
	if !ok {
		return ""
	}

	return strings.TrimSpace(optStr(parent.Name))
}

// performerNeedsAliasLookup reports whether the canonical parent name and the
// per-site name both carry the same attached numeric suffix. In that case a
// full performer lookup may expose an alias without the site-specific number.
func performerNeedsAliasLookup(p openapi.PerformerResource, name string) bool {
	parentName := canonicalParentName(p)
	if parentName == "" {
		return false
	}
	if _, ok := attachedNumericBase(parentName); !ok {
		return false
	}
	if _, ok := attachedNumericBase(name); !ok {
		return false
	}

	return performerNameKey(name) == performerNameKey(parentName)
}

// performerAliasDisplayName returns a canonical alias when PornDB's canonical
// performer name carries an attached numeric site suffix, e.g. "Subgirl" for
// "Subgirl0831". It only trusts an alias that exactly matches the base name,
// so legitimate names like "Jack23" remain unchanged when no such alias exists.
func performerAliasDisplayName(p openapi.PerformerResource, full openapi.PerformerResource) string {
	parentName := canonicalParentName(p)
	base, ok := attachedNumericBase(parentName)
	if !ok {
		return ""
	}
	if performerNameKey(optStr(full.Name)) != performerNameKey(parentName) {
		return ""
	}

	aliases, ok := full.Aliases.Get()
	if !ok {
		return ""
	}

	baseKey := performerNameKey(base)
	for _, alias := range aliases {
		alias = strings.TrimSpace(alias)
		if alias != "" && performerNameKey(alias) == baseKey {
			return alias
		}
	}

	return ""
}

// performerPictures holds resolved performer picture URLs.
type performerPictures struct {
	face      *url.URL
	image     *url.URL
	thumbnail *url.URL
}

func (p performerPictures) any() bool {
	return p.face != nil || p.image != nil || p.thumbnail != nil
}

// extractPerformerPictures resolves usable picture URLs from a performer
// resource. A scene-embedded `posters` entry is used for `image` when no
// explicit image is set. Invalid URLs are dropped and logged.
func (r *pornDBPerformerResolver) extractPerformerPictures(name string, p openapi.PerformerResource) performerPictures {
	var pics performerPictures
	pics.face = pictureURL(r.logger, name, "face", strings.TrimSpace(optNilStr(p.Face)))
	pics.image = pictureURL(r.logger, name, "image", strings.TrimSpace(optNilStr(p.Image)))
	pics.thumbnail = pictureURL(r.logger, name, "thumbnail", strings.TrimSpace(optNilStr(p.Thumbnail)))

	if pics.image == nil {
		if poster := firstPosterURL(p.Posters.Value); poster != "" {
			pics.image = pictureURL(r.logger, name, "posters", poster)
		}
	}

	return pics
}

// backfillPerformerPictures performs a full performer lookup (PornDB
// GET /performers/{identifier}) and fills in any missing picture URLs. Several
// identifier candidates are tried because scene-embedded performers reference
// scene-specific ids/slugs that don't always resolve. A lookup that finds
// nothing or errors is logged and leaves pics unchanged.
func (r *pornDBPerformerResolver) backfillPerformerPictures(ctx context.Context, name string, p openapi.PerformerResource, pics *performerPictures) (openapi.PerformerResource, bool) {
	ids, aliasIdentifier := performerLookupIdentifiers(p, name)
	if len(ids) == 0 {
		r.logger.Debug("porndb: performer has no picture and no identifier to look up", "name", name)

		return openapi.PerformerResource{}, false
	}

	if pics.any() {
		r.logger.Debug("porndb: performer alias lookup",
			"name", name, "identifiers", ids, "id", optStr(p.ID), "slug", optStr(p.Slug))
	} else {
		r.logger.Debug("porndb: performer picture missing in scene; performing performer lookup",
			"name", name, "identifiers", ids, "id", optStr(p.ID), "slug", optStr(p.Slug))
	}

	full, found := r.findFullPerformer(ctx, name, ids, aliasIdentifier)
	if !found {
		r.logger.Debug("porndb: performer lookup found nothing; keeping performer unchanged",
			"name", name, "identifiers", ids)

		return openapi.PerformerResource{}, false
	}

	r.applyPerformerPictures(name, full, pics)

	r.logger.Debug("porndb: performer lookup completed",
		"name", name, "has_picture", pics.any(),
		"face", urlValueOrEmpty(pics.face), "image", urlValueOrEmpty(pics.image),
		"thumbnail", urlValueOrEmpty(pics.thumbnail))

	return full, true
}

// performerLookupIdentifiers returns lookup candidates and, when an attached
// numeric suffix needs an alias, the canonical parent name to try first.
func performerLookupIdentifiers(p openapi.PerformerResource, name string) ([]string, string) {
	ids := performerIdentifiers(p)
	if !performerNeedsAliasLookup(p, name) {
		return ids, ""
	}

	parentName := canonicalParentName(p)
	if parentName == "" {
		return ids, ""
	}

	return append([]string{parentName}, ids...), parentName
}

// findFullPerformer tries lookup identifiers until one returns a performer.
func (r *pornDBPerformerResolver) findFullPerformer(ctx context.Context, name string, ids []string, aliasIdentifier string) (openapi.PerformerResource, bool) {
	for _, identifier := range ids {
		r.logger.Debug("porndb: trying performer identifier", "name", name, "identifier", identifier)

		f, ok, err := r.lookup.GetPerformer(ctx, identifier)
		if err != nil {
			r.logger.Debug("porndb: performer lookup attempt errored; trying next identifier",
				"name", name, "identifier", identifier, "err", err)

			continue
		}
		if !ok {
			r.logger.Debug("porndb: performer lookup attempt found nothing; trying next identifier",
				"name", name, "identifier", identifier)

			continue
		}
		if identifier == aliasIdentifier && performerNameKey(optStr(f.Name)) != performerNameKey(aliasIdentifier) {
			r.logger.Debug("porndb: canonical performer lookup returned a different name; trying next identifier",
				"name", name, "identifier", identifier, "canonical", optStr(f.Name))

			continue
		}

		return f, true
	}

	return openapi.PerformerResource{}, false
}

// applyPerformerPictures backfills only fields that are still missing; never
// overwrite a usable picture from the scene payload.
func (r *pornDBPerformerResolver) applyPerformerPictures(name string, full openapi.PerformerResource, pics *performerPictures) {
	from := r.extractPerformerPictures(name, full)
	if pics.face == nil {
		pics.face = from.face
	}
	if pics.image == nil {
		pics.image = from.image
	}
	if pics.thumbnail == nil {
		pics.thumbnail = from.thumbnail
	}
}

// leadingNumericPrefix matches a scene-specific numeric prefix on a slug,
// e.g. "3374-kristen-scott" -> "kristen-scott".
var leadingNumericPrefix = regexp.MustCompile(`^\d+-`)

// performerIdentifiers returns candidate identifiers for GET
// /performers/{identifier} (slug, id, or uuid). Scene-embedded performers
// carry scene-specific ids/slugs that don't always resolve, so several
// variants are tried, ordered best-first and deduplicated.
func performerIdentifiers(p openapi.PerformerResource) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		ids = append(ids, v)
	}

	id := optStr(p.ID)
	slug := optStr(p.Slug)
	add(id)
	add(slug)
	add(leadingNumericPrefix.ReplaceAllString(slug, ""))
	if n, ok := p.NumericID.Get(); ok {
		add(strconv.Itoa(n))
	}

	return ids
}

// firstPosterURL returns the first non-empty MediaResource URL.
func firstPosterURL(posters []openapi.MediaResource) string {
	for _, m := range posters {
		if v := strings.TrimSpace(optStr(m.URL)); v != "" {
			return v
		}
	}

	return ""
}

// urlValueOrEmpty renders a URL pointer for logging.
func urlValueOrEmpty(u *url.URL) string {
	if u == nil {
		return ""
	}

	return u.String()
}

// logPerformerReceived records the raw performer picture fields as received
// from PornDB, so missing/null/empty values can be told apart.
func logPerformerReceived(logger *slog.Logger, p openapi.PerformerResource, name, rawFace, rawImage, rawThumbnail string) {
	if logger == nil {
		return
	}
	logger.Debug("porndb: performer received",
		"name", name,
		"name_set", p.Name.Set,
		"name_value", optStr(p.Name),
		"full_name", optStr(p.FullName),
		"face", rawFace,
		"face_set", p.Face.Set,
		"face_null", p.Face.Null,
		"image", rawImage,
		"image_set", p.Image.Set,
		"image_null", p.Image.Null,
		"thumbnail", rawThumbnail,
		"thumbnail_set", p.Thumbnail.Set,
		"thumbnail_null", p.Thumbnail.Null,
		"id", optStr(p.ID),
		"id_set", p.ID.Set,
		"slug", optStr(p.Slug),
		"slug_set", p.Slug.Set,
		"numeric_id", numericID(p.NumericID),
		"posters_set", p.Posters.Set,
		"posters_null", p.Posters.Null,
		"posters_count", len(p.Posters.Value),
		"posters", posterURLs(p.Posters.Value),
	)
}

// numericID returns the numeric performer id, or -1 when unset.
func numericID(o openapi.OptInt) int {
	if v, ok := o.Get(); ok {
		return v
	}

	return -1
}

// posterURLs extracts MediaResource URLs for debug logging.
func posterURLs(posters []openapi.MediaResource) []string {
	urls := make([]string, 0, len(posters))
	for _, m := range posters {
		urls = append(urls, optStr(m.URL))
	}

	return urls
}

// pictureURL parses a raw performer picture URL, logging when a non-empty
// value is dropped because it cannot be resolved to an absolute URL.
func pictureURL(logger *slog.Logger, performer, field, raw string) *url.URL {
	u, reason := pmpurl.URLPtrChecked(raw)
	if u == nil && raw != "" && logger != nil {
		logger.Debug("porndb: dropping performer picture URL",
			"performer", performer, "field", field, "raw", raw, "reason", reason)
	}

	return u
}

// responseTypeName renders a response type for debug logging.
func responseTypeName(res any) string {
	return fmt.Sprintf("%T", res)
}

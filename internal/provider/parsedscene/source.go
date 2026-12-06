package parsedscene

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dgraph-io/ristretto/v2"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// parsedGUIDPrefix namespaces synthesized scene ids so they cannot collide
// with PornDB scene UUIDs.
const parsedGUIDPrefix = "parsed-"

// MatchedByFilenameCollection is the name of the Plex collection synthesized
// scenes are placed in.
const MatchedByFilenameCollection = "Matched by Filename"

// ParsedSceneSource is a provider.SceneSource fallback that synthesizes a
// scene from the given search string alone, without any upstream match.
//
// It parses the scene date, actor names, studio, and title out of the search
// (filename first, then raw title, then the transformed query title). Actors
// are looked up through the PornDB performer resolver; a performer that
// cannot be resolved is kept by name without pictures.
//
// Recognized layout (segments separated by " - ", en-dash/em-dash, or "|";
// date `YYYY-MM-DD` in any segment, also `YYYYMMDD`, `YYYY.MM.DD`,
// `YYYY/MM/DD`, `YYYY MM DD`, optionally parenthesized):
//
//	Studio - Actors - Date - Title
//
// Actors are separated by commas, semicolons, `&`, `+`, or ` and `. Segment
// order is flexible when the date is removed: a single segment is the title;
// two segments are studio + title; with three or more segments the first is
// the studio, the last is the title, and everything between is actors. A
// segment may instead carry an explicit label such as `Studio:`, `Actors:`,
// `Title:`, or `Date:`, which takes precedence over position. Unknown extra
// noise segments reduce gracefully. A search-level year (scene.SearchQuery
// Year) is used as the scene date when no date is parsed from the text.
//
// The synthesized scene gets a stable non-empty GUID derived from the parsed
// fields and is cached so GetSceneByID can return it.
type ParsedSceneSource struct {
	logger            *slog.Logger
	performerResolver porndb.PerformerResolver
	cache             *ristretto.Cache[string, scene.Scene]
	ttl               time.Duration
}

// NewParsedSceneSource constructs a ParsedSceneSource. logger must be
// non-nil; a nil logger uses slog.Default. performerResolver may be nil, in
// which case parsed actors are emitted by name without a PornDB lookup.
// cache is the (size-bounded) scene cache used for GetSceneByID and
// GetCollectionChildren; it is injected and its lifecycle owned by the
// caller (see BuildSceneCache). A nil cache falls back to a fresh
// BuildSceneCache. opts may override the cache TTL.
func NewParsedSceneSource(logger *slog.Logger, performerResolver porndb.PerformerResolver, cache *ristretto.Cache[string, scene.Scene], opts ...Option) (*ParsedSceneSource, error) {
	if logger == nil {
		logger = slog.Default()
	}
	cfg := config{ttl: DefaultSceneCacheTTL}
	for _, o := range opts {
		o(&cfg)
	}
	if cache == nil {
		built, err := BuildSceneCache()
		if err != nil {
			return nil, err
		}
		cache = built
	}

	return &ParsedSceneSource{logger: logger, performerResolver: performerResolver, cache: cache, ttl: cfg.ttl}, nil
}

// Option configures a ParsedSceneSource.
type Option func(*config)

type config struct {
	ttl time.Duration
}

// WithSceneCacheTTL sets how long synthesized scenes stay cached. A
// non-positive value disables expiry (entries last until evicted by the
// cache's size bound).
func WithSceneCacheTTL(ttl time.Duration) Option {
	return func(c *config) { c.ttl = ttl }
}

// DefaultSceneCacheTTL is how long a synthesized scene is cached.
const DefaultSceneCacheTTL = 15 * time.Minute

// sceneCacheCost is the Ristretto cost of one cached scene.
const sceneCacheCost = 1

// BuildSceneCache builds a size-bounded in-memory scene cache.
func BuildSceneCache() (*ristretto.Cache[string, scene.Scene], error) {
	return ristretto.NewCache[string, scene.Scene](&ristretto.Config[string, scene.Scene]{
		NumCounters: sceneCacheNumCounters,
		MaxCost:     sceneCacheMaxCost,
		BufferItems: sceneCacheBufferItems,
	})
}

const (
	sceneCacheNumCounters = 10_000
	sceneCacheMaxCost     = 1_000
	sceneCacheBufferItems = 64
)

// ParsedScene holds the fields parsed from a raw search string.
type ParsedScene struct {
	// Title is the scene title; empty means nothing usable was parsed.
	Title string
	// Studio is the studio/site name, if present.
	Studio string
	// Date is the scene date, if present.
	Date *time.Time
	// Actors are the parsed actor names in order.
	Actors []string
}

// CanMatch implements provider.MatchClassifier. Only ordinary (non-OnlyFans,
// non-PMV) scene searches are claimed.
func (s *ParsedSceneSource) CanMatch(q scene.SearchQuery) bool {
	return provider.ClassifyMatch(q) == provider.MatchOther
}

// SearchScenes implements provider.SceneSource. A synthesized scene is
// returned whenever the search contains any usable text; found is false only
// for an empty search.
func (s *ParsedSceneSource) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	if !s.CanMatch(q) {
		s.logger.Debug("parsedscene: search skipped; not an ordinary scene match",
			"title", q.Title, "filename", q.Filename, "guid", q.Guid)

		return scene.SearchResult{}, false, nil
	}

	parsed, raw, ok := parseSearch(q)
	if !ok {
		s.logger.Debug("parsedscene: nothing to parse", "title", q.Title, "filename", q.Filename)

		return scene.SearchResult{}, false, nil
	}

	sc := s.buildScene(ctx, parsed, raw)
	s.put(sc)
	s.logger.Debug("parsedscene: synthesized scene",
		"rating_key", sc.GUID,
		"title", sc.Title,
		"studio", siteName(sc.Site),
		"date", sc.Date,
		"actors", len(sc.Performers),
		"raw", raw,
	)

	return scene.SearchResult{Scenes: []scene.Scene{sc}, Total: 1}, true, nil
}

// GetCollectionChildren implements provider.CollectionSource. Members are
// synthesized scenes (from this source's cache) that belong to the named
// collection; limit/page are 1-based paging hints. Unknown collections
// return found=false.
func (s *ParsedSceneSource) GetCollectionChildren(_ context.Context, id string, limit, page int) (scene.SearchResult, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return scene.SearchResult{}, false, nil
	}

	var members []scene.Scene
	s.cache.IterValues(func(sc scene.Scene) bool {
		for _, c := range sc.Collections {
			if provider.CollectionRatingKey(c.Name) == id {
				members = append(members, sc)

				break
			}
		}

		return false
	})
	if len(members) == 0 {
		return scene.SearchResult{}, false, nil
	}

	sort.Slice(members, func(i, j int) bool { return members[i].GUID < members[j].GUID })

	total := len(members)
	start, end := pageWindow(total, limit, page)

	return scene.SearchResult{Scenes: members[start:end], Total: total}, true, nil
}

// pageWindow returns [start,end) for 1-based page + limit paging, clamped.
func pageWindow(total, limit, page int) (int, int) {
	if page < 1 {
		page = 1
	}
	start := 0
	if limit > 0 {
		start = (page - 1) * limit
	}
	if start > total {
		start = total
	}
	end := total
	if limit > 0 && start+limit < end {
		end = start + limit
	}

	return start, end
}

// GetSceneByID implements provider.SceneSource. Scenes synthesized by
// SearchScenes are returned from cache; unknown ids are not found.
func (s *ParsedSceneSource) GetSceneByID(_ context.Context, id string) (scene.Scene, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return scene.Scene{}, false, nil
	}
	if sc, ok := s.cache.Get(id); ok {
		return sc, true, nil
	}

	return scene.Scene{}, false, nil
}

func (s *ParsedSceneSource) put(sc scene.Scene) {
	if s.ttl > 0 {
		s.cache.SetWithTTL(sc.GUID, sc, sceneCacheCost, s.ttl)
	} else {
		s.cache.Set(sc.GUID, sc, sceneCacheCost)
	}
	// Ristretto applies sets asynchronously; make the entry visible.
	s.cache.Wait()
}

func siteName(site *scene.Site) string {
	if site == nil {
		return ""
	}

	return site.Name
}

func (s *ParsedSceneSource) buildScene(ctx context.Context, parsed ParsedScene, _ string) scene.Scene {
	sc := scene.Scene{
		GUID:        parsedGUID(parsed),
		Title:       parsed.Title,
		Date:        parsed.Date,
		Collections: []scene.Collection{{Name: MatchedByFilenameCollection}},
	}
	if parsed.Studio != "" {
		sc.Site = &scene.Site{Name: parsed.Studio}
	}
	sc.Performers = s.resolvePerformers(ctx, parsed.Actors)

	return sc
}

// parsedGUID builds a stable, rating-key-safe id from the parsed fields.
func parsedGUID(p ParsedScene) string {
	canonical := strings.ToLower(p.Title) + "\x00" +
		strings.ToLower(p.Studio) + "\x00" +
		strings.Join(lowerAll(p.Actors), ",") + "\x00"
	if p.Date != nil {
		canonical += p.Date.UTC().Format("2006-01-02")
	}
	sum := sha256.Sum256([]byte(canonical))

	return parsedGUIDPrefix + hex.EncodeToString(sum[:])[:16]
}

func lowerAll(in []string) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = strings.ToLower(v)
	}

	return out
}

// resolvePerformers looks each parsed actor name up through the PornDB
// performer resolver, concurrently, preserving order. Unresolvable actors
// are kept by name. A nil resolver emits names only.
func (s *ParsedSceneSource) resolvePerformers(ctx context.Context, names []string) []scene.Performer {
	out := make([]scene.Performer, len(names))
	for i, name := range names {
		out[i] = scene.Performer{Name: name}
	}
	if s.performerResolver == nil || len(names) == 0 {
		return out
	}

	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()

			resolved, ok, err := s.performerResolver.ResolvePerformer(ctx, performerResource(name))
			if err != nil {
				s.logger.Debug("parsedscene: PornDB performer lookup failed; keeping parsed name",
					"name", name, "err", err)

				return
			}
			if !ok {
				s.logger.Debug("parsedscene: PornDB performer not found; keeping parsed name", "name", name)

				return
			}
			if strings.TrimSpace(resolved.Name) == "" {
				resolved.Name = name
			}
			out[i] = resolved
		}(i, name)
	}
	wg.Wait()

	return out
}

// performerResource builds a name-only PornDB performer reference; the
// resolver backfills pictures via GET /performers/{identifier} using the
// derived slug.
func performerResource(name string) openapi.PerformerResource {
	return openapi.PerformerResource{
		Name:     openapi.NewOptString(name),
		FullName: openapi.NewOptString(name),
		Slug:     openapi.NewOptString(performerSlug(name)),
	}
}

func performerSlug(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var out strings.Builder
	lastDash := false
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			out.WriteRune(r)
			lastDash = false

			continue
		}
		if out.Len() > 0 && !lastDash {
			out.WriteByte('-')
			lastDash = true
		}
	}

	return strings.TrimSuffix(out.String(), "-")
}

// parseSearch extracts a ParsedScene from the best available raw search
// string in q. Sources are tried in order (raw filename, raw title, then the
// transformed query title); the candidate yielding the most fields wins,
// with missing fields merged from the others. raw is the winning source.
func parseSearch(q scene.SearchQuery) (ParsedScene, string, bool) {
	var candidates []sceneCandidate
	for _, raw := range searchStrings(q) {
		parsed := ParseSceneName(raw)
		if q.Year > 0 && parsed.Date == nil {
			d := time.Date(q.Year, time.January, 1, 0, 0, 0, 0, time.UTC)
			parsed.Date = &d
		}
		candidates = append(candidates, sceneCandidate{raw: raw, parsed: parsed, score: parsedScore(parsed)})
	}
	if len(candidates) == 0 {
		return ParsedScene{}, "", false
	}

	best := bestCandidate(candidates)
	merged := best.parsed
	for _, c := range candidates {
		mergeMissing(&merged, c.parsed)
	}

	if strings.TrimSpace(merged.Title) == "" {
		// Fall back to the cleaned best raw string as the title.
		if name := titleFromFilename(best.raw); name != "" {
			merged.Title = name
		}
	}
	if strings.TrimSpace(merged.Title) == "" {
		return ParsedScene{}, best.raw, false
	}

	return merged, best.raw, true
}

type sceneCandidate struct {
	raw    string
	parsed ParsedScene
	score  int
}

func bestCandidate(candidates []sceneCandidate) sceneCandidate {
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.score > best.score {
			best = c
		}
	}

	return best
}

// mergeMissing fills fields unset in dst from src.
func mergeMissing(dst *ParsedScene, src ParsedScene) {
	if dst.Title == "" {
		dst.Title = src.Title
	}
	if dst.Studio == "" {
		dst.Studio = src.Studio
	}
	if dst.Date == nil {
		dst.Date = src.Date
	}
	if len(dst.Actors) == 0 {
		dst.Actors = src.Actors
	}
}

func parsedScore(p ParsedScene) int {
	score := 0
	if p.Title != "" {
		score++
	}
	if p.Studio != "" {
		score++
	}
	if p.Date != nil {
		score++
	}
	if len(p.Actors) > 0 {
		score++
	}

	return score
}

// searchStrings returns non-empty raw strings to parse, in priority order.
func searchStrings(q scene.SearchQuery) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	add(q.Filename)
	add(q.RawTitle)
	add(q.Title)

	return out
}

// Segment separators: spaced hyphen, en-dash, em-dash, or pipe.
var segmentSeparator = regexp.MustCompile(`\s+[-–—]\s+|\s*\|\s*|\s*[–—]\s*`)

// Actor separators within a segment.
var actorSeparator = regexp.MustCompile(`\s*[,;+&]\s*|\s+and\s+|\s*\|\s*`)

// Scene date forms, scanned anywhere in the string.
var (
	isoDatePattern      = regexp.MustCompile(`\b(\d{4})-(\d{1,2})-(\d{1,2})\b`)
	dotDatePattern      = regexp.MustCompile(`\b(\d{4})\.(\d{1,2})\.(\d{1,2})\b`)
	slashDatePattern    = regexp.MustCompile(`\b(\d{4})/(\d{1,2})/(\d{1,2})\b`)
	compactDatePattern  = regexp.MustCompile(`\b(\d{4})(\d{2})(\d{2})\b`)
	spacedDatePattern   = regexp.MustCompile(`\b(\d{4})\s+(\d{1,2})\s+(\d{1,2})\b`)
	parenthesizedDate   = regexp.MustCompile(`\(\s*(\d{4})-(\d{1,2})-(\d{1,2})\s*\)`)
	emptyParensPattern  = regexp.MustCompile(`\(\s*\)`)
	emptyBracketPattern = regexp.MustCompile(`\[\s*\]`)
)

// Segment labels that override positional assignment.
var segmentLabels = map[string]string{
	"studio":     "studio",
	"site":       "studio",
	"site name":  "studio",
	"actor":      "actors",
	"actors":     "actors",
	"performer":  "actors",
	"performers": "actors",
	"cast":       "actors",
	"title":      "title",
	"scene name": "title",
	"date":       "date",
}

// ParseSceneName parses a raw search string into a ParsedScene. Directory
// and file extension are stripped; a scene date is extracted from any
// segment; see ParsedSceneSource for the recognized layout.
func ParseSceneName(raw string) ParsedScene {
	var p ParsedScene

	name := titleFromFilename(strings.TrimSpace(raw))
	if name == "" {
		return p
	}

	// Scene-release style uses dots as separators (e.g. `Studio.2024.01.15.Title`);
	// with no dash/pipe separators, treat dots as spaces.
	if !strings.ContainsAny(name, "-–—|,") {
		name = strings.ReplaceAll(name, ".", " ")
	}

	name, date := extractDate(name)
	p.Date = date

	name = strings.TrimSpace(emptyParensPattern.ReplaceAllString(name, " "))
	name = strings.TrimSpace(emptyBracketPattern.ReplaceAllString(name, " "))

	segments := splitSegments(name)

	var positional []string
	for _, seg := range segments {
		label, value, labeled := splitSegmentLabel(seg)
		if !labeled {
			positional = append(positional, seg)

			continue
		}
		applyLabeledSegment(&p, label, value)
	}

	applyPositional(&p, positional)

	p.Title = cleanText(p.Title)
	p.Studio = cleanText(p.Studio)
	for i := range p.Actors {
		p.Actors[i] = cleanText(p.Actors[i])
	}

	return p
}

// cleanText trims wrapping quotes, stray separator punctuation, and
// collapses inner whitespace.
func cleanText(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSpace(strings.Trim(s, `"'`))
	s = strings.TrimSpace(strings.Trim(s, ".-–—|"))
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	return strings.Join(strings.Fields(s), " ")
}

// applyLabeledSegment applies one explicitly labeled segment; labeled
// values are not overwritten.
func applyLabeledSegment(p *ParsedScene, label, value string) {
	switch label {
	case "studio":
		if p.Studio == "" {
			p.Studio = value
		}
	case "actors":
		p.Actors = append(p.Actors, splitActors(value)...)
	case "title":
		if p.Title == "" {
			p.Title = value
		}
	case "date":
		if p.Date == nil {
			if d, ok := parseDateString(value); ok {
				p.Date = &d
			}
		}
	}
}

// applyPositional assigns unlabeled segments. With no explicit labels,
// ordering is: studio first, title last, actors in between. When any labeled
// segments were seen, unlabeled segments only fill unset fields, title last.
func applyPositional(p *ParsedScene, segments []string) {
	if len(segments) == 0 {
		return
	}

	labeled := p.Title != "" || p.Studio != "" || len(p.Actors) > 0

	if !labeled {
		assignCanonicalOrder(p, segments)

		return
	}

	// Labeled mode: fill what's missing without disturbing labeled values.
	fillUnlabeled(p, segments)
}

// fillUnlabeled assigns unlabeled segments around explicitly labeled ones:
// title last, studio first, remaining segments are actors, and only fields
// not already set are filled.
func fillUnlabeled(p *ParsedScene, segments []string) {
	rest := append([]string{}, segments...)
	if p.Title == "" && len(rest) > 0 {
		p.Title = rest[len(rest)-1]
		rest = rest[:len(rest)-1]
	}
	if p.Studio == "" && len(rest) > 0 {
		p.Studio = rest[0]
		rest = rest[1:]
	}
	if len(p.Actors) == 0 {
		for _, seg := range rest {
			p.Actors = append(p.Actors, splitActors(seg)...)
		}
	}
}

// assignCanonicalOrder applies `Studio - Actors - Title` ordering to
// unlabeled segments (the date has already been removed):
//   - 1 segment: title
//   - 2 segments: studio, title
//   - 3+ segments: studio, actors..., title
func assignCanonicalOrder(p *ParsedScene, segments []string) {
	switch len(segments) {
	case 1:
		p.Title = segments[0]

		return
	case 2:
		p.Studio = segments[0]
		p.Title = segments[1]

		return
	}

	p.Studio = segments[0]

	// Canonical `Studio - Actors - Title`. When a segment is a comma- or
	// `and`-separated actor list, it is the actor slot: everything after it
	// is the title, rejoined with ` - ` so titles containing ` - ` survive.
	rest := segments[1:]
	if actorIdx := actorListIndex(rest); actorIdx >= 0 {
		p.Actors = append(p.Actors, splitActors(rest[actorIdx])...)
		p.Title = joinSegments(withoutIndex(rest, actorIdx))

		return
	}

	// Fallback: studio first, title last, everything in between is actors.
	p.Title = segments[len(segments)-1]
	for _, mid := range segments[1 : len(segments)-1] {
		p.Actors = append(p.Actors, splitActors(mid)...)
	}
}

// actorListSeparator matches explicit multi-actor lists inside a segment.
// Boundary detection keys off `,`, `;`, or ` and ` (not `&`/`+`, which occur
// in real titles); actorSeparator splits all forms once a segment is known
// to be an actor list.
var actorListSeparator = regexp.MustCompile(`\s*[,;]\s*|\s+and\s+`)

// actorListIndex returns the index of the first segment that is an
// explicitly multi-actor list, or -1.
func actorListIndex(segments []string) int {
	for i, seg := range segments {
		if actorListSeparator.MatchString(seg) {
			return i
		}
	}

	return -1
}

func withoutIndex(segments []string, idx int) []string {
	out := make([]string, 0, len(segments))
	for i, seg := range segments {
		if i == idx {
			continue
		}
		out = append(out, seg)
	}

	return out
}

func joinSegments(segments []string) string {
	return strings.Join(segments, " - ")
}

// splitSegmentLabel splits `Label: value` segments; the label is recognized
// case-insensitively against segmentLabels.
func splitSegmentLabel(seg string) (label, value string, labeled bool) {
	colon := strings.Index(seg, ":")
	if colon <= 0 {
		return "", seg, false
	}
	name := strings.ToLower(strings.TrimSpace(seg[:colon]))
	canonical, ok := segmentLabels[name]
	if !ok {
		return "", seg, false
	}
	value = strings.TrimSpace(seg[colon+1:])
	if value == "" {
		return canonical, value, true
	}

	return canonical, value, true
}

func splitSegments(name string) []string {
	raw := segmentSeparator.Split(name, -1)
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
		seg = strings.TrimSpace(seg)
		seg = strings.TrimSpace(strings.Trim(seg, "-–—|"))
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		out = append(out, seg)
	}

	return out
}

func splitActors(seg string) []string {
	parts := actorSeparator.Split(seg, -1)
	var out []string
	seen := map[string]bool{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		part = strings.Trim(part, `"'`)
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, part)
	}

	return out
}

// extractDate finds and removes a scene date from s, returning the remaining
// string and the parsed date.
func extractDate(s string) (string, *time.Time) {
	type match struct {
		loc   []int
		value *time.Time
	}

	var found []match
	record := func(re *regexp.Regexp, year, month, day int) {
		loc := re.FindStringSubmatchIndex(s)
		if loc == nil {
			return
		}
		y := atoiGroup(s, loc, year)
		mo := atoiGroup(s, loc, month)
		d := atoiGroup(s, loc, day)
		if t, ok := buildDate(y, mo, d); ok {
			found = append(found, match{loc: loc[:2], value: &t})
		}
	}

	// Parenthesized ISO date first so `(YYYY-MM-DD)` is fully removed.
	if loc := parenthesizedDate.FindStringSubmatchIndex(s); loc != nil {
		y := atoiGroup(s, loc, 1)
		mo := atoiGroup(s, loc, 2)
		d := atoiGroup(s, loc, 3)
		if t, ok := buildDate(y, mo, d); ok {
			found = append(found, match{loc: loc[:2], value: &t})
		}
	} else {
		record(isoDatePattern, 1, 2, 3)
		record(dotDatePattern, 1, 2, 3)
		record(slashDatePattern, 1, 2, 3)
		record(compactDatePattern, 1, 2, 3)
		record(spacedDatePattern, 1, 2, 3)
	}

	if len(found) == 0 {
		return s, nil
	}

	// Earliest occurrence wins; remove it from the string.
	best := found[0]
	for _, m := range found[1:] {
		if m.loc[0] < best.loc[0] {
			best = m
		}
	}
	remaining := s[:best.loc[0]] + " " + s[best.loc[1]:]

	return remaining, best.value
}

func atoiGroup(s string, loc []int, group int) int {
	if 2*group+1 >= len(loc) || loc[2*group] < 0 {
		return 0
	}
	n, err := parseInt(s[loc[2*group]:loc[2*group+1]])
	if err != nil {
		return 0
	}

	return n
}

func parseInt(s string) (int, error) {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errNotNumber
		}
		n = n*10 + int(r-'0')
	}

	return n, nil
}

var errNotNumber = &parseError{"not a number"}

type parseError struct{ msg string }

func (e *parseError) Error() string { return e.msg }

func buildDate(year, month, day int) (time.Time, bool) {
	if year < 1900 || year > 2200 || month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	// Reject overflowed dates (e.g. Feb 30 rolls into March).
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return time.Time{}, false
	}

	return t, true
}

// parseDateString parses a labeled date value in any supported form.
func parseDateString(s string) (time.Time, bool) {
	_, d := extractDate(strings.TrimSpace(s))
	if d != nil {
		return *d, true
	}

	return time.Time{}, false
}

// titleFromFilename derives a clean base name from a raw media path:
// directory and file extension are stripped.
func titleFromFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = trailingExtension.ReplaceAllString(name, "")

	return strings.TrimSpace(name)
}

// trailingExtension matches a final media-style extension (e.g. ".mp4").
// Dots inside the name (such as a dotted scene date) are preserved.
var trailingExtension = regexp.MustCompile(`\.[a-zA-Z0-9]{1,5}$`)

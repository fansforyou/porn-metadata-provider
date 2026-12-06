package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fansforyou/porn-metadata-provider/internal/plex"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// ProviderIdentifierPrefix is the Plex provider namespace for this project.
const ProviderIdentifierPrefix = "tv.plex.agents.custom.fansforyou"

// Plex restricts a custom provider's identifier suffix to ASCII letters,
// digits, and periods (regex [a-zA-Z0-9.]).
var providerSlugInvalid = regexp.MustCompile(`[^a-zA-Z0-9.]+`)

// ProviderIdentifier builds a Plex provider identifier from a provider slug,
// e.g. "porndb" -> "tv.plex.agents.custom.fansforyou.porndb". Characters that
// are not valid in a Plex provider id are replaced with periods so the result
// always matches the provider-id format. When devMode is true, a ".development"
// suffix is appended so a development instance does not collide with the
// released provider. An empty slug (after sanitizing) is an error.
func ProviderIdentifier(slug string, devMode bool) (string, error) {
	slug = strings.Trim(providerSlugInvalid.ReplaceAllString(strings.TrimSpace(slug), "."), ".")
	if slug == "" {
		return "", errors.New("slug must not be empty")
	}

	identifier := ProviderIdentifierPrefix + "." + slug
	if devMode {
		identifier += ".development"
	}

	return identifier, nil
}

// ProviderVersion is the provider version string. Release builds override it
// with -ldflags -X.
var ProviderVersion = "1.0.0"

// DefaultPageSize matches the Plex default page size.
const DefaultPageSize = 20

// Paging limits keep upstream searches bounded.
const (
	// MaxPageSize caps the number of results requested per page. It matches
	// The PornDB scene search's per_page maximum.
	MaxPageSize = 25
	// MaxPageStart caps the requested page offset.
	MaxPageStart = 1000
)

// Feature paths.
const (
	MetadataFeaturePath = "/library/metadata"
	MatchFeaturePath    = "/library/metadata/matches"
)

// Service implements Plex Media Provider features on top of a SceneSource.
type Service struct {
	source     SceneSource
	identifier string
	title      string
	version    string
	pageSize   int
	basePath   string
	logger     *slog.Logger
	devMode    bool
	// collections indicates the provider serves the Plex `collection` feature.
	collections bool

	// collectionsMu guards collectionMembers; membership is learned from served scenes.
	collectionsMu sync.Mutex
	collectionMembers map[string]*collectionState
}

// collectionState tracks a known collection and its member scenes.
type collectionState struct {
	meta    plex.Collection
	members map[string]plex.Metadata
}

// Option configures a Service.
type Option func(*Service)

// WithPageSize sets the default page size.
func WithPageSize(n int) Option {
	return func(s *Service) {
		if n > 0 {
			s.pageSize = n
		}
	}
}

// WithBasePath overrides the URL path prefix at which the provider is mounted
// (e.g. "/porndb"). An empty path or "/" mounts it at the root. The prefix is
// included in the feature and metadata keys the provider returns.
func WithBasePath(p string) Option {
	return func(s *Service) {
		s.basePath = normalizeBasePath(p)
	}
}

// WithLogger sets the logger used for diagnostics. A nil logger is ignored.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Service) {
		if logger != nil {
			s.logger = logger
		}
	}
}

// WithDevMode marks the provider as a development instance: the provider
// identifier gains a ".development" suffix and the title gains a
// " (Development)" suffix so it can run alongside a released provider.
func WithDevMode(devMode bool) Option {
	return func(s *Service) {
		s.devMode = devMode
	}
}

// WithCollections controls whether the provider advertises the Plex
// `collection` feature and serves collections. Default false; enable only for
// providers whose scenes can carry collection membership.
func WithCollections(enabled bool) Option {
	return func(s *Service) {
		s.collections = enabled
	}
}

func (s *Service) features() []plex.Feature {
	features := []plex.Feature{
		{Type: plex.FeatureMetadata, Key: MetadataFeaturePath},
		{Type: plex.FeatureMatch, Key: MatchFeaturePath},
	}
	if s.collections {
		features = append(features, plex.Feature{Type: plex.FeatureCollection, Key: CollectionsKeyPrefix})
	}

	return features
}

func normalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}

	return strings.TrimSuffix(p, "/")
}

// NewService constructs a Service. The Plex provider identifier is derived
// from slug and the provider title is set explicitly, making the service the
// source of truth for provider identity. The provider is mounted at
// "/<slug>" by default (override with WithBasePath).
func NewService(slug string, title string, source SceneSource, opts ...Option) (*Service, error) {
	if source == nil {
		return nil, errors.New("source must be non-nil")
	}
	slug = strings.TrimSpace(slug)
	title = strings.TrimSpace(title)
	if slug == "" {
		return nil, errors.New("slug cannot be empty")
	}
	if title == "" {
		return nil, errors.New("title cannot be empty")
	}

	// identifier is dev-mode dependent, so assign after running options
	s := &Service{
		source:      source,
		title:       title,
		version:     ProviderVersion,
		pageSize:    DefaultPageSize,
		basePath:    normalizeBasePath(slug),
		logger:            slog.Default(),
		collectionMembers: map[string]*collectionState{},
	}
	for _, o := range opts {
		o(s)
	}

	var err error
	s.identifier, err = ProviderIdentifier(slug, s.devMode)
	if err != nil {
		return nil, fmt.Errorf("failed to build provider identifier: %w", err)
	}

	if s.devMode {
		s.title += " (Development)"
	}

	return s, nil
}

// Identifier returns the provider identifier.
func (s *Service) Identifier() string { return s.identifier }

// Title returns the provider title.
func (s *Service) Title() string { return s.title }

// BasePath returns the URL path prefix at which the provider is mounted, or
// "" when mounted at the root.
func (s *Service) BasePath() string { return s.basePath }

// FeaturePath returns the full URL path for a feature key (e.g. the match
// endpoint), including the provider's base path.
func (s *Service) FeaturePath(feature string) string { return s.basePath + feature }

// Provider returns the MediaProvider definition.
func (s *Service) Provider() plex.MediaProviderResponse {
	return plex.MediaProviderResponse{
		MediaProvider: plex.MediaProvider{
			Identifier: s.identifier,
			Title:      s.title,
			Version:    s.version,
			Types: []plex.ProviderType{
				{
					Type:   plex.MetadataTypeMovie,
					Scheme: []plex.Scheme{{Scheme: s.identifier}},
				},
			},
			// Feature keys are relative to the provider root URL that Plex
			// was configured with (for example http://host:3000/porndb), so
			// they must not include the mount prefix.
			Feature: s.features(),
		},
	}
}

// Match implements the Plex match feature for movie scenes.
//
// Only type=1 (movie) requests are supported; anything else returns an empty
// MediaContainer. Results are ordered best-first; when manual is false only
// the single best match is returned. Paging is applied. MatchRequest's
// IncludeAdult hint is intentionally ignored: this provider only serves adult
// content.
func (s *Service) Match(ctx context.Context, req plex.MatchRequest, paging plex.Paging) (plex.MediaContainer, error) {
	paging = normalizePaging(paging, s.pageSizeOrDefault())
	empty := s.container(nil, 0, paging)

	s.logger.Debug("plex match request",
		"provider", s.identifier,
		"type", req.Type,
		"title", req.Title,
		"year", req.Year,
		"filename", req.Filename,
		"guid", req.Guid,
		"manual", req.Manual,
		"start", paging.Start,
		"size", paging.Size,
	)

	// Only movie-type matching is supported.
	if req.Type != 0 && req.Type != plex.MetadataTypeMovie {
		s.logger.Debug("plex match ignored: unsupported type", "type", req.Type)

		return empty, nil
	}

	manual := req.Manual == 1

	// Try to resolve a direct scene reference first. Only this provider's own
	// GUIDs are resolved directly; external hints fall through to title search.
	mc, ok, err := s.matchByGuid(ctx, req.Guid, paging)
	if err != nil {
		return empty, err
	}
	if ok {
		return mc, nil
	}

	query := matchQuery(req)
	year := req.Year
	filename := matchFilename(req)
	sourceHint := sourceHintForClassifyMatch(ClassifyMatch(scene.SearchQuery{
		Title:    req.Title,
		Filename: filename,
		Guid:     req.Guid,
	}))
	if query == "" && year == 0 {
		s.logger.Debug("plex match has no searchable hints")

		return empty, nil
	}

	// Fetch only the upstream pages the caller needs. A requested window that
	// does not start on an upstream page boundary can span two pages; fetch
	// both, but never over-fetch a whole page window (PornDB caps per_page).
	limit, page, skip := upstreamPage(manual, paging)
	s.logger.Debug("plex match searching",
		"query", query,
		"year", year,
		"limit", limit,
		"page", page,
		"skip", skip,
	)

	result, found, effectiveQ, err := s.searchWithFallback(ctx, scene.SearchQuery{
		Title:      query,
		RawTitle:   strings.TrimSpace(req.Title),
		Year:       year,
		Filename:   filename,
		Guid:       req.Guid,
		Limit:      limit,
		Page:       page,
		SourceHint: sourceHint,
	})
	if err != nil {
		// A source error is not the same as "no match"; surface it.
		s.logger.Debug("plex match search failed", "query", query, "year", year, "err", err)

		return empty, err
	}

	rawScenes, total, err := s.matchWindow(ctx, manual, page, skip, limit, effectiveQ, result)
	if err != nil {
		s.logger.Debug("plex match search failed", "query", query, "year", effectiveQ.Year, "err", err)

		return empty, err
	}

	scenes := validScenes(rawScenes)
	if s.logger.Enabled(ctx, slog.LevelDebug) {
		s.logger.Debug("plex match search results",
			"query", query,
			"year", year,
			"found", found,
			"scenes", len(scenes),
			"titles", sceneTitles(scenes),
			"total", total,
		)
	}

	// An empty page is not the same as no match; buildMatchPage preserves a
	// known total so Plex can still page through the remaining results.
	return s.buildMatchPage(manual, paging, scenes, total), nil
}

// matchWindow assembles the raw scene window for the requested page, fetching
// the following upstream page when the start is not page-aligned. The window is
// sliced before unusable scenes are dropped so padding from the next page
// cannot pull in items past the caller's page.
func (s *Service) matchWindow(
	ctx context.Context,
	manual bool,
	page, skip, limit int,
	q scene.SearchQuery,
	result scene.SearchResult,
) ([]scene.Scene, int, error) {
	rawScenes := result.Scenes
	total := result.Total

	if manual && skip > 0 {
		nextQ := q
		nextQ.Page = page + 1
		next, _, err := s.source.SearchScenes(ctx, nextQ)
		if err != nil {
			return nil, 0, err
		}
		if next.Total > total {
			total = next.Total
		}
		rawScenes = append(append([]scene.Scene{}, rawScenes...), next.Scenes...)
	}

	return applyLimit(applySkip(rawScenes, skip), limit), total, nil
}

// upstreamPage returns the source fetch parameters for a match page.
func upstreamPage(manual bool, paging plex.Paging) (limit, page, skip int) {
	if !manual {
		return 1, 0, 0
	}

	return paging.Size, paging.Start/paging.Size + 1, paging.Start % paging.Size
}

// applySkip drops the first skip items from a fetched page.
func applySkip(scenes []scene.Scene, skip int) []scene.Scene {
	if skip <= 0 {
		return scenes
	}
	if skip >= len(scenes) {
		return nil
	}

	return scenes[skip:]
}

// applyLimit keeps at most n leading items.
func applyLimit(scenes []scene.Scene, n int) []scene.Scene {
	if n < 0 {
		n = 0
	}
	if len(scenes) > n {
		return scenes[:n]
	}

	return scenes
}

func (s *Service) buildMatchPage(manual bool, paging plex.Paging, scenes []scene.Scene, total int) plex.MediaContainer {
	// The upstream page is already offset; page the fetched window from zero
	// but report the global offset back to Plex.
	localPaging := paging
	localPaging.Start = 0
	mc := s.matchPage(scene.SearchResult{Scenes: scenes, Total: total}, manual, localPaging)
	if manual {
		mc.Offset = clampOffset(paging.Start, total)
	}

	return mc
}

// clampOffset returns the response offset, clamped to a known total so an
// out-of-range request does not report an impossible position.
func clampOffset(start, total int) int {
	if total > 0 && start > total {
		return total
	}

	return start
}

// sceneTitles returns scene titles for debug logging.
func sceneTitles(scenes []scene.Scene) []string {
	titles := make([]string, 0, len(scenes))
	for _, sc := range scenes {
		titles = append(titles, sc.Title)
	}

	return titles
}

// matchByGuid resolves a match-request guid hint to a single scene.
func (s *Service) matchByGuid(ctx context.Context, guid string, paging plex.Paging) (plex.MediaContainer, bool, error) {
	id, ok := s.extractSceneID(guid)
	if !ok {
		return plex.MediaContainer{}, false, nil
	}

	s.logger.Debug("plex match resolving guid", "guid", guid, "id", id)
	sc, found, err := s.source.GetSceneByID(ctx, id)
	if err != nil {
		s.logger.Debug("plex match guid lookup failed", "id", id, "err", err)

		return plex.MediaContainer{}, false, err
	}
	if !found || !hasUsableGUID(sc) {
		s.logger.Debug("plex match guid not resolved", "id", id, "found", found)

		return plex.MediaContainer{}, false, nil
	}

	s.logger.Debug("plex match resolved by guid", "id", id, "rating_key", sc.GUID, "title", sc.Title)

	// A direct hit is a single result; ignore any page offset.
	paging.Start = 0

	return s.page([]scene.Scene{sc}, 1, paging, true), true, nil
}

// matchPage builds the match MediaContainer, honoring manual vs best-only.
func (s *Service) matchPage(result scene.SearchResult, manual bool, paging plex.Paging) plex.MediaContainer {
	if !manual {
		// Automatic matches return only the best result, regardless of the
		// requested page offset.
		paging.Start = 0
		if len(result.Scenes) == 0 {
			return s.page(nil, 0, paging, true)
		}

		return s.page(result.Scenes[:1], 1, paging, true)
	}

	total := len(result.Scenes)
	if result.Total > total {
		total = result.Total
	}

	return s.page(result.Scenes, total, paging, true)
}

func validScenes(scenes []scene.Scene) []scene.Scene {
	out := make([]scene.Scene, 0, len(scenes))
	for _, sc := range scenes {
		if !hasUsableGUID(sc) {
			continue
		}
		out = append(out, sc)
	}

	return out
}

// hasUsableGUID reports whether a scene can be addressed by Plex. The source id
// is also the Plex ratingKey used for later metadata lookups, so ids that
// sanitization would change are unusable: a rewritten key would not round-trip
// back to the source id.
func hasUsableGUID(sc scene.Scene) bool {
	id := strings.TrimSpace(sc.GUID)

	return id != "" && SceneRatingKey(sc) == id
}

// normalizePaging clamps paging values to supported bounds. A non-positive
// size falls back to defaultSize (itself capped at MaxPageSize).
func normalizePaging(p plex.Paging, defaultSize int) plex.Paging {
	if defaultSize <= 0 {
		defaultSize = DefaultPageSize
	}
	if defaultSize > MaxPageSize {
		defaultSize = MaxPageSize
	}

	if p.Start < 0 {
		p.Start = 0
	}
	if p.Start > MaxPageStart {
		p.Start = MaxPageStart
	}

	if p.Size <= 0 {
		p.Size = defaultSize
	}
	if p.Size > MaxPageSize {
		p.Size = MaxPageSize
	}

	return p
}

// sourceHintForClassifyMatch maps a classified match to a stable source name
// for combined providers. Empty means no source hint.
func sourceHintForClassifyMatch(kind MatchKind) string {
	switch kind {
	case MatchOnlyFans:
		return "onlyfans"
	case MatchPMV:
		return "pmvhaven"
	case MatchOther:
		return "porndb"
	}

	return ""
}

// matchFilename preserves a raw path for provider classification. Plex may
// send an empty filename but a title like `PMVs\Artist\Scene`, and
// matchQuery strips directories for searching. Keep the raw path for sources
// that need folder context while leaving the search title clean.
func matchFilename(req plex.MatchRequest) string {
	if strings.TrimSpace(req.Filename) != "" {
		return req.Filename
	}
	title := strings.TrimSpace(req.Title)
	if strings.ContainsAny(title, `/\`) {
		return title
	}

	return ""
}

func matchQuery(req plex.MatchRequest) string {
	query := strings.TrimSpace(req.Title)
	filenameBase := titleFromFilename(req.Filename)
	parsedFilename := parseSceneName(req.Filename)
	parsedQuery := parseSceneName(query)

	if query == "" {
		query = parsedFilename.title
	}
	if query == "" {
		query = filenameBase
	}
	if strings.EqualFold(query, filenameBase) {
		query = parsedFilename.title
	}
	if parsedQuery.artist != "" {
		query = parsedQuery.title
	}

	artist := parsedFilename.artist
	if parsedQuery.artist != "" {
		artist = parsedQuery.artist
	}
	if artist != "" {
		query = addArtistToQuery(query, artist)
	}

	return strings.TrimSpace(query)
}

type sceneName struct {
	artist string
	title  string
}

func parseSceneName(raw string) sceneName {
	name := titleFromFilename(raw)
	parsed := sceneName{title: strings.TrimSpace(name)}
	parsed.artist = artistFromFilename(raw)

	parts := strings.Split(name, " - ")
	if len(parts) >= 3 && isSceneDate(parts[1]) {
		parsed.artist = strings.TrimSpace(parts[0])
		parsed.title = strings.TrimSpace(strings.Join(parts[2:], " - "))

		return parsed
	}

	// Plex normalizes punctuation: `Artist - 2026-11-23 - Title` can arrive
	// as `Artist 2026 11 23 Title`, and a compact `YYYYMMDD` date can lose
	// its hyphens. Recover artist/title from artist + date + title names.
	if artist, title, ok := parseNormalizedSceneName(name); ok {
		parsed.artist = artist
		parsed.title = title

		return parsed
	}

	return parsed
}

// parseNormalizedSceneName recognizes `Artist <date> Title` names where the
// date is `YYYY-MM-DD`, `YYYYMMDD`, or `YYYY MM DD`, with optional standalone
// `-` separators left by punctuation normalization. Artist and title must be
// non-empty. It is called on an already base-name-cleaned string.
func parseNormalizedSceneName(name string) (artist, title string, ok bool) {
	fields := strings.Fields(name)
	tokens := make([]string, 0, len(fields))
	for _, field := range fields {
		if field == "-" {
			continue
		}
		tokens = append(tokens, field)
	}

	for i := 0; i < len(tokens); i++ {
		dateLen := sceneDateLength(tokens[i:])
		if dateLen == 0 {
			continue
		}
		if i == 0 {
			continue
		}

		artist = strings.TrimSpace(strings.Join(tokens[:i], " "))
		title = strings.TrimSpace(strings.Join(tokens[i+dateLen:], " "))
		title = strings.TrimSpace(strings.TrimPrefix(title, "-"))
		if artist != "" && title != "" {
			return artist, title, true
		}
	}

	return "", "", false
}

// sceneDateLength returns the number of tokens forming a valid date at the
// start of tokens, or 0.
func sceneDateLength(tokens []string) int {
	if len(tokens) == 0 {
		return 0
	}
	if isSceneDate(tokens[0]) || isCompactSceneDate(tokens[0]) {
		return 1
	}
	if len(tokens) >= 3 && isValidDate(tokens[0], tokens[1], tokens[2]) {
		return 3
	}

	return 0
}

func isCompactSceneDate(s string) bool {
	_, err := time.Parse("20060102", strings.TrimSpace(s))

	return err == nil
}

func isValidDate(year, month, day string) bool {
	_, err := time.Parse("2006-01-02", strings.TrimSpace(year)+"-"+strings.TrimSpace(month)+"-"+strings.TrimSpace(day))

	return err == nil
}

func artistFromFilename(raw string) string {
	name := titleFromFilename(raw)
	parts := strings.Split(name, " - ")
	if len(parts) >= 3 && isSceneDate(parts[1]) {
		return strings.TrimSpace(parts[0])
	}

	if artist, _, ok := parseNormalizedSceneName(name); ok {
		return artist
	}

	if artist := artistFromContainingFolder(raw); artist != "" {
		return artist
	}

	return ""
}

func artistFromContainingFolder(raw string) string {
	name := titleFromFilename(raw)
	if name == "" {
		return ""
	}

	normalized := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	parts := strings.Split(normalized, "/")
	if len(parts) < 2 {
		return ""
	}

	folder := strings.TrimSpace(parts[len(parts)-2])
	if folder == "" || folder == "." || folder == ".." ||
		strings.EqualFold(folder, "pmvs") || strings.EqualFold(folder, "pmv") ||
		strings.EqualFold(folder, name) {
		return ""
	}

	return folder
}

func isSceneDate(s string) bool {
	_, err := time.Parse("2006-01-02", strings.TrimSpace(s))

	return err == nil
}

func addArtistToQuery(query, artist string) string {
	query = strings.TrimSpace(query)
	artist = strings.TrimSpace(artist)
	if query == "" {
		return artist
	}
	if artist == "" || containsFold(query, artist) {
		return query
	}

	return artist + " " + query
}

func containsFold(s, substr string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}

// searchWithFallback runs a scene search, retrying without a year on the first
// page and then with just the scene title (dropping a leading artist) on the
// same source. It returns the query that produced the result so a caller can
// fetch the matching next page. A year filter can over-constrain PornDB.
func (s *Service) searchWithFallback(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, scene.SearchQuery, error) {
	res, found, err := s.source.SearchScenes(ctx, q)
	if err != nil {
		return scene.SearchResult{}, false, q, err
	}
	if !matchNoResult(found, res) {
		return res, found, q, nil
	}

	// Retry without a year restriction, which can over-constrain PornDB. Only
	// the first page can justify changing the result set; deep pages must not
	// silently fall back to a different query.
	currentQ := q
	if q.Year > 0 && q.Page <= 1 {
		res, found, currentQ, err = s.searchWithoutYear(ctx, currentQ)
		if err != nil {
			return scene.SearchResult{}, false, currentQ, err
		}
		if !matchNoResult(found, res) {
			return res, found, currentQ, nil
		}
	}

	// If artist + title didn't match, retry with just the scene title on the
	// same source. Keep filename, raw path, source hint, paging, and (possibly
	// cleared) year so scene source fidelity is preserved.
	if titleOnly := titleOnlyQuery(q); titleOnly != "" && !strings.EqualFold(titleOnly, currentQ.Title) {
		retry := currentQ
		retry.Title = titleOnly
		s.logger.Debug("plex match retrying with title only", "query", currentQ.Title, "title_only", titleOnly, "source", currentQ.SourceHint)

		res, found, err = s.source.SearchScenes(ctx, retry)

		return res, found, retry, err
	}

	return res, found, currentQ, nil
}

func matchNoResult(found bool, res scene.SearchResult) bool {
	return !found && noMatch(res)
}

func (s *Service) searchWithoutYear(ctx context.Context, currentQ scene.SearchQuery) (scene.SearchResult, bool, scene.SearchQuery, error) {
	s.logger.Debug("plex match retrying without year", "query", currentQ.Title, "year", currentQ.Year)
	currentQ.Year = 0

	res, found, err := s.source.SearchScenes(ctx, currentQ)

	return res, found, currentQ, err
}

func noMatch(res scene.SearchResult) bool {
	return len(res.Scenes) == 0 && res.Total == 0
}

// titleOnlyQuery returns a scene title without a leading artist name. It
// accepts already-clean match queries as well as raw artist/title names.
func titleOnlyQuery(q scene.SearchQuery) string {
	title := strings.TrimSpace(titleFromFilename(q.Title))
	if title == "" {
		return ""
	}

	artist := artistFromFilename(q.Filename)
	if artist == "" {
		artist = artistFromFilename(q.Title)
	}
	if artist != "" {
		title = removeArtistPrefix(title, artist)
	}

	return strings.TrimSpace(title)
}

func removeArtistPrefix(title, artist string) string {
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	if artist == "" || len(title) < len(artist) {
		return title
	}
	if !strings.EqualFold(title[:len(artist)], artist) {
		return title
	}

	rest := strings.TrimSpace(title[len(artist):])
	rest = strings.TrimSpace(strings.TrimPrefix(rest, "-"))
	if rest == "" {
		return title
	}

	return rest
}

func (s *Service) page(scenes []scene.Scene, total int, paging plex.Paging, match bool) plex.MediaContainer {
	paging = normalizePaging(paging, s.pageSizeOrDefault())
	start := paging.Start
	if start > len(scenes) {
		start = len(scenes)
	}

	end := len(scenes)
	if paging.Size < len(scenes)-start {
		end = start + paging.Size
	}
	window := scenes[start:end]

	md := make([]plex.Metadata, 0, len(window))
	for _, sc := range window {
		if !hasUsableGUID(sc) {
			continue
		}
		var item plex.Metadata
		if match {
			item = SceneToPlexMatch(sc, s.identifier, s.logger)
		} else {
			item = SceneToPlexMetadata(sc, s.identifier, s.logger)
		}
		s.trackCollections(item)
		md = append(md, item)
	}

	return plex.MediaContainer{
		Offset:     start,
		TotalSize:  total,
		Identifier: s.identifier,
		Size:       len(md),
		Metadata:   md,
	}
}

// trackCollections records collection membership for served scenes.
func (s *Service) trackCollections(md plex.Metadata) {
	if len(md.Collection) == 0 {
		return
	}
	s.collectionsMu.Lock()
	defer s.collectionsMu.Unlock()
	for _, c := range md.Collection {
		key := CollectionRatingKey(c.Tag)
		st, ok := s.collectionMembers[key]
		if !ok {
			st = &collectionState{members: map[string]plex.Metadata{}}
			s.collectionMembers[key] = st
		}
		st.meta = c
		member := md
		member.Collection = nil
		st.members[member.RatingKey] = member
	}
}

// CollectionChildren returns the members of a collection (Plex `collection`
// feature key target). Unknown collections return an empty page.
func (s *Service) CollectionChildren(id string, paging plex.Paging) plex.MediaContainer {
	id = strings.TrimSpace(id)
	s.collectionsMu.Lock()
	defer s.collectionsMu.Unlock()

	var members []plex.Metadata
	if st, ok := s.collectionMembers[id]; ok {
		members = make([]plex.Metadata, 0, len(st.members))
		for _, m := range st.members {
			members = append(members, m)
		}
		slices.SortFunc(members, func(a, b plex.Metadata) int { return strings.Compare(a.RatingKey, b.RatingKey) })
	}

	return s.container(pageSlice(members, paging, s.pageSizeOrDefault()), len(members), paging)
}

func pageSlice(items []plex.Metadata, paging plex.Paging, defaultSize int) []plex.Metadata {
	paging = normalizePaging(paging, defaultSize)
	start := paging.Start
	if start > len(items) {
		start = len(items)
	}
	end := len(items)
	if paging.Size < len(items)-start {
		end = start + paging.Size
	}

	return items[start:end]
}

func (s *Service) container(md []plex.Metadata, total int, paging plex.Paging) plex.MediaContainer {
	return plex.MediaContainer{
		Offset:     max0(paging.Start),
		TotalSize:  total,
		Identifier: s.identifier,
		Size:       len(md),
		Metadata:   md,
	}
}

func max0(v int) int {
	if v < 0 {
		return 0
	}

	return v
}

// Metadata implements the Plex metadata feature: retrieve a scene by ratingKey.
func (s *Service) Metadata(ctx context.Context, ratingKey string) (plex.MediaContainer, bool, error) {
	sc, found, err := s.source.GetSceneByID(ctx, ratingKey)
	if err != nil {
		return plex.MediaContainer{}, false, err
	}
	if !found || !hasUsableGUID(sc) {
		return plex.MediaContainer{}, false, nil
	}
	md := SceneToPlexMetadata(sc, s.identifier, s.logger)
	s.trackCollections(md)

	return plex.MediaContainer{
		Offset:     0,
		TotalSize:  1,
		Identifier: s.identifier,
		Size:       1,
		Metadata:   []plex.Metadata{md},
	}, true, nil
}

// Images returns all image assets for a scene.
func (s *Service) Images(ctx context.Context, ratingKey string) (plex.MediaContainer, bool, error) {
	sc, found, err := s.source.GetSceneByID(ctx, ratingKey)
	if err != nil {
		return plex.MediaContainer{}, false, err
	}
	if !found || !hasUsableGUID(sc) {
		return plex.MediaContainer{}, false, nil
	}
	title := sc.Title
	imgs := sceneImages(sc, title)

	return plex.MediaContainer{
		Offset:     0,
		TotalSize:  len(imgs),
		Identifier: s.identifier,
		Size:       len(imgs),
		Image:      imgs,
	}, true, nil
}

// extractSceneID resolves a match guid hint to a source scene id. Only this
// provider's own GUIDs are accepted; external GUIDs (imdb://, porndb://, a bare
// id, etc.) are treated as search hints rather than direct scene identifiers.
func (s *Service) extractSceneID(guid string) (string, bool) {
	guid = strings.TrimSpace(guid)
	if guid == "" {
		return "", false
	}
	scheme, rest, ok := strings.Cut(guid, "://")
	if !ok || !strings.EqualFold(scheme, s.identifier) {
		return "", false
	}

	// Own GUIDs are {identifier}://movie/{ratingKey}.
	kind, id, ok := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	if !ok || !strings.EqualFold(kind, plex.TypeMovie) || id == "" {
		return "", false
	}
	if strings.Contains(id, "/") {
		return "", false
	}

	return id, true
}

// titleFromFilename derives a search title from a media file path.
func titleFromFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	// strip directory
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	// strip extension
	if i := strings.LastIndex(name, "."); i > 0 {
		name = name[:i]
	}
	name = strings.TrimSpace(name)

	return name
}

// ParsePaging extracts Plex paging parameters from header or query strings.
// Plex media providers send a 1-based X-Plex-Container-Start (default 1), so
// wire value 1 maps to offset 0. A wire value of 0 is also treated as offset 0.
// Values are clamped to keep upstream queries bounded.
func ParsePaging(startRaw, sizeRaw string, defaultSize int) plex.Paging {
	p := plex.Paging{Start: 0, Size: defaultSize}
	if startRaw != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(startRaw)); err == nil && n > 0 {
			p.Start = n - 1
		}
	}
	if sizeRaw != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(sizeRaw)); err == nil && n > 0 {
			p.Size = n
		}
	}

	return normalizePaging(p, defaultSize)
}

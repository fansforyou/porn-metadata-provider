package provider

import (
	"context"
	"log/slog"
	"regexp"
	"strconv"
	"strings"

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
// always matches the provider-id format.
func ProviderIdentifier(slug string) string {
	slug = strings.Trim(providerSlugInvalid.ReplaceAllString(strings.TrimSpace(slug), "."), ".")
	if slug == "" {
		return ProviderIdentifierPrefix
	}

	return ProviderIdentifierPrefix + "." + slug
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

// NewService constructs a Service from a source. The provider identifier and
// title are taken from the source (both must be non-empty), and the provider
// is mounted at "/<source name>" by default (override with WithBasePath).
func NewService(source SceneSource, opts ...Option) *Service {
	if source == nil {
		panic("provider: NewService called with a nil source")
	}
	identifier := strings.TrimSpace(source.Identifier())
	title := strings.TrimSpace(source.Title())
	if identifier == "" {
		panic("provider: source identifier is empty")
	}
	if title == "" {
		panic("provider: source title is empty")
	}

	s := &Service{
		source:     source,
		identifier: identifier,
		title:      title,
		version:    ProviderVersion,
		pageSize:   DefaultPageSize,
		basePath:   normalizeBasePath(source.Name()),
		logger:     slog.Default(),
	}
	for _, o := range opts {
		o(s)
	}

	return s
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
			Feature: []plex.Feature{
				{Type: plex.FeatureMetadata, Key: MetadataFeaturePath},
				{Type: plex.FeatureMatch, Key: MatchFeaturePath},
			},
		},
	}
}

// MatchRequestHints carries contextual hints extracted from a match request.
type MatchRequestHints struct {
	Title    string
	Year     int
	Filename string
	Guid     string
}

// Match implements the Plex match feature for movie scenes.
//
// Only type=1 (movie) requests are supported; anything else returns an empty
// MediaContainer. Results are ordered best-first; when manual is false only
// the single best match is returned. Paging is applied.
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
	if query == "" && year == 0 {
		s.logger.Debug("plex match has no searchable hints")

		return empty, nil
	}

	// Fetch only the upstream page the caller needs. Over-fetching a page
	// window would exceed PornDB's per_page limit for deep pages.
	limit, page, skip := upstreamPage(manual, paging)
	s.logger.Debug("plex match searching",
		"query", query,
		"year", year,
		"limit", limit,
		"page", page,
		"skip", skip,
	)

	result, found, err := s.searchWithFallback(ctx, scene.SearchQuery{
		Title:    query,
		Year:     year,
		Filename: req.Filename,
		Guid:     req.Guid,
		Limit:    limit,
		Page:     page,
	})
	if err != nil {
		// A source error is not the same as "no match"; surface it.
		s.logger.Debug("plex match search failed", "query", query, "year", year, "err", err)

		return empty, err
	}

	// Drop the leading items the caller already paged past within this
	// upstream page before filtering unusable scenes.
	result.Scenes = applySkip(result.Scenes, skip)

	scenes := validScenes(result.Scenes)
	s.logger.Debug("plex match search results",
		"query", query,
		"year", year,
		"found", found,
		"scenes", len(scenes),
		"titles", sceneTitles(scenes),
		"total", result.Total,
	)
	if !found || len(scenes) == 0 {
		return empty, nil
	}

	return s.buildMatchPage(manual, paging, scenes, result.Total), nil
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

	return s.page([]scene.Scene{sc}, 1, paging), true, nil
}

// matchPage builds the match MediaContainer, honoring manual vs best-only.
func (s *Service) matchPage(result scene.SearchResult, manual bool, paging plex.Paging) plex.MediaContainer {
	if !manual {
		// Automatic matches return only the best result, regardless of the
		// requested page offset.
		paging.Start = 0

		return s.page(result.Scenes[:1], 1, paging)
	}

	total := len(result.Scenes)
	if result.Total > total {
		total = result.Total
	}

	return s.page(result.Scenes, total, paging)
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

// hasUsableGUID reports whether a scene can be addressed by Plex. A source id
// that sanitizes to an empty ratingKey would otherwise produce an unrouteable
// metadata item.
func hasUsableGUID(sc scene.Scene) bool {
	return sc.GUID != "" && SceneRatingKey(sc) != ""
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

func matchQuery(req plex.MatchRequest) string {
	query := strings.TrimSpace(req.Title)
	if query == "" {
		query = titleFromFilename(req.Filename)
	}

	return query
}

func (s *Service) searchWithFallback(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	res, found, err := s.source.SearchScenes(ctx, q)
	if err != nil {
		return scene.SearchResult{}, false, err
	}
	if found {
		return res, true, nil
	}
	// Retry without a year restriction, which can over-constrain PornDB.
	if q.Year > 0 {
		s.logger.Debug("plex match retrying without year", "query", q.Title, "year", q.Year)
		q.Year = 0

		return s.source.SearchScenes(ctx, q)
	}

	return scene.SearchResult{}, false, nil
}

func (s *Service) page(scenes []scene.Scene, total int, paging plex.Paging) plex.MediaContainer {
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
		md = append(md, SceneToPlexMetadata(sc, s.identifier))
	}

	return plex.MediaContainer{
		Offset:     start,
		TotalSize:  total,
		Identifier: s.identifier,
		Size:       len(md),
		Metadata:   md,
	}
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
	md := SceneToPlexMetadata(sc, s.identifier)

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
// start is 1-based on the wire and normalized to a 0-based offset; a wire
// value of 0 is also treated as offset 0. Values are clamped to keep upstream
// queries bounded.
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

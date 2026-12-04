package porndb

import (
	"context"
	"log/slog"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// Source is a SceneSource backed by The PornDB API (api.theporndb.net).
type Source struct {
	client            *openapi.Client
	logger            *slog.Logger
	performerResolver PerformerResolver
}

// SourceOption configures a Source.
type SourceOption func(*Source)

// WithPerformerResolver injects the PerformerResolver used to resolve
// performers. Defaults to a PornDB-backed resolver; inject a wrapping
// implementation (e.g. in-memory caching) here.
func WithPerformerResolver(r PerformerResolver) SourceOption {
	return func(s *Source) { s.performerResolver = r }
}

// WithPerformerLookup injects a PerformerLookup for the default
// PornDB-backed PerformerResolver. Use this to plug in a caching
// PerformerLookup without replacing performer resolution itself.
func WithPerformerLookup(lookup PerformerLookup) SourceOption {
	return func(s *Source) {
		s.performerResolver = NewPornDBPerformerResolver(s.logger, lookup)
	}
}

// NewSource constructs a Source backed by a PornDB OpenAPI client. logger
// receives diagnostics and must be non-nil.
func NewSource(logger *slog.Logger, client *openapi.Client, opts ...SourceOption) *Source {
	s := &Source{client: client, logger: logger}
	s.performerResolver = NewPornDBPerformerResolver(logger, NewOpenAPIPerformerLookup(client, logger))
	for _, o := range opts {
		o(s)
	}

	return s
}

// SearchScenes implements SceneSource.
func (s *Source) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	params := searchScenesParams(q)

	s.logger.Debug("porndb: searching scenes",
		"q", q.Title,
		"year", q.Year,
		"limit", q.Limit,
		"page", q.Page,
	)

	// Nothing to search for: not found rather than an error.
	if !params.Q.Set && !params.Year.Set {
		return scene.SearchResult{}, false, nil
	}

	ok, err := s.client.SearchScenes(ctx, params)
	if err != nil {
		s.logger.Debug("porndb: search failed", "q", q.Title, "year", q.Year, "err", err)

		return scene.SearchResult{}, false, err
	}
	if ok == nil {
		s.logger.Debug("porndb: search returned no response", "q", q.Title, "year", q.Year)

		return scene.SearchResult{}, false, nil
	}

	out := s.buildSearchResult(ctx, ok)
	if s.logger.Enabled(ctx, slog.LevelDebug) {
		s.logger.Debug("porndb: search results",
			"q", q.Title,
			"year", q.Year,
			"scenes", len(out.Scenes),
			"titles", searchResultTitles(out),
			"total", out.Total,
		)
	}
	if len(out.Scenes) == 0 {
		// Keep the known total: an empty page is not the same as no match.
		return out, false, nil
	}

	return out, true, nil
}

// searchResultTitles returns scene titles for debug logging.
func searchResultTitles(result scene.SearchResult) []string {
	titles := make([]string, 0, len(result.Scenes))
	for _, sc := range result.Scenes {
		titles = append(titles, sc.Title)
	}

	return titles
}

func searchScenesParams(q scene.SearchQuery) openapi.SearchScenesParams {
	params := openapi.SearchScenesParams{}
	if title := strings.TrimSpace(q.Title); title != "" {
		params.Q = openapi.NewOptString(title)
	}
	if q.Year > 0 {
		params.Year = openapi.NewOptInt(q.Year)
	}
	if q.Limit > 0 {
		params.PerPage = openapi.NewOptInt(min(q.Limit, provider.MaxPageSize))
	}
	if q.Page > 0 {
		params.Page = openapi.NewOptInt(q.Page)
	}

	return params
}

func (s *Source) buildSearchResult(ctx context.Context, ok *openapi.SearchScenesOK) scene.SearchResult {
	out := scene.SearchResult{Scenes: make([]scene.Scene, 0, len(ok.Data))}
	for i := range ok.Data {
		sc := s.mapSceneResource(ctx, ok.Data[i])
		if sc.GUID == "" {
			// scene.Scene.GUID is required; drop scenes with no stable id
			s.logger.Info("porndb: dropping scene with missing id",
				"operation", "searchScenes",
				"title", sc.Title,
				"external_guid", stringValue(sc.ExternalGUID),
			)

			continue
		}
		out.Scenes = append(out.Scenes, sc)
	}
	if m, hasMeta := ok.Meta.Get(); hasMeta {
		if t, hasTotal := m.Total.Get(); hasTotal {
			out.Total = t
		}
	}

	return out
}

// GetSceneByID implements SceneSource. The identifier may be a The PornDB
// UUID, slug, or numeric/site id.
func (s *Source) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return scene.Scene{}, false, nil
	}
	s.logger.Debug("porndb: getting scene", "identifier", id)
	res, err := s.client.GetScene(ctx, openapi.GetSceneParams{Identifier: id})
	if err != nil {
		s.logger.Debug("porndb: get scene failed", "identifier", id, "err", err)

		return scene.Scene{}, false, err
	}
	ok, isOK := res.(*openapi.GetSceneOK)
	if !isOK || ok == nil {
		s.logger.Debug("porndb: scene not found", "identifier", id)

		return scene.Scene{}, false, nil
	}
	data, found := ok.Data.Get()
	if !found {
		s.logger.Debug("porndb: scene not found", "identifier", id)

		return scene.Scene{}, false, nil
	}

	sc := s.mapSceneResource(ctx, data)
	if sc.GUID == "" {
		// scene.Scene.GUID is required; not-found rather than empty id
		s.logger.Info("porndb: dropping scene with missing id",
			"operation", "getScene",
			"title", sc.Title,
			"external_guid", stringValue(sc.ExternalGUID),
			"identifier", id,
		)

		return scene.Scene{}, false, nil
	}

	s.logger.Debug("porndb: scene found", "identifier", id, "id", sc.GUID, "title", sc.Title)

	return sc, true, nil
}

func (s *Source) mapSceneResource(ctx context.Context, r openapi.SceneResource) scene.Scene {
	sc := scene.Scene{
		GUID:           optStr(r.ID),
		Title:          optStr(r.Title),
		ExternalGUID:   externalGUID(optStr(r.ExternalID)),
		Description:    stringPtr(optStr(r.Description)),
		PosterURL:      urlPtr(bestPoster(r)),
		BackgroundURL:  urlPtr(bestBackground(r)),
		BackImageURL:   urlPtr(bestBackImage(r)),
		ExtraImageURLs: urlPtrs(extraImages(r)),
	}

	if v, ok := r.Duration.Get(); ok {
		d := time.Duration(v * float64(time.Second))
		sc.Duration = &d
	}
	if d, ok := r.Date.Get(); ok {
		sc.Date = &d
	}

	if site, ok := r.Site.Get(); ok {
		sc.Site = mapSite(site)
	}
	sc.Performers = s.mapPerformers(ctx, r.Performers)
	sc.Tags = mapTagNames(r.Tags)
	sc.Directors = mapDirectors(r.Directors)

	return sc
}

func mapSite(s openapi.SiteResource) *scene.Site {
	return &scene.Site{Name: optStr(s.Name)}
}

func (s *Source) mapPerformers(ctx context.Context, in []openapi.PerformerResource) []scene.Performer {
	// Performer picture lookups are independent; run them concurrently while
	// preserving the original performer order.
	type mappedPerformer struct {
		perf scene.Performer
		ok   bool
	}

	results := make([]mappedPerformer, len(in))
	var wg sync.WaitGroup
	for i, p := range in {
		wg.Add(1)
		go func(i int, p openapi.PerformerResource) {
			defer wg.Done()
			// A panic in one performer's mapping must not crash the service;
			// recover, log it, and drop just that performer.
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("porndb: recovered panic while mapping performer; dropping performer",
						"index", i,
						"name", optStr(p.Name),
						"panic", r,
						"stack", string(debug.Stack()),
					)
					results[i] = mappedPerformer{}
				}
			}()

			perf, ok, err := s.performerResolver.ResolvePerformer(ctx, p)
			if err != nil {
				// A resolution error drops just this performer.
				s.logger.Error("porndb: error resolving performer; dropping performer",
					"index", i, "name", optStr(p.Name), "err", err)
				results[i] = mappedPerformer{}

				return
			}
			results[i] = mappedPerformer{perf: perf, ok: ok}
		}(i, p)
	}
	wg.Wait()

	var out []scene.Performer
	for _, r := range results {
		if r.ok {
			out = append(out, r.perf)
		}
	}

	return out
}

func mapTagNames(in []openapi.TagResource) []string {
	var out []string
	for _, t := range in {
		if name := optStr(t.Name); name != "" {
			out = append(out, name)
		}
	}

	return out
}

func mapDirectors(in []openapi.DirectorResource) []scene.Person {
	var out []scene.Person
	for _, d := range in {
		if name := optStr(d.Name); name != "" {
			out = append(out, scene.Person{Name: name})
		}
	}

	return out
}

func bestPoster(r openapi.SceneResource) string {
	if v := optNilStr(r.PosterImage); v != "" {
		return v
	}
	if v := optNilStr(r.Poster); v != "" {
		return v
	}
	if p, ok := r.Posters.Get(); ok {
		if v := firstNonEmpty(optNilStr(p.Full), optNilStr(p.Large), optNilStr(p.Medium), optNilStr(p.Small)); v != "" {
			return v
		}
	}
	if v := optNilStr(r.Image); v != "" {
		return v
	}
	// Fall back to background art.

	return bestBackground(r)
}

func bestBackground(r openapi.SceneResource) string {
	if b, ok := r.Background.Get(); ok {
		if v := firstNonEmpty(optNilStr(b.Full), optNilStr(b.Large), optNilStr(b.Medium), optNilStr(b.Small)); v != "" {
			return v
		}
	}
	if v := optNilStr(r.Image); v != "" {
		return v
	}
	if v := optNilStr(r.BackImage); v != "" {
		return v
	}

	return ""
}

func bestBackImage(r openapi.SceneResource) string {
	if v := optNilStr(r.BackImage); v != "" {
		return v
	}
	if b, ok := r.BackgroundBack.Get(); ok {
		return firstNonEmpty(optNilStr(b.Full), optNilStr(b.Large), optNilStr(b.Medium), optNilStr(b.Small))
	}

	return ""
}

func extraImages(r openapi.SceneResource) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	add(optNilStr(r.Image))
	add(optNilStr(r.BackImage))
	add(optNilStr(r.Poster))
	add(optNilStr(r.PosterImage))
	if b, ok := r.Background.Get(); ok {
		add(optNilStr(b.Full))
		add(optNilStr(b.Large))
		add(optNilStr(b.Medium))
		add(optNilStr(b.Small))
	}
	if b, ok := r.BackgroundBack.Get(); ok {
		add(optNilStr(b.Full))
		add(optNilStr(b.Large))
		add(optNilStr(b.Medium))
		add(optNilStr(b.Small))
	}
	if p, ok := r.Posters.Get(); ok {
		add(optNilStr(p.Full))
		add(optNilStr(p.Large))
		add(optNilStr(p.Medium))
		add(optNilStr(p.Small))
	}
	if m, ok := r.Media.Get(); ok {
		add(optStr(m.URL))
	}

	return out
}

func urlPtr(raw string) *url.URL {
	u, _ := urlPtrChecked(raw)

	return u
}

// urlPtrChecked parses raw into an absolute URL. A nil URL is returned with a
// reason when raw is empty, unparseable, or not an absolute URL (scheme and
// host required).
func urlPtrChecked(raw string) (*url.URL, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "empty"
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, "parse_error: " + err.Error()
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, "not_absolute_url"
	}

	return u, ""
}

func urlPtrs(raws []string) []*url.URL {
	var out []*url.URL
	for _, raw := range raws {
		if u := urlPtr(raw); u != nil {
			out = append(out, u)
		}
	}

	return out
}

func externalGUID(externalID string) *string {
	if externalID == "" {
		return nil
	}

	guid := "porndb://external/" + externalID

	return &guid
}

func stringPtr(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

func stringValue(p *string) string {
	if p == nil {
		return ""
	}

	return *p
}

func optStr(o openapi.OptString) string {
	if v, ok := o.Get(); ok {
		return v
	}

	return ""
}

func optNilStr(o openapi.OptNilString) string {
	if v, ok := o.Get(); ok && !o.Null {
		return v
	}

	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}

	return ""
}

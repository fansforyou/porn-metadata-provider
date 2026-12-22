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
	pmpurl "github.com/fansforyou/porn-metadata-provider/internal/url"
)

// Source is a SceneSource backed by The PornDB API (api.theporndb.net).
type Source struct {
	client            Client
	logger            *slog.Logger
	performerResolver PerformerResolver
}

// NewSource constructs a Source backed by a PornDB OpenAPI client. logger
// receives diagnostics and must be non-nil.
func NewSource(logger *slog.Logger, client Client, performerResolver PerformerResolver) *Source {
	return &Source{client: client, logger: logger, performerResolver: performerResolver}
}

// CanMatch implements provider.MatchClassifier. PornDB is the catch-all for
// ordinary scenes, but it opts out of OnlyFans files and PMV-folder files
// that a more specific provider should handle.
func (s *Source) CanMatch(q scene.SearchQuery) bool {
	return provider.ClassifyMatch(q) == provider.MatchOther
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

	// A specific source owns this file; don't let the PornDB catch-all match it.
	if !s.CanMatch(q) {
		s.logger.Debug("porndb: search skipped; file is not a PornDB match", "q", q.Title, "filename", q.Filename, "guid", q.Guid)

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
		Description:    stringPtr(optNilStr(r.Description)),
		PosterURL:      pmpurl.URLPtr(bestPoster(r)),
		BackgroundURL:  pmpurl.URLPtr(bestBackground(r)),
		BackImageURL:   pmpurl.URLPtr(bestBackImage(r)),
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

func hasAnyPerformerPicture(p scene.Performer) bool {
	return p.ImageURL != nil || p.ThumbnailURL != nil || p.FaceURL != nil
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

			perf, ok := s.resolvePerformerForScene(ctx, i, p)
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

func (s *Source) resolvePerformerForScene(ctx context.Context, index int, p openapi.PerformerResource) (scene.Performer, bool) {
	perf, ok, err := s.performerResolver.ResolvePerformer(ctx, p)
		if err != nil {
		// A resolution error drops just this performer.
		s.logger.Error("porndb: error resolving performer; dropping performer",
			"index", index, "name", optStr(p.Name), "err", err)

		return scene.Performer{}, false
	}
	if !ok || hasAnyPerformerPicture(perf) {
		return perf, ok
	}

	s.fillMissingPerformerPictureFromSlug(ctx, p, &perf)

	return perf, true
}

func (s *Source) fillMissingPerformerPictureFromSlug(ctx context.Context, p openapi.PerformerResource, perf *scene.Performer) {
	name := strings.TrimSpace(optStr(p.Name))
	if name == "" {
		name = strings.TrimSpace(optStr(p.FullName))
	}
	slug := strings.TrimSpace(optStr(p.Slug))
	if slug == "" || strings.EqualFold(slug, name) {
		return
	}

	s.logger.Debug("porndb: performer has no picture after name lookup; retrying with slug",
		"name", name, "slug", slug)

	p2 := p
	p2.Name = openapi.NewOptString(slug)
	p2.FullName = openapi.OptString{}
	// Force the slug to be the lookup identifier for this retry.
	p2.ID = openapi.OptString{}
	p2.Slug = openapi.NewOptString(slug)
	p2.NumericID = openapi.OptInt{}

	perf2, ok2, err2 := s.performerResolver.ResolvePerformer(ctx, p2)
	if err2 != nil || !ok2 || !hasAnyPerformerPicture(perf2) {
		return
	}

	perf.ImageURL = perf2.ImageURL
	perf.ThumbnailURL = perf2.ThumbnailURL
	perf.FaceURL = perf2.FaceURL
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

func urlPtrs(raws []string) []*url.URL {
	var out []*url.URL
	for _, raw := range raws {
		if u := pmpurl.URLPtr(raw); u != nil {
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

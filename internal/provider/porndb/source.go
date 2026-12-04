package porndb

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

const (
	sourceName  = "porndb"
	sourceTitle = "The FansForYou PornDB Provider"
	httpTimeout = 30 * time.Second
)

// PornDBSource is a SceneSource backed by The PornDB API (api.theporndb.net).
type PornDBSource struct {
	client *Client
	name   string
	logger *slog.Logger
}

// NewPornDBSource constructs a PornDBSource.
//
// baseURL is the API root (e.g. https://api.theporndb.net); token is a
// The PornDB API token sent as "Authorization: Bearer <token>"; logger
// receives info-level diagnostics and must be non-nil.
func NewPornDBSource(baseURL, token string, logger *slog.Logger, opts ...ClientOption) (*PornDBSource, error) {
	if logger == nil {
		return nil, errors.New("porndb: logger is required")
	}

	sec := bearerSource{token: token}
	// Apply the source's HTTP guarantees to whichever client the options
	// selected, so a caller-supplied client cannot silently drop the timeout
	// or the 404 normalization.
	opts = append(opts, withClientGuard(httpTimeout))
	c, err := NewClient(baseURL, sec, opts...)
	if err != nil {
		return nil, err
	}

	return &PornDBSource{client: c, name: sourceName, logger: logger}, nil
}

// withClientGuard applies the source's HTTP guarantees to whichever client the
// preceding options selected. It runs last so a caller-supplied client cannot
// silently drop them.
func withClientGuard(timeout time.Duration) ClientOption {
	return optionFunc[clientConfig](func(cfg *clientConfig) {
		if cfg.Client == nil {
			cfg.Client = http.DefaultClient
		}
		if hc, ok := cfg.Client.(*http.Client); ok {
			if hc == nil {
				hc = http.DefaultClient
			}
			clone := *hc
			clone.Timeout = timeout
			base := clone.Transport
			if base == nil {
				base = http.DefaultTransport
			}
			clone.Transport = notFoundTransport{base: base}
			cfg.Client = &clone

			return
		}

		cfg.Client = guardedClient{base: cfg.Client, timeout: timeout}
	})
}

// guardedClient adds a timeout and 404 normalization to an http client that is
// not an *http.Client.
type guardedClient struct {
	base    requestDoer
	timeout time.Duration
}

// requestDoer is the subset of ogen's HTTP client used here.
type requestDoer interface {
	Do(*http.Request) (*http.Response, error)
}

func (c guardedClient) Do(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), c.timeout)
	resp, err := c.base.Do(req.WithContext(ctx))
	if err != nil {
		cancel()

		return nil, err
	}
	normalizeNotFound(resp)
	if resp.Body == nil {
		cancel()

		return resp, nil
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}

	return resp, nil
}

// cancelOnClose releases the request timeout once the response body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()

	return err
}

// notFoundTransport rewrites HTTP 404 responses to a JSON body that the
// generated client can decode into a not-found result.
type notFoundTransport struct{ base http.RoundTripper }

func (t notFoundTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	normalizeNotFound(resp)

	return resp, nil
}

// normalizeNotFound makes a 404 body decodable regardless of the upstream
// content type.
func normalizeNotFound(resp *http.Response) {
	if resp == nil || resp.StatusCode != http.StatusNotFound {
		return
	}
	body := []byte(`{"message":"not found"}`)
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.TransferEncoding = nil
	resp.Uncompressed = false
	if resp.Header != nil {
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Transfer-Encoding")
		resp.Header.Set("Content-Type", "application/json")
		resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
}

// NewPornDBSourceWithClient constructs a PornDBSource from an existing client
// (useful for tests pointing at a mock server). The source's HTTP timeout and
// 404 normalization are applied to a copy of the client. logger must be
// non-nil.
func NewPornDBSourceWithClient(c *Client, logger *slog.Logger) (*PornDBSource, error) {
	if logger == nil {
		return nil, errors.New("porndb: logger is required")
	}
	if c == nil {
		return nil, errors.New("porndb: client is required")
	}

	clone := *c
	cfg := clone.cfg
	withClientGuard(httpTimeout).applyClient(&cfg)
	clone.cfg = cfg

	return &PornDBSource{client: &clone, name: sourceName, logger: logger}, nil
}

// bearerSource supplies the "sanctum" security scheme.
type bearerSource struct {
	token string
}

// Sanctum implements SecuritySource.
func (b bearerSource) Sanctum(_ context.Context, _ OperationName) (Sanctum, error) {
	token := strings.TrimSpace(b.token)
	auth := token
	if token != "" && !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		auth = "Bearer " + token
	}

	return Sanctum{APIKey: auth}, nil
}

// Name implements SceneSource.
func (s *PornDBSource) Name() string { return s.name }

// Identifier implements SceneSource.
func (s *PornDBSource) Identifier() string { return provider.ProviderIdentifier(s.name) }

// Title implements SceneSource.
func (s *PornDBSource) Title() string { return sourceTitle }

// SearchScenes implements SceneSource.
func (s *PornDBSource) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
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

	out := buildSearchResult(ok, s.logger)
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

func searchScenesParams(q scene.SearchQuery) SearchScenesParams {
	params := SearchScenesParams{}
	if title := strings.TrimSpace(q.Title); title != "" {
		params.Q = NewOptString(title)
	}
	if q.Year > 0 {
		params.Year = NewOptInt(q.Year)
	}
	if q.Limit > 0 {
		params.PerPage = NewOptInt(min(q.Limit, provider.MaxPageSize))
	}
	if q.Page > 0 {
		params.Page = NewOptInt(q.Page)
	}

	return params
}

func buildSearchResult(ok *SearchScenesOK, logger *slog.Logger) scene.SearchResult {
	out := scene.SearchResult{Scenes: make([]scene.Scene, 0, len(ok.Data))}
	for i := range ok.Data {
		sc := mapSceneResource(ok.Data[i])
		if sc.GUID == "" {
			// scene.Scene.GUID is required; drop scenes with no stable id
			logger.Info("porndb: dropping scene with missing id",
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
func (s *PornDBSource) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return scene.Scene{}, false, nil
	}
	s.logger.Debug("porndb: getting scene", "identifier", id)
	res, err := s.client.GetScene(ctx, GetSceneParams{Identifier: id})
	if err != nil {
		s.logger.Debug("porndb: get scene failed", "identifier", id, "err", err)

		return scene.Scene{}, false, err
	}
	ok, isOK := res.(*GetSceneOK)
	if !isOK || ok == nil {
		s.logger.Debug("porndb: scene not found", "identifier", id)

		return scene.Scene{}, false, nil
	}
	data, found := ok.Data.Get()
	if !found {
		s.logger.Debug("porndb: scene not found", "identifier", id)

		return scene.Scene{}, false, nil
	}

	sc := mapSceneResource(data)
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

func mapSceneResource(r SceneResource) scene.Scene {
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
	sc.Performers = mapPerformers(r.Performers)
	sc.Tags = mapTagNames(r.Tags)
	sc.Directors = mapDirectors(r.Directors)

	return sc
}

func mapSite(s SiteResource) *scene.Site {
	return &scene.Site{Name: optStr(s.Name)}
}

func mapPerformers(in []PerformerResource) []scene.Performer {
	var out []scene.Performer
	for _, p := range in {
		name := optStr(p.Name)
		if name == "" {
			name = optStr(p.FullName)
		}
		if name == "" {
			continue
		}
		out = append(out, scene.Performer{
			Name:         name,
			ImageURL:     urlPtr(optNilStr(p.Image)),
			ThumbnailURL: urlPtr(optNilStr(p.Thumbnail)),
			FaceURL:      urlPtr(optNilStr(p.Face)),
		})
	}

	return out
}

func mapTagNames(in []TagResource) []string {
	var out []string
	for _, t := range in {
		if name := optStr(t.Name); name != "" {
			out = append(out, name)
		}
	}

	return out
}

func mapDirectors(in []DirectorResource) []scene.Person {
	var out []scene.Person
	for _, d := range in {
		if name := optStr(d.Name); name != "" {
			out = append(out, scene.Person{Name: name})
		}
	}

	return out
}

func bestPoster(r SceneResource) string {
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

func bestBackground(r SceneResource) string {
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

func bestBackImage(r SceneResource) string {
	if v := optNilStr(r.BackImage); v != "" {
		return v
	}
	if b, ok := r.BackgroundBack.Get(); ok {
		return firstNonEmpty(optNilStr(b.Full), optNilStr(b.Large), optNilStr(b.Medium), optNilStr(b.Small))
	}

	return ""
}

func extraImages(r SceneResource) []string {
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
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil
	}

	return u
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

func optStr(o OptString) string {
	if v, ok := o.Get(); ok {
		return v
	}

	return ""
}

func optNilStr(o OptNilString) string {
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

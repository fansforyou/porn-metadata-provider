package pmvhaven

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	pmpht "github.com/fansforyou/porn-metadata-provider/internal/http"
	pmpoht "github.com/fansforyou/porn-metadata-provider/internal/ogen/http"
	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
	pmpurl "github.com/fansforyou/porn-metadata-provider/internal/url"
)

const (
	// DefaultBaseURL is PMVHaven's public origin.
	DefaultBaseURL = "https://pmvhaven.com"
	// APIPath is appended to DefaultBaseURL.
	APIPath = "/api/videos"
	// UserAgent is sent with requests to PMVHaven.
	UserAgent = "fansforyou-porn-metadata-provider"
	// maxResponseBytes bounds response parsing.
	maxResponseBytes = 16 << 20
)

var idPattern = regexp.MustCompile(`^[a-f0-9]{24}$`)

// Source is a SceneSource backed by PMVHaven's undocumented JSON API.
type Source struct {
	baseURL *url.URL
	client  pmpht.Doer
	logger  *slog.Logger
}

// NewSource constructs a PMVHaven source. baseURL is the site origin, not the
// /api/videos path. A nil httpClient uses http.DefaultClient.
func NewSource(logger *slog.Logger, baseURL string, httpClient pmpht.Doer, httpTimeout time.Duration) (*Source, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}

	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return nil, fmt.Errorf("invalid PMVHaven base URL: %w", err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid PMVHaven base URL %q", baseURL)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery = ""
	parsed.Fragment = ""

	return &Source{
		baseURL: parsed,
		client:  pmpoht.GuardedHTTPClient(httpClient, httpTimeout),
		logger:  logger,
	}, nil
}

// SearchScenes implements provider.SceneSource.
func (s *Source) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	title := strings.TrimSpace(q.Title)
	if title == "" {
		s.logger.Debug("pmvhaven: search skipped; empty query", "filename", q.Filename, "guid", q.Guid)

		return scene.SearchResult{}, false, nil
	}
	if !s.CanMatch(q) {
		s.logger.Debug("pmvhaven: search skipped; not a PMV folder match", "q", title, "filename", q.Filename, "guid", q.Guid)

		return scene.SearchResult{}, false, nil
	}

	query := searchQuery(title, q.Limit, q.Page)
	s.logger.Debug("pmvhaven: searching scenes", "q", title, "query", query.Encode())

	var resp searchResponse
	notFound, err := s.getJSON(ctx, APIPath+"/search", query, &resp)
	if err != nil {
		return scene.SearchResult{}, false, err
	}
	if notFound {
		s.logger.Debug("pmvhaven: search not found", "q", title, "query", query.Encode())

		return scene.SearchResult{}, false, nil
	}
	if !resp.Success {
		s.logger.Debug("pmvhaven: search returned success=false", "q", title, "query", query.Encode())

		return scene.SearchResult{}, false, errors.New("PMVHaven search returned success=false")
	}

	out := s.mapSearchResponse(resp)
	found := len(out.Scenes) > 0
	s.logger.Debug("pmvhaven: search results",
		"q", title,
		"query", query.Encode(),
		"scenes", len(out.Scenes),
		"total", out.Total,
		"found", found,
	)

	return out, found, nil
}

// CanMatch implements provider.MatchClassifier. PMV files are identified by
// being inside a PMV or PMVs folder, so ordinary files are opted out without
// an upstream lookup. A strict OnlyFans file is not claimed even inside a PMV
// folder.
func (s *Source) CanMatch(q scene.SearchQuery) bool {
	return provider.ClassifyMatch(q) == provider.MatchPMV
}

func searchQuery(title string, limit, page int) url.Values {
	if limit <= 0 {
		limit = provider.MaxPageSize
	}
	if limit > provider.MaxPageSize {
		limit = provider.MaxPageSize
	}
	if page <= 0 {
		page = 1
	}

	query := url.Values{}
	query.Set("q", title)
	query.Set("limit", fmt.Sprint(limit))
	query.Set("page", fmt.Sprint(page))

	return query
}

func (s *Source) mapSearchResponse(resp searchResponse) scene.SearchResult {
	videos := resp.Videos
	if len(videos) == 0 {
		videos = resp.Data
	}

	out := scene.SearchResult{
		Scenes: make([]scene.Scene, 0, len(videos)),
		Total:  resp.Pagination.Total,
	}
	dropped := 0
	for i := range videos {
		sc := s.mapVideo(videos[i])
		if sc.GUID == "" {
			dropped++
			s.logger.Debug("pmvhaven: dropping scene with missing or invalid id", "title", sc.Title, "index", i)

			continue
		}
		out.Scenes = append(out.Scenes, sc)
	}
	if out.Total == 0 {
		out.Total = len(out.Scenes)
	}
	s.logger.Debug("pmvhaven: mapped search response",
		"raw_videos", len(videos),
		"scenes", len(out.Scenes),
		"dropped", dropped,
		"total", out.Total,
		"used_data_fallback", len(resp.Videos) == 0 && len(resp.Data) > 0,
		"pagination", resp.Pagination,
	)

	return out
}

// GetSceneByID implements provider.SceneSource. PMVHaven accepts current IDs
// and legacy oldId/oldDatabaseId values for the request, but returns the current
// _id; that current ID is used as the Plex ratingKey.
func (s *Source) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if !idPattern.MatchString(id) {
		s.logger.Debug("pmvhaven: scene id invalid; not querying", "identifier", id)

		return scene.Scene{}, false, nil
	}

	s.logger.Debug("pmvhaven: getting scene", "identifier", id)

	var resp singleResponse
	notFound, err := s.getJSON(ctx, APIPath+"/"+url.PathEscape(id), nil, &resp)
	if err != nil {
		return scene.Scene{}, false, err
	}
	if notFound {
		s.logger.Debug("pmvhaven: scene not found", "identifier", id)

		return scene.Scene{}, false, nil
	}
	if !resp.Success {
		s.logger.Debug("pmvhaven: scene returned success=false", "identifier", id)

		return scene.Scene{}, false, errors.New("PMVHaven scene returned success=false")
	}

	sc := s.mapVideo(resp.Data)
	if sc.GUID == "" {
		s.logger.Debug("pmvhaven: scene has missing or invalid id; dropping", "identifier", id, "title", sc.Title)

		return scene.Scene{}, false, nil
	}

	s.logger.Debug("pmvhaven: scene found", "identifier", id, "rating_key", sc.GUID, "title", sc.Title)

	return sc, true, nil
}

func (s *Source) getJSON(ctx context.Context, endpoint string, query url.Values, out any) (notFound bool, err error) {
	u := *s.baseURL
	u.Path = strings.TrimRight(u.Path, "/") + endpoint
	if query != nil {
		u.RawQuery = query.Encode()
	}

	requestURL := u.String()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return false, fmt.Errorf("failed to create PMVHaven request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", UserAgent)

	s.logger.Debug("pmvhaven: http request", "method", req.Method, "url", requestURL)

	resp, err := s.client.Do(req)
	if err != nil {
		s.logger.Debug("pmvhaven: http request failed", "method", req.Method, "url", requestURL, "err", err)

		return false, fmt.Errorf("PMVHaven request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if readErr != nil {
		s.logger.Debug("pmvhaven: read response failed", "url", requestURL, "err", readErr)

		return false, fmt.Errorf("failed to read PMVHaven response: %w", readErr)
	}
	s.logger.Debug("pmvhaven: http response",
		"method", req.Method,
		"url", requestURL,
		"status", resp.StatusCode,
		"status_text", resp.Status,
		"body_bytes", len(body),
		"truncated", len(body) >= maxResponseBytes,
	)
	if resp.StatusCode == http.StatusNotFound {
		s.logger.Debug("pmvhaven: http not found", "url", requestURL)

		return true, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.logger.Debug("pmvhaven: http error", "url", requestURL, "status", resp.StatusCode)

		return false, fmt.Errorf("PMVHaven returned HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		s.logger.Debug("pmvhaven: decode response failed", "url", requestURL, "err", err, "body_bytes", len(body))

		return false, fmt.Errorf("failed to decode PMVHaven response: %w", err)
	}

	return false, nil
}

func (s *Source) mapVideo(v video) scene.Scene {
	id := strings.ToLower(strings.TrimSpace(v.ID))
	sc := scene.Scene{
		Title:        strings.TrimSpace(v.Title),
		Description:  stringPtr(v.Description),
		PosterURL:    pmpurl.URLPtr(v.ThumbnailURL),
		Performers:   make([]scene.Performer, 0, len(v.StarsTags)),
		Tags:         make([]string, 0, len(v.Tags)),
		Site:         nil,
		ExternalGUID: nil,
	}

	if idPattern.MatchString(id) {
		sc.GUID = id
		external := "pmvhaven://video/" + id
		sc.ExternalGUID = &external
	}
	if uploader := strings.TrimSpace(v.UploaderUsername); uploader != "" {
		sc.Site = &scene.Site{Name: uploader}
	}
	if date, ok := parseTime(v.UploadDate); ok {
		sc.Date = &date
	}
	if v.DurationSeconds != nil && *v.DurationSeconds > 0 {
		d := time.Duration(*v.DurationSeconds * float64(time.Second))
		sc.Duration = &d
	}
	for _, tag := range v.Tags {
		tag = strings.TrimSpace(tag)
		if tag != "" {
			sc.Tags = append(sc.Tags, tag)
		}
	}
	for _, name := range v.StarsTags {
		name = strings.TrimSpace(name)
		if name != "" {
			sc.Performers = append(sc.Performers, scene.Performer{Name: name})
		}
	}

	s.logger.Debug("pmvhaven: mapped scene",
		"id", sc.GUID,
		"title", sc.Title,
		"has_poster", sc.PosterURL != nil,
		"has_date", sc.Date != nil,
		"has_duration", sc.Duration != nil,
		"has_site", sc.Site != nil,
		"tags", len(sc.Tags),
		"performers", len(sc.Performers),
		"has_external_guid", sc.ExternalGUID != nil,
	)

	return sc
}

func stringPtr(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	return &s
}

func parseTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}

	return time.Time{}, false
}

type searchResponse struct {
	Success    bool       `json:"success"`
	Videos     []video    `json:"videos"`
	Data       []video    `json:"data"`
	Pagination pagination `json:"pagination"`
}

type singleResponse struct {
	Success bool  `json:"success"`
	Data    video `json:"data"`
}

type pagination struct {
	Page  int `json:"page"`
	Limit int `json:"limit"`
	Total int `json:"total"`
}

type video struct {
	ID               string   `json:"_id"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	UploadDate       string   `json:"uploadDate"`
	DurationSeconds  *float64 `json:"durationSeconds"`
	UploaderUsername string   `json:"uploaderUsername"`
	Tags             []string `json:"tags"`
	StarsTags        []string `json:"starsTags"`
	ThumbnailURL     string   `json:"thumbnailUrl"`
}

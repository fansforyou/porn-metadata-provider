package onlyfans

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	pmpht "github.com/fansforyou/porn-metadata-provider/internal/http"
	pmpoht "github.com/fansforyou/porn-metadata-provider/internal/ogen/http"
	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
	porndbopenapi "github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
	pmpurl "github.com/fansforyou/porn-metadata-provider/internal/url"
)

const (
	// DefaultBaseURL is the OnlyFans API base URL.
	DefaultBaseURL = "https://v1.onlyfansapi.io"
	// APIKeyHeader is required by OnlyFans API.
	APIKeyHeader = "x-api-key"
	// UserAgent is sent with requests.
	UserAgent = pmpht.UserAgent
	// maxResponseBytes bounds response parsing.
	maxResponseBytes = 16 << 20
)

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

// Source is a SceneSource backed by OnlyFans API.
type Source struct {
	baseURL           *url.URL
	apiKey            string
	acctID            string
	client            pmpht.Doer
	logger            *slog.Logger
	cache             sync.Map
	performerResolver porndb.PerformerResolver
}

// NewSource constructs an OnlyFans source. acctID is the connected account ID
// returned by OnlyFans API account authentication, used for List Posts. It is
// not required for public profile lookup or synthesized matching. An optional
// PornDB performer resolver backfills missing or unavailable performer data;
// production uses PornDB's caching performer lookup.
func NewSource(logger *slog.Logger, baseURL, apiKey, acctID string, httpClient pmpht.Doer, httpTimeout time.Duration, performerResolvers ...porndb.PerformerResolver) (*Source, error) {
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
		return nil, fmt.Errorf("invalid OnlyFans API base URL: %w", err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid OnlyFans API base URL %q", baseURL)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery = ""
	parsed.Fragment = ""

	var performerResolver porndb.PerformerResolver
	if len(performerResolvers) > 0 {
		performerResolver = performerResolvers[0]
	}

	return &Source{
		baseURL:           parsed,
		apiKey:            strings.TrimSpace(apiKey),
		acctID:            strings.TrimSpace(acctID),
		client:            pmpoht.GuardedHTTPClient(httpClient, httpTimeout),
		logger:            logger,
		performerResolver: performerResolver,
	}, nil
}

// SearchScenes implements provider.SceneSource. Filenames matching
// `OnlyFans - <account ID> - <YYYY-MM-DD> - <post ID> - <title>` are parsed.
// Public profile data is used when available; hidden posts are synthesized.
func (s *Source) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	name, ok := onlyFansNameFromQuery(q)
	if !ok {
		s.logger.Debug("onlyfans: search skipped; no OnlyFans account ID", "title", q.Title, "filename", q.Filename)

		return scene.SearchResult{}, false, nil
	}

	sc, matchedPost := s.buildScene(ctx, name)
	s.cache.Store(sc.GUID, sc)
	s.logger.Debug("onlyfans: scene result",
		"account", name.accountID,
		"post_id", name.postID,
		"post_date", name.date,
		"rating_key", sc.GUID,
		"title", sc.Title,
		"matched_post", matchedPost,
		"matched_anything", true,
		"has_movie_thumb", sc.PosterURL != nil,
		"has_performer_picture", len(sc.Performers) > 0 && (sc.Performers[0].ImageURL != nil || sc.Performers[0].ThumbnailURL != nil || sc.Performers[0].FaceURL != nil),
		"movie_thumb", urlString(sc.PosterURL),
	)

	return scene.SearchResult{Scenes: []scene.Scene{sc}, Total: 1}, true, nil
}

func onlyFansNameFromQuery(q scene.SearchQuery) (onlyFansName, bool) {
	name := parseOnlyFansName(q.Filename)
	if name.accountID == "" {
		name = parseOnlyFansName(q.Title)
	}
	if name.accountID == "" || name.date == "" || name.postID == "" || name.title == "" {
		return onlyFansName{}, false
	}

	return name, true
}

// CanMatch implements provider.MatchClassifier. It reports whether q has the
// strict OnlyFans filename/title shape. Non-matching queries are opted out
// without an upstream lookup.
func (s *Source) CanMatch(q scene.SearchQuery) bool {
	return provider.IsOnlyFansMatch(q)
}

// GetSceneByID implements provider.SceneSource. IDs are `<account>-<postID>`.
// Cached match results are returned; pictureless cached performers are retried
// through PornDB. Otherwise a scene is synthesized and enriched when possible.
func (s *Source) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return scene.Scene{}, false, nil
	}

	if cached, ok := s.cache.Load(id); ok {
		if sc, ok := cached.(scene.Scene); ok {
			sc = s.withPerformerPictureFallback(ctx, sc)
			s.cache.Store(id, sc)

			return sc, true, nil
		}
	}

	name := parseOnlyFansSceneID(id)
	if name.accountID == "" || name.postID == "" {
		s.logger.Debug("onlyfans: invalid scene id", "identifier", id)

		return scene.Scene{}, false, nil
	}

	sc, matchedPost := s.buildScene(ctx, name)
	// The requested rating key is the item Plex is refreshing. Keep it stable
	// even when a legacy key had no date suffix and the rebuilt scene gained
	// one.
	if sc.GUID != id {
		sc.GUID = id
	}
	s.cache.Store(sc.GUID, sc)
	s.logger.Debug("onlyfans: scene by id result",
		"identifier", id,
		"rating_key", sc.GUID,
		"title", sc.Title,
		"matched_post", matchedPost,
		"matched_anything", true,
		"has_movie_thumb", sc.PosterURL != nil,
		"movie_thumb", urlString(sc.PosterURL),
	)

	return sc, true, nil
}

func (s *Source) buildScene(ctx context.Context, name onlyFansName) (scene.Scene, bool) {
	sc, matchedPost := s.buildSceneRaw(ctx, name)

	return s.withPerformerPictureFallback(ctx, sc), matchedPost
}

func (s *Source) buildSceneRaw(ctx context.Context, name onlyFansName) (scene.Scene, bool) {
	user, _, err := s.getUser(ctx, name.accountID)
	if err != nil {
		s.logger.Debug("onlyfans: public profile lookup failed; using synthesized creator", "account", name.accountID, "err", err)
	}

	sc := s.sceneFromName(name, user)
	if s.acctID == "" {
		s.logger.Debug("onlyfans: post matching disabled; no connected account ID", "account", name.accountID, "post_id", name.postID, "matched_post", false)

		return sc, false
	}

	// Fetch the exact post first: it works for older posts that are no longer
	// in the default List Posts window and gives metadata lookups the canonical
	// title even after a restart.
	post, ok, err := s.getPost(ctx, name.postID)
	if err != nil {
		s.logger.Debug("onlyfans: get post failed; falling back to list posts", "account", name.accountID, "post_id", name.postID, "err", err)
		ok = false
	}
	if ok {
		return s.mapPost(post, user, name), true
	}

	post, ok, err = s.findPost(ctx, name)
	if err != nil {
		s.logger.Debug("onlyfans: list posts failed; using synthesized scene", "account", name.accountID, "post_id", name.postID, "err", err, "matched_post", false)

		return sc, false
	}
	if ok {
		return s.mapPost(post, user, name), true
	}

	s.logger.Debug("onlyfans: no post match; using synthesized scene", "account", name.accountID, "post_id", name.postID, "matched_post", false)

	return sc, false
}

type onlyFansName struct {
	accountID string
	date      string
	postID    string
	title     string
}

func parseOnlyFansName(raw string) onlyFansName {
	name := titleFromFilename(raw)
	parts := strings.Split(name, " - ")
	if len(parts) < 5 || !strings.EqualFold(strings.TrimSpace(parts[0]), "OnlyFans") {
		return onlyFansName{}
	}

	parsed := onlyFansName{
		accountID: strings.TrimSpace(parts[1]),
		date:      strings.TrimSpace(parts[2]),
		postID:    strings.TrimSpace(parts[3]),
		title:     strings.TrimSpace(strings.Join(parts[4:], " - ")),
	}
	if parsed.accountID == "" || !isSceneDate(parsed.date) || !isNumeric(parsed.postID) || parsed.title == "" {
		return onlyFansName{}
	}

	return parsed
}

func isSceneDate(s string) bool {
	_, err := time.Parse("2006-01-02", strings.TrimSpace(s))

	return err == nil
}

func parseOnlyFansSceneID(id string) onlyFansName {
	id = strings.TrimSpace(id)
	parts := strings.Split(id, "-")
	if len(parts) < 2 {
		return onlyFansName{}
	}

	// New rating keys end in dYYYYMMDD so metadata lookups can recover the
	// scene date after a provider restart. Legacy keys end in the post ID.
	var date string
	if parsedDate, ok := parseRatingKeyDate(parts[len(parts)-1]); ok {
		date = parsedDate
		parts = parts[:len(parts)-1]
	}
	if len(parts) < 2 {
		return onlyFansName{}
	}

	postID := strings.TrimSpace(parts[len(parts)-1])
	if !isNumeric(postID) {
		return onlyFansName{}
	}
	accountID := strings.TrimSpace(strings.Join(parts[:len(parts)-1], "-"))
	if accountID == "" {
		return onlyFansName{}
	}

	return onlyFansName{accountID: accountID, date: date, postID: postID}
}

// ratingKeyDateToken encodes a YYYY-MM-DD date as the rating key suffix
// dYYYYMMDD. The leading letter keeps it distinguishable from a numeric post
// ID in legacy keys.
func ratingKeyDateToken(date string) string {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(date))
	if err != nil {
		return ""
	}

	return "d" + t.Format("20060102")
}

func parseRatingKeyDate(token string) (string, bool) {
	if len(token) != 9 || token[0] != 'd' || !isNumeric(token[1:]) {
		return "", false
	}
	t, err := time.Parse("20060102", token[1:])
	if err != nil {
		return "", false
	}

	return t.Format("2006-01-02"), true
}

func titleFromFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndex(name, "."); i > 0 {
		name = name[:i]
	}

	return strings.TrimSpace(name)
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

func (s *Source) getUser(ctx context.Context, username string) (user, bool, error) {
	endpoint := "/api/users/" + url.PathEscape(strings.TrimSpace(username))
	var resp apiResponse[user]
	notFound, err := s.getJSON(ctx, endpoint, nil, &resp)
	if err != nil || notFound {
		return user{}, false, err
	}
	if resp.StatusCode != 0 && resp.StatusCode != http.StatusOK {
		return user{}, false, fmt.Errorf("OnlyFans returned statusCode %d: %s", resp.StatusCode, resp.Message)
	}
	if !hasUserProfileData(resp.Data) {
		return user{}, false, nil
	}

	return resp.Data, true, nil
}

func hasUserProfileData(u user) bool {
	return strings.TrimSpace(u.Username) != "" ||
		strings.TrimSpace(u.Name) != "" ||
		strings.TrimSpace(u.DisplayName) != "" ||
		u.ID.String() != "" ||
		strings.TrimSpace(u.Avatar) != "" ||
		strings.TrimSpace(u.AvatarThumbs.C50) != "" ||
		strings.TrimSpace(u.AvatarThumbs.C144) != ""
}

func (s *Source) getPost(ctx context.Context, postID string) (post, bool, error) {
	if postID == "" || s.acctID == "" {
		return post{}, false, nil
	}
	endpoint := "/api/" + url.PathEscape(s.acctID) + "/posts/" + url.PathEscape(postID)
	var resp apiResponse[post]
	notFound, err := s.getJSON(ctx, endpoint, nil, &resp)
	if err != nil || notFound {
		return post{}, false, err
	}
	if resp.StatusCode != 0 && resp.StatusCode != http.StatusOK {
		return post{}, false, fmt.Errorf("OnlyFans returned statusCode %d: %s", resp.StatusCode, resp.Message)
	}
	if resp.Data.ID.String() == "" {
		return post{}, false, nil
	}

	return resp.Data, true, nil
}

func (s *Source) findPost(ctx context.Context, name onlyFansName) (post, bool, error) {
	if name.postID == "" || s.acctID == "" {
		return post{}, false, nil
	}
	posts, err := s.listPosts(ctx)
	if err != nil {
		return post{}, false, err
	}
	for _, p := range posts {
		if p.ID.String() == name.postID {
			return p, true, nil
		}
	}

	return post{}, false, nil
}

func (s *Source) listPosts(ctx context.Context) ([]post, error) {
	endpoint := "/api/" + url.PathEscape(s.acctID) + "/posts"
	var resp apiResponse[json.RawMessage]
	notFound, err := s.getJSON(ctx, endpoint, nil, &resp)
	if err != nil {
		return nil, err
	}
	if notFound {
		return nil, nil
	}
	if resp.StatusCode != 0 && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OnlyFans returned statusCode %d: %s", resp.StatusCode, resp.Message)
	}
	if len(resp.Data) == 0 {
		return nil, nil
	}

	// List Posts has been observed both as a bare array and wrapped in a
	// {"list": [...]} page object, so accept either shape.
	var posts []post
	if err := json.Unmarshal(resp.Data, &posts); err == nil {
		return posts, nil
	}
	var page struct {
		List []post `json:"list"`
	}
	if err := json.Unmarshal(resp.Data, &page); err != nil {
		return nil, fmt.Errorf("failed to decode OnlyFans posts: %w", err)
	}

	return page.List, nil
}

func (s *Source) getJSON(ctx context.Context, endpoint string, query url.Values, out any) (notFound bool, err error) {
	u := *s.baseURL
	u.Path = strings.TrimRight(u.Path, "/") + endpoint
	if query != nil {
		u.RawQuery = query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return false, fmt.Errorf("failed to create OnlyFans request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if s.apiKey != "" {
		req.Header.Set(APIKeyHeader, s.apiKey)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("OnlyFans request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if readErr != nil {
		return false, fmt.Errorf("failed to read OnlyFans response: %w", readErr)
	}
	s.logger.Debug("onlyfans: http response", "url", req.URL.String(), "status", resp.StatusCode, "body_bytes", len(body))
	if resp.StatusCode == http.StatusNotFound {
		return true, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("OnlyFans returned HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return false, fmt.Errorf("failed to decode OnlyFans response: %w", err)
	}

	return false, nil
}

func (s *Source) sceneFromName(name onlyFansName, u user) scene.Scene {
	title := strings.TrimSpace(name.title)
	if title == "" {
		title = "OnlyFans post " + name.postID
	}
	postID := name.postID
	if postID == "" {
		postID = "0"
	}

	sc := scene.Scene{
		GUID:        ratingKey(name.accountID, postID, name.date),
		Title:       title,
		Description: stringPtr("OnlyFans post " + postID + " by " + displayName(u, name.accountID)),
		Date:        parseDate(name.date),
		Site:        &scene.Site{Name: displayName(u, name.accountID)},
		Performers:  []scene.Performer{performer(u, name.accountID)},
		Tags:        []string{"OnlyFans"},
	}
	external := externalGUID(name.accountID, postID)
	sc.ExternalGUID = &external

	return sc
}

func (s *Source) mapPost(p post, u user, name onlyFansName) scene.Scene {
	accountID := name.accountID
	if accountID == "" {
		accountID = p.Author.Username
	}
	postID := p.ID.String()
	if postID == "" {
		postID = name.postID
	}

	// The filename carries the curated title Plex matched on; prefer it over
	// the post caption, which may contain marketing text or hashtags. Cold
	// metadata lookups have no filename title, so the post text is used then.
	title := strings.TrimSpace(name.title)
	if title == "" {
		title = strings.TrimSpace(stripHTML(p.Text))
	}
	if title == "" {
		title = "OnlyFans post " + postID
	}

	// Prefer public profile data, then artwork embedded in the post's author.
	creator := withAuthorPicture(u, p.Author)
	creator = withAuthorIdentity(creator, p.Author)

	sc := scene.Scene{
		Title:       title,
		Description: stringPtr(strings.TrimSpace(stripHTML(p.Text))),
		Date:        parseDate(p.PostedAt),
		Site:        &scene.Site{Name: displayName(creator, accountID)},
		Performers:  []scene.Performer{performer(creator, accountID)},
		Tags:        []string{"OnlyFans"},
	}
	if sc.Date == nil {
		sc.Date = parseDate(name.date)
	}
	sc.GUID = ratingKey(accountID, postID, dateString(sc.Date))
	if len(p.Media) > 0 {
		m := p.Media[0]
		sc.PosterURL = firstURL(m.Files.Thumb.URL, m.Files.SquarePreview.URL, m.Files.Preview.URL, m.Files.Full.URL)
		sc.BackgroundURL = firstURL(m.Files.Full.URL, m.Files.Preview.URL)
		if m.Duration > 0 {
			d := time.Duration(m.Duration * float64(time.Second))
			sc.Duration = &d
		}
	}
	external := externalGUID(accountID, postID)
	sc.ExternalGUID = &external

	return sc
}

func displayName(u user, fallback string) string {
	for _, name := range []string{u.Name, u.DisplayName, u.Username, fallback} {
		if strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}

	return "Unknown"
}

func performer(u user, fallback string) scene.Performer {
	avatar := pmpurl.URLPtr(u.Avatar)
	thumb := pmpurl.URLPtr(u.AvatarThumbs.C144)
	face := pmpurl.URLPtr(u.AvatarThumbs.C50)

	return scene.Performer{Name: displayName(u, fallback), ImageURL: avatar, ThumbnailURL: thumb, FaceURL: face}
}

// withPerformerPictureFallback uses PornDB when OnlyFans profile, embedded
// author, or other performer picture data did not produce a usable image.
func (s *Source) withPerformerPictureFallback(ctx context.Context, sc scene.Scene) scene.Scene {
	if s.performerResolver == nil {
		return sc
	}

	for i := range sc.Performers {
		sc.Performers[i] = s.resolvePerformerPicture(ctx, sc.Performers[i])
	}

	return sc
}

func (s *Source) resolvePerformerPicture(ctx context.Context, p scene.Performer) scene.Performer {
	if scenePerformerHasPicture(p) {
		return p
	}

	name := strings.TrimSpace(p.Name)
	if name == "" {
		return p
	}

	resolved, ok, err := s.performerResolver.ResolvePerformer(ctx, pornDBPerformerResource(name))
	if err != nil {
		s.logger.Debug("onlyfans: PornDB performer lookup failed; keeping OnlyFans performer", "name", name, "err", err)

		return p
	}
	if !ok {
		s.logger.Debug("onlyfans: PornDB performer not found; keeping OnlyFans performer", "name", name)

		return p
	}

	if p.ImageURL == nil {
		p.ImageURL = resolved.ImageURL
	}
	if p.ThumbnailURL == nil {
		p.ThumbnailURL = resolved.ThumbnailURL
	}
	if p.FaceURL == nil {
		p.FaceURL = resolved.FaceURL
	}

	return p
}

func scenePerformerHasPicture(p scene.Performer) bool {
	return p.ImageURL != nil || p.ThumbnailURL != nil || p.FaceURL != nil
}

func pornDBPerformerResource(name string) porndbopenapi.PerformerResource {
	return porndbopenapi.PerformerResource{
		Name:     porndbopenapi.NewOptString(name),
		FullName: porndbopenapi.NewOptString(name),
		Slug:     porndbopenapi.NewOptString(pornDBPerformerSlug(name)),
	}
}

func pornDBPerformerSlug(name string) string {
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

// withAuthorPicture backfills missing profile-picture URLs from the post's
// embedded author. Public profile lookups can fail, or return a profile with
// no avatar, while post data still carries creator artwork.
func withAuthorPicture(u, author user) user {
	fillURLIfEmpty(&u.Avatar, author.Avatar)
	fillURLIfEmpty(&u.AvatarThumbs.C50, author.AvatarThumbs.C50)
	fillURLIfEmpty(&u.AvatarThumbs.C144, author.AvatarThumbs.C144)

	return u
}

func withAuthorIdentity(u, author user) user {
	fillStringIfEmpty(&u.Name, author.Name)
	fillStringIfEmpty(&u.DisplayName, author.DisplayName)
	fillStringIfEmpty(&u.Username, author.Username)

	return u
}

func fillStringIfEmpty(dst *string, src string) {
	if strings.TrimSpace(*dst) != "" || strings.TrimSpace(src) == "" {
		return
	}

	*dst = src
}

func fillURLIfEmpty(dst *string, src string) {
	if pmpurl.URLPtr(*dst) != nil {
		return
	}
	if pmpurl.URLPtr(src) == nil {
		return
	}

	*dst = src
}

func urlString(u *url.URL) string {
	if u == nil {
		return ""
	}

	return u.String()
}

func firstURL(urls ...string) *url.URL {
	for _, raw := range urls {
		if u := pmpurl.URLPtr(raw); u != nil {
			return u
		}
	}

	return nil
}

func ratingKey(accountID, postID, date string) string {
	accountID = sanitizeKeyPart(accountID)
	postID = sanitizeKeyPart(postID)
	if accountID == "" {
		accountID = "unknown"
	}
	if postID == "" {
		postID = "0"
	}

	key := accountID + "-" + postID
	if token := ratingKeyDateToken(date); token != "" {
		key += "-" + token
	}

	return key
}

// externalGUID returns a Plex-compatible external identifier in the
// `provider://id` form Plex documents for Guid array entries. Keeping the id to
// a single path component avoids Plex treating it as a nested provider URL.
func externalGUID(accountID, postID string) string {
	accountID = sanitizeKeyPart(accountID)
	postID = sanitizeKeyPart(postID)
	if accountID == "" {
		accountID = "unknown"
	}
	if postID == "" {
		postID = "0"
	}

	return "onlyfans://" + accountID + "-" + postID
}

func sanitizeKeyPart(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}

	return strings.Trim(b.String(), "-")
}

func stringPtr(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	return &s
}

func stripHTML(s string) string {
	s = htmlTagPattern.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)

	return strings.Join(strings.Fields(s), " ")
}

func parseDate(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			t = t.UTC()

			return &t
		}
	}

	return nil
}

func dateString(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}

	return t.Format("2006-01-02")
}

type apiResponse[T any] struct {
	StatusCode int    `json:"statusCode"`
	Message    string `json:"message"`
	Data       T      `json:"data"`
	Timestamp  string `json:"timestamp"`
}

type user struct {
	ID              json.Number  `json:"id"`
	Name            string       `json:"name"`
	Username        string       `json:"username"`
	DisplayName     string       `json:"displayName"`
	Avatar          string       `json:"avatar"`
	AvatarThumbs    avatarThumbs `json:"avatarThumbs"`
	IsVerified      bool         `json:"isVerified"`
	IsPerformer     bool         `json:"isPerformer"`
	IsRealPerformer bool         `json:"isRealPerformer"`
}

type avatarThumbs struct {
	C50  string `json:"c50"`
	C144 string `json:"c144"`
}

type post struct {
	ID       json.Number `json:"id"`
	Author   user        `json:"author"`
	PostedAt string      `json:"postedAt"`
	Text     string      `json:"text"`
	Media    []media     `json:"media"`
}

type media struct {
	ID       json.Number `json:"id"`
	Duration float64     `json:"duration"`
	Files    mediaFiles  `json:"files"`
}

type mediaFiles struct {
	Full          mediaFile `json:"full"`
	Thumb         mediaFile `json:"thumb"`
	Preview       mediaFile `json:"preview"`
	SquarePreview mediaFile `json:"squarePreview"`
}

type mediaFile struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Size   int    `json:"size"`
}

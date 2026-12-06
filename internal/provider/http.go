package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/fansforyou/porn-metadata-provider/internal/plex"
)

// maxMatchBodyBytes bounds the match request body.
const maxMatchBodyBytes = 1 << 20

// NewHTTPHandler builds an http.Handler exposing one or more Plex Media
// Provider APIs. Each Service is mounted at its BasePath (e.g. "/porndb"), so
// multiple providers can share one listener.
func NewHTTPHandler(services []*Service, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	for _, svc := range services {
		mountService(mux, svc)
	}

	// Health check (shared by all providers).
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	return requestLogging(mux, logger)
}

// mountService registers a provider's root and feature endpoints under its
// base path.
func mountService(mux *http.ServeMux, svc *Service) {
	mountRoot(mux, svc)
	mountFeatures(mux, svc)
}

// mountRoot registers the provider definition endpoint.
func mountRoot(mux *http.ServeMux, svc *Service) {
	handle := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, svc.Provider())
	}

	base := svc.BasePath()
	if base == "" {
		mux.HandleFunc("GET /{$}", handle)

		return
	}

	mux.HandleFunc("GET "+base, handle)
	mux.HandleFunc("GET "+base+"/{$}", handle)
}

// mountFeatures registers the Plex feature endpoints under the provider's base
// path.
func mountFeatures(mux *http.ServeMux, svc *Service) {
	metadataPath := svc.FeaturePath(MetadataFeaturePath)

	mux.HandleFunc("POST "+svc.FeaturePath(MatchFeaturePath), svc.handleMatch)
	mux.HandleFunc("GET "+metadataPath+"/{ratingKey}", svc.handleMetadata)
	mux.HandleFunc("GET "+metadataPath+"/{ratingKey}/images", svc.handleImages)
	mux.HandleFunc("GET "+metadataPath+"/{ratingKey}/children", svc.handleChildren)
	mux.HandleFunc("GET "+metadataPath+"/{ratingKey}/grandchildren", svc.handleChildren)
	mux.HandleFunc("GET "+svc.FeaturePath(CollectionsKeyPrefix)+"/{guid}/children", svc.handleCollectionChildren)
}

func (s *Service) handleCollectionChildren(w http.ResponseWriter, r *http.Request) {
	paging := requestPaging(r, s.pageSizeOrDefault())
	writeJSON(w, http.StatusOK, map[string]plex.MediaContainer{"MediaContainer": s.CollectionChildren(r.Context(), r.PathValue("guid"), paging)})
}

func (s *Service) handleMatch(w http.ResponseWriter, r *http.Request) {
	var req plex.MatchRequest

	r.Body = http.MaxBytesReader(w, r.Body, maxMatchBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})

			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})

		return
	}

	container, err := s.Match(r.Context(), req, requestPaging(r, s.pageSizeOrDefault()))
	if err != nil {
		s.logger.Error("plex match failed",
			"title", req.Title,
			"year", req.Year,
			"manual", req.Manual,
			"err", shortError(err),
		)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "match failed"})

		return
	}

	writeJSON(w, http.StatusOK, map[string]plex.MediaContainer{"MediaContainer": container})
}

func (s *Service) handleMetadata(w http.ResponseWriter, r *http.Request) {
	container, found, err := s.Metadata(r.Context(), r.PathValue("ratingKey"))
	s.writeContainer(w, container, found, err)
}

func (s *Service) handleImages(w http.ResponseWriter, r *http.Request) {
	container, found, err := s.Images(r.Context(), r.PathValue("ratingKey"))
	s.writeContainer(w, container, found, err)
}

func (s *Service) handleChildren(w http.ResponseWriter, r *http.Request) {
	paging := requestPaging(r, s.pageSizeOrDefault())
	writeJSON(w, http.StatusOK, map[string]plex.MediaContainer{"MediaContainer": s.container(nil, 0, paging)})
}

// writeContainer writes a lookup response, mapping errors to 500 and
// not-found to 404.
func (s *Service) writeContainer(w http.ResponseWriter, container plex.MediaContainer, found bool, err error) {
	switch {
	case err != nil:
		s.logger.Error("provider lookup failed", "err", shortError(err))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lookup failed"})
	case !found:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	default:
		writeJSON(w, http.StatusOK, map[string]plex.MediaContainer{"MediaContainer": container})
	}
}

func (s *Service) pageSizeOrDefault() int {
	if s.pageSize > 0 {
		return s.pageSize
	}

	return DefaultPageSize
}

// requestPaging reads X-Plex-Container-Start / X-Plex-Container-Size from
// headers or query params.
func requestPaging(r *http.Request, defaultSize int) plex.Paging {
	start := headerOrQuery(r, "X-Plex-Container-Start")
	size := headerOrQuery(r, "X-Plex-Container-Size")

	return ParsePaging(start, size, defaultSize)
}

func headerOrQuery(r *http.Request, name string) string {
	// Header.Get is case-insensitive; query parameters are matched as given
	// and then by their lowercase form.
	if v := r.Header.Get(name); v != "" {
		return v
	}
	if v := r.URL.Query().Get(name); v != "" {
		return v
	}
	if v := r.URL.Query().Get(strings.ToLower(name)); v != "" {
		return v
	}

	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	buf, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal error"}` + "\n"))

		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(buf, '\n'))
}

// shortError bounds upstream error strings, which can embed large response bodies.
func shortError(err error) string {
	const maxLen = 4 << 10
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) <= maxLen {
		return s
	}

	return strings.ToValidUTF8(s[:maxLen], "") + "... (truncated)"
}

// statusRecorder captures the response status for request logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}

	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func requestLogging(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logIncomingRequest(logger, r)

		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		logCompletedRequest(logger, r, rec.status)
	})
}

// logIncomingRequest logs the request line, headers and (for match requests)
// its body, all at debug level. Per-request logging stays at debug so routine
// metadata polling does not flood the logs.
func logIncomingRequest(logger *slog.Logger, r *http.Request) {
	if logger == nil || !logger.Enabled(r.Context(), slog.LevelDebug) {
		return
	}
	logger.Debug("incoming request", "method", r.Method, "uri", redactedRequestURI(r))
	logger.Debug("incoming request headers",
		"content_type", r.Header.Get("Content-Type"),
		"user_agent", r.Header.Get("User-Agent"),
		"plex_language", r.Header.Get("X-Plex-Language"),
		"plex_country", r.Header.Get("X-Plex-Country"),
		"container_start", r.Header.Get("X-Plex-Container-Start"),
		"container_size", r.Header.Get("X-Plex-Container-Size"),
	)
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, MatchFeaturePath) {
		logRequestBody(logger, r)
	}
}

// logCompletedRequest logs the response status at a level matching its class.
func logCompletedRequest(logger *slog.Logger, r *http.Request, status int) {
	if logger == nil {
		return
	}
	if status == 0 {
		status = http.StatusOK
	}
	// Note: not-found responses are intentionally debug-level. Plex reports
	// "no matches" to the user, so a warning here is just noise.
	switch {
	case status >= http.StatusInternalServerError:
		logger.Error("request failed", "method", r.Method, "uri", redactedRequestURI(r), "status", status)
	default:
		logger.Debug("request completed", "method", r.Method, "uri", redactedRequestURI(r), "status", status)
	}
}

// sensitiveQueryParams are query parameters whose values must not be logged.
var sensitiveQueryParams = map[string]struct{}{
	"x-plex-token": {},
	"token":        {},
	"api_key":      {},
	"apikey":       {},
}

// redactedRequestURI returns the request URI with known-sensitive query
// parameters masked. Parameter names are matched case-insensitively.
func redactedRequestURI(r *http.Request) string {
	u := *r.URL
	q := u.Query()
	redacted := false
	for key := range q {
		if _, ok := sensitiveQueryParams[strings.ToLower(key)]; !ok {
			continue
		}
		q.Set(key, "REDACTED")
		redacted = true
	}
	if !redacted {
		return r.URL.RequestURI()
	}
	u.RawQuery = q.Encode()

	return u.RequestURI()
}

// logRequestBody logs a request body for debugging without consuming it.
func logRequestBody(logger *slog.Logger, r *http.Request) {
	if r.Body == nil {
		return
	}

	const maxLogged = 64 << 10
	orig := r.Body
	body, err := io.ReadAll(io.LimitReader(orig, maxLogged+1))
	// Restore everything read plus whatever remains, even on a read error, so
	// the handler never decodes a truncated body. Closing the replay reader
	// closes the original body.
	r.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(body), orig), Closer: orig}
	if err != nil {
		logger.Debug("failed to read request body", "err", err)

		return
	}

	truncated := len(body) > maxLogged
	if truncated {
		body = body[:maxLogged]
	}
	logger.Debug("plex match request body", "body", string(body), "truncated", truncated)
}

// replayBody replays buffered request bytes and then delegates to the original
// body for both remaining reads and Close.
type replayBody struct {
	io.Reader
	io.Closer
}

// Command server runs the Plex-compatible PornDB scene metadata provider.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/subosito/gotenv"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
)

func main() {
	level := new(slog.LevelVar)
	level.Set(slog.LevelInfo)

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	loadDotenv(logger)

	if envBool("FANSFORYOU_DEBUG") {
		level.Set(slog.LevelDebug)
		logger.Info("debug logging enabled")
	}

	// The PornDB API configuration.
	baseURL := envOr("PORNDB_BASE_URL", "https://api.theporndb.net")
	token := os.Getenv("PORNDB_API_TOKEN")

	// Server configuration. Provider identifiers and titles come from the
	// sources, not the environment.
	port := envOr("PORT", "3000")

	if token == "" {
		logger.Warn("no PornDB API token configured (set PORNDB_API_TOKEN); requests to The PornDB will be unauthenticated")
	}

	source, err := porndb.NewPornDBSource(baseURL, token, logger)
	if err != nil {
		logger.Error("failed to construct PornDB client", "err", err)
		os.Exit(1)
	}

	// Declare the providers to serve. Each source supplies its own Plex
	// identifier and title, and is mounted at /<source name>; add more sources
	// here to expose more providers on the same listener. Wrapping a source in
	// a Chain lets additional backends back the same provider (first match
	// wins, not-found falls through).
	sources := []provider.SceneSource{
		provider.Chain{source},
	}
	services := make([]*provider.Service, 0, len(sources))
	for _, src := range sources {
		services = append(services, provider.NewService(src, provider.WithLogger(logger)))
	}

	handler := provider.NewHTTPHandler(services, logger)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       15 * time.Second,
		// A match may search and then retry without a year, each with a 30s
		// upstream timeout, so leave room for both before writing the body.
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logProviderEndpoints(services, port, logger)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	// Graceful shutdown.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		logger.Error("server error", "err", err)
		os.Exit(1)
	case <-stop:
		logger.Info("shutting down")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Warn("graceful shutdown failed", "err", err)
	}
}

// logProviderEndpoints logs where each provider and its match endpoint are
// served.
func logProviderEndpoints(services []*provider.Service, port string, logger *slog.Logger) {
	logger.Info("Plex metadata providers listening", "addr", "0.0.0.0:"+port)
	for _, svc := range services {
		logger.Info("provider",
			"title", svc.Title(),
			"identifier", svc.Identifier(),
			"base_path", svc.BasePath(),
		)
		logger.Info("match endpoint", "endpoint", "http://0.0.0.0:"+port+svc.FeaturePath(provider.MatchFeaturePath))
	}
}

// loadDotenv loads configuration from .env in the working directory. Existing
// environment variables take precedence, and a missing file is not an error,
// so the server also runs with environment variables supplied externally.
func loadDotenv(logger *slog.Logger) {
	err := gotenv.Load(".env")
	switch {
	case err == nil:
		logger.Info("loaded configuration from .env")
	case errors.Is(err, os.ErrNotExist):
		logger.Info("no .env file found; using process environment")
	default:
		// gotenv includes the offending source line in parse errors, which may
		// contain a secret; log only that loading failed.
		logger.Warn("failed to load .env; using process environment")
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return def
}

// envBool reports whether an environment variable is set to a truthy value.
func envBool(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))

	return v == "1" || v == "true" || v == "yes" || v == "on"
}

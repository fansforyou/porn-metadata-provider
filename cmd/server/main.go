// Command server runs the Plex-compatible PornDB scene metadata provider.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/subosito/gotenv"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/pmvhaven"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
)

const httpTimeout = 30 * time.Second

func main() {
	level := new(slog.LevelVar)
	level.Set(slog.LevelInfo)

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	loadDotenv(logger)

	cfg, err := env.ParseAsWithOptions[Config](env.Options{
		FuncMap: map[reflect.Type]env.ParserFunc{
			reflect.TypeOf(false): parseBool,
		},
	})
	if err != nil {
		logger.Error("failed to parse environment", "err", err)
		os.Exit(1)
	}

	if cfg.Debug {
		level.Set(slog.LevelDebug)
		logger.Info("debug logging enabled")
	}

	porndbProvider, closePerformerCache, err := pornDBProviderService(cfg, logger, http.DefaultClient)
	if err != nil {
		logger.Error("failed to construct PornDB provider", "err", err)
		os.Exit(1)
	}
	defer closePerformerCache()

	pmvhavenProvider, err := pmvhavenProviderService(cfg, logger, http.DefaultClient)
	if err != nil {
		logger.Error("failed to construct PMVHaven provider", "err", err)
		os.Exit(1)
	}

	services := []*provider.Service{porndbProvider, pmvhavenProvider}

	handler := provider.NewHTTPHandler(services, logger)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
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
		logProviderEndpoints(services, cfg.Port, logger)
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

// Config holds process configuration read from environment variables.
type Config struct {
	Debug          bool   `env:"FANSFORYOU_DEBUG" envDefault:"false"`
	DevMode        bool   `env:"FANSFORYOU_DEV_MODE" envDefault:"false"`
	Port           string `env:"PORT" envDefault:"3000"`
	PornDBBaseURL  string `env:"PORNDB_BASE_URL" envDefault:"https://api.theporndb.net"`
	PornDBAPIToken string `env:"PORNDB_API_TOKEN"`

	PMVHavenBaseURL string `env:"PMVHAVEN_BASE_URL" envDefault:"https://pmvhaven.com"`
}

func parseBool(v string) (any, error) {
	switch v {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return nil, fmt.Errorf("invalid boolean %q", v)
	}
}

// pornDBProviderService constructs a PornDB provider service. The returned
// closer releases the in-memory performer lookup cache and must be called on
// shutdown.
func pornDBProviderService(cfg Config, logger *slog.Logger, httpClient *http.Client) (*provider.Service, func(), error) {
	// The PornDB API configuration.
	baseURL := cfg.PornDBBaseURL
	token := cfg.PornDBAPIToken

	if token == "" {
		logger.Warn("no PornDB API token configured (set PORNDB_API_TOKEN); requests to The PornDB will be unauthenticated")
	}

	oapiClient, err := porndb.BuildOAPIClient(httpClient, httpTimeout, baseURL, token)
	if err != nil {
		logger.Error("failed to construct PornDB OpenAPI client", "err", err)
		os.Exit(1)
	}

	performerLookup := porndb.NewOpenAPIPerformerLookup(oapiClient, logger)
	// In-memory caching of PornDB performer lookups (Ristretto, 15m TTL).
	cachingPerformerLookup, err := porndb.NewCachingPerformerLookup(performerLookup)
	if err != nil {
		return nil, noopClose, fmt.Errorf("failed to construct performer lookup cache: %w", err)
	}
	performerResolver := porndb.NewPornDBPerformerResolver(logger, cachingPerformerLookup)
	pornDBSource := porndb.NewSource(logger, oapiClient, performerResolver)
	porndbProvider, err := provider.NewService("porndb", "The FansForYou PornDB Provider", pornDBSource, provider.WithLogger(logger), provider.WithDevMode(cfg.DevMode))
	if err != nil {
		cachingPerformerLookup.Close()

		return nil, noopClose, fmt.Errorf("failed to construct PornDB provider service: %w", err)
	}

	return porndbProvider, cachingPerformerLookup.Close, nil
}

func pmvhavenProviderService(cfg Config, logger *slog.Logger, httpClient *http.Client) (*provider.Service, error) {
	source, err := pmvhaven.NewSource(logger, cfg.PMVHavenBaseURL, httpClient, httpTimeout)
	if err != nil {
		return nil, fmt.Errorf("failed to construct PMVHaven source: %w", err)
	}

	p, err := provider.NewService("pmvhaven", "The FansForYou PMVHaven Provider", source, provider.WithLogger(logger), provider.WithDevMode(cfg.DevMode))
	if err != nil {
		return nil, fmt.Errorf("failed to construct PMVHaven provider service: %w", err)
	}

	return p, nil
}

// noopClose is a no-op closer.
func noopClose() {}

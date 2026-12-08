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
	"slices"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/dgraph-io/ristretto/v2"
	"github.com/subosito/gotenv"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/onlyfans"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/parsedscene"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/pmvhaven"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/router"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"

	oapicache "github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi/cache"
	oapiristretto "github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi/cache/ristretto"
)

const httpTimeout = 30 * time.Second

const (
	providerOnlyFans = "onlyfans"
	providerPMVHaven = "pmvhaven"
	providerPornDB   = "porndb"

	routeOnlyFans = providerOnlyFans
	routePMVHaven = providerPMVHaven
	routePornDB   = providerPornDB
)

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

	performerCache, err := oapiristretto.BuildPerformerCache()
	if err != nil {
		logger.Error("failed to construct performer cache", "err", err)
		os.Exit(1)
	}
	defer performerCache.Close()

	services, err := buildServices(cfg, logger, http.DefaultClient, performerCache)
	if err != nil {
		logger.Error("failed to construct providers", "err", err)
		os.Exit(1)
	}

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

// buildOnlyFans builds the source and service for OnlyFans. The bool is false if this provider is not enabled.
func buildOnlyFans(cfg Config, logger *slog.Logger, httpClient *http.Client, performerResolver porndb.PerformerResolver) (*onlyfans.Source, *provider.Service, bool, error) {
	if !cfg.providerEnabled(providerOnlyFans) {
		return nil, nil, false, nil
	}

	onlyfansSource, err := newOnlyFansSource(cfg, logger, httpClient, performerResolver)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to construct OnlyFans source: %w", err)
	}

	onlyfansProvider, err := newProviderService(providerOnlyFans, "The FansForYou OnlyFans Provider", onlyfansSource, cfg, logger)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to construct OnlyFans provider service: %w", err)
	}

	return onlyfansSource, onlyfansProvider, true, nil
}

// buildPMVHaven builds the source and service for PMV Haven. The bool is false if this provider is not enabled.
func buildPMVHaven(cfg Config, logger *slog.Logger, httpClient *http.Client, performerResolver porndb.PerformerResolver) (*pmvhaven.Source, *provider.Service, bool, error) {
	if !cfg.providerEnabled(providerPMVHaven) {
		return nil, nil, false, nil
	}

	pmvhavenSource, err := newPMVHavenSource(cfg, logger, httpClient, performerResolver)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to construct PMVHaven source: %w", err)
	}

	pmvhavenProvider, err := newProviderService(providerPMVHaven, "The FansForYou PMVHaven Provider", pmvhavenSource, cfg, logger)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to construct PMVHaven provider service: %w", err)
	}

	return pmvhavenSource, pmvhavenProvider, true, nil
}

// buildPornDB builds a PornDB source and service. The bool is false if this provider is not enabled.
func buildPornDB(cfg Config, logger *slog.Logger, oapiClient porndb.Client, performerResolver porndb.PerformerResolver, sceneCache *ristretto.Cache[string, scene.Scene]) (provider.SceneSource, provider.MatchClassifier, *provider.Service, bool, error) {
	if !cfg.providerEnabled(providerPornDB) {
		return nil, nil, nil, false, nil
	}

	pornDBSource := porndb.NewSource(logger, oapiClient, performerResolver)

	// Fall through to a synthesized scene parsed from the raw search when
	// PornDB itself has no match. The scene cache is size-bounded + TTL'd
	// and injected (see buildServices).
	parsedSceneSource := parsedscene.NewParsedSceneSource(logger, performerResolver, sceneCache)

	var sceneSource provider.SceneSource = pornDBSource
	if cfg.PornDBFilenameMatchingEnabled {
		sceneSource = provider.NewFallthroughSceneSource(pornDBSource, parsedSceneSource)
	}

	porndbProvider, err := newProviderService(providerPornDB, "The FansForYou PornDB Provider", sceneSource, cfg, logger, provider.WithCollections(true))
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("failed to construct PornDB provider service: %w", err)
	}

	return sceneSource, pornDBSource, porndbProvider, true, nil
}

func buildServices(cfg Config, logger *slog.Logger, httpClient *http.Client, performerLookupCache *ristretto.Cache[string, oapicache.CachedPerformer]) ([]*provider.Service, error) { // The PornDB API configuration.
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
	cachingPerformerLookup := porndb.NewCachingPerformerLookup(performerLookup, performerLookupCache)

	performerResolver := porndb.NewPornDBPerformerResolver(logger, cachingPerformerLookup)

	var routes []router.Route
	var services []*provider.Service

	pmvHavenSource, pmvHavenProvider, pmvHavenEnabled, err := buildPMVHaven(cfg, logger, httpClient, performerResolver)
	if err != nil {
		return nil, fmt.Errorf("failed to build PMV Haven source and provider: %w", err)
	} else if pmvHavenEnabled {
		routes = append(routes, router.NewRoute(routePMVHaven, pmvHavenSource, pmvHavenSource))
		services = append(services, pmvHavenProvider)
	} else {
		logger.Info("PMV Haven is not enabled as a provider")
	}

	onlyFansSource, onlyFansService, onlyFansEnabled, err := buildOnlyFans(cfg, logger, httpClient, performerResolver)
	if err != nil {
		return nil, fmt.Errorf("failed to build OnlyFans source and service: %w", err)
	} else if onlyFansEnabled {
		routes = append(routes, router.NewRoute(routeOnlyFans, onlyFansSource, onlyFansSource))
		services = append(services, onlyFansService)
	} else {
		logger.Info("OnlyFans is not enabled as a provider")
	}

	routes, services, err = appendPornDB(cfg, logger, oapiClient, performerResolver, routes, services)
	if err != nil {
		return nil, err
	}

	combinedProvider, err := buildCombinedProvider(routes, cfg, logger)
	if err != nil {
		return nil, err
	}

	services = append(services, combinedProvider)

	return services, nil
}

func appendPornDB(cfg Config, logger *slog.Logger, oapiClient porndb.Client, performerResolver porndb.PerformerResolver, routes []router.Route, services []*provider.Service) ([]router.Route, []*provider.Service, error) {
	sceneCache, err := buildSceneCache()
	if err != nil {
		return nil, nil, err
	}
	// sceneCache is owned for the provider's lifetime; it is not closed here.

	pornDBSource, pornDBMatchClassifier, pornDBService, pornDBEnabled, err := buildPornDB(cfg, logger, oapiClient, performerResolver, sceneCache)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to construct PornDB source and service: %w", err)
	} else if pornDBEnabled {
		routes = append(routes, router.NewRoute(routePornDB, pornDBSource, pornDBMatchClassifier))
		services = append(services, pornDBService)
	} else {
		logger.Info("PornDB is not enabled as a provider")
	}

	return routes, services, nil
}

func buildSceneCache() (*ristretto.Cache[string, scene.Scene], error) {
	cache, err := parsedscene.BuildSceneCache()
	if err != nil {
		return nil, fmt.Errorf("failed to construct parsed-scene cache: %w", err)
	}

	return cache, nil
}

// buildCombinedProvider builds the combined router provider that exposes one
// Plex-facing provider routing each file to exactly one source.
func buildCombinedProvider(routes []router.Route, cfg Config, logger *slog.Logger) (*provider.Service, error) {
	if len(routes) == 0 {
		return nil, errors.New("all providers disabled; please enable at least one provider")
	}

	// Combined provider: keep individual providers mounted, but expose one
	// Plex-facing provider that routes each file to exactly one source.
	routerSource, err := router.NewSource(logger,
		routes...,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to construct combined source: %w", err)
	}

	combinedProvider, err := newProviderService("all", "The FansForYou Combined Provider", routerSource, cfg, logger, provider.WithCollections(true))
	if err != nil {
		return nil, fmt.Errorf("failed to construct combined provider service: %w", err)
	}

	return combinedProvider, nil
}

// newProviderService builds one Plex-facing provider from a scene source.
func newProviderService(slug, title string, source provider.SceneSource, cfg Config, logger *slog.Logger, opts ...provider.Option) (*provider.Service, error) {
	base := []provider.Option{provider.WithLogger(logger), provider.WithDevMode(cfg.DevMode)}

	return provider.NewService(slug, title, source, append(base, opts...)...)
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
	Debug     bool     `env:"FANSFORYOU_DEBUG" envDefault:"false"`
	DevMode   bool     `env:"FANSFORYOU_DEV_MODE" envDefault:"false"`
	Port      string   `env:"PORT" envDefault:"3000"`
	Providers []string `env:"FANSFORYOU_PROVIDERS"`

	PornDBBaseURL                 string `env:"PORNDB_BASE_URL" envDefault:"https://api.theporndb.net"`
	PornDBAPIToken                string `env:"PORNDB_API_TOKEN"`
	PornDBFilenameMatchingEnabled bool   `env:"PORNDB_FILE_MATCHING_ENABLED"`

	PMVHavenBaseURL string `env:"PMVHAVEN_BASE_URL" envDefault:"https://pmvhaven.com"`

	OnlyFansBaseURL string `env:"ONLYFANS_BASE_URL" envDefault:"https://v1.onlyfansapi.io"`
	OnlyFansAPIKey  string `env:"ONLYFANS_API_KEY"`
	OnlyFansAcctID  string `env:"ONLYFANS_ACCOUNT_ID"`
}

// providerEnabled indicates whether or not the given provider is configured to be enabled.
func (c Config) providerEnabled(provider string) bool {
	if len(c.Providers) == 0 {
		return true
	}

	return slices.Contains(c.Providers, provider)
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

func newPMVHavenSource(cfg Config, logger *slog.Logger, httpClient *http.Client, performerResolver porndb.PerformerResolver) (*pmvhaven.Source, error) {
	source, err := pmvhaven.NewSource(logger, cfg.PMVHavenBaseURL, httpClient, httpTimeout, performerResolver)
	if err != nil {
		return nil, fmt.Errorf("failed to construct PMVHaven source: %w", err)
	}

	return source, nil
}

func newOnlyFansSource(cfg Config, logger *slog.Logger, httpClient *http.Client, performerResolver porndb.PerformerResolver) (*onlyfans.Source, error) {
	source, err := onlyfans.NewSource(logger, cfg.OnlyFansBaseURL, cfg.OnlyFansAPIKey, cfg.OnlyFansAcctID, httpClient, httpTimeout, performerResolver)
	if err != nil {
		return nil, fmt.Errorf("failed to construct OnlyFans source: %w", err)
	}
	if cfg.OnlyFansAPIKey == "" {
		logger.Warn("no OnlyFans API key configured (set ONLYFANS_API_KEY); OnlyFans API requests will fail")
	}

	return source, nil
}

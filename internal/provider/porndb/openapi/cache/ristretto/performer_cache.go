package ristretto

import (
	"github.com/dgraph-io/ristretto/v2"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi/cache"
)

// Reasonable Ristretto defaults for an in-memory performer cache.
const (
	// defaultPerformerCacheNumCounters ~10x MaxCost, per Ristretto guidance.
	defaultPerformerCacheNumCounters = 100_000
	// defaultPerformerCacheMaxCost caps cached performers (cost 1 each).
	defaultPerformerCacheMaxCost = 10_000
	// defaultPerformerCacheBufferItems is Ristretto's recommended Get buffer.
	defaultPerformerCacheBufferItems = 64
)

// BuildPerformerCache builds a performer cache.
func BuildPerformerCache() (*ristretto.Cache[string, cache.CachedPerformer], error) {
	cache, err := ristretto.NewCache[string, cache.CachedPerformer](&ristretto.Config[string, cache.CachedPerformer]{
		NumCounters: defaultPerformerCacheNumCounters,
		MaxCost:     defaultPerformerCacheMaxCost,
		BufferItems: defaultPerformerCacheBufferItems,
	})
	if err != nil {
		return nil, err
	}

	return cache, nil
}

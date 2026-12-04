package porndb

import (
	"context"
	"strings"
	"time"

	"github.com/dgraph-io/ristretto/v2"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

// DefaultPerformerCacheTTL is how long a performer lookup (hit or miss) is
// cached before re-querying PornDB.
const DefaultPerformerCacheTTL = 15 * time.Minute

// Reasonable Ristretto defaults for an in-memory performer cache.
const (
	// defaultPerformerCacheNumCounters ~10x MaxCost, per Ristretto guidance.
	defaultPerformerCacheNumCounters = 100_000
	// defaultPerformerCacheMaxCost caps cached performers (cost 1 each).
	defaultPerformerCacheMaxCost = 10_000
	// defaultPerformerCacheBufferItems is Ristretto's recommended Get buffer.
	defaultPerformerCacheBufferItems = 64
	// performerCacheCost is the cache cost of one performer.
	performerCacheCost = 1
)

// CachingPerformerLookup is a PerformerLookup that memoizes results in memory
// with Ristretto. Successful lookups and not-found results are cached for TTL;
// errors are never cached. Safe for concurrent use. Wrap another
// PerformerLookup (e.g. NewOpenAPIPerformerLookup).
type CachingPerformerLookup struct {
	inner PerformerLookup
	cache *ristretto.Cache[string, cachedPerformer]
	ttl   time.Duration
}

// cachedPerformer is the cached outcome of a PerformerLookup.
type cachedPerformer struct {
	performer openapi.PerformerResource
	found     bool
}

// CachingPerformerLookupOption configures a CachingPerformerLookup.
type CachingPerformerLookupOption func(*cachingPerformerLookupConfig)

// cachingPerformerLookupConfig holds mutable construction settings.
type cachingPerformerLookupConfig struct {
	ttl         time.Duration
	numCounters int64
	maxCost     int64
	bufferItems int64
}

// WithPerformerCacheTTL sets how long results are cached. A non-positive TTL
// disables expiry (entries last until evicted or Clear).
func WithPerformerCacheTTL(ttl time.Duration) CachingPerformerLookupOption {
	return func(c *cachingPerformerLookupConfig) { c.ttl = ttl }
}

// WithPerformerCacheCapacity sets Ristretto NumCounters/MaxCost. Non-positive
// values keep defaults.
func WithPerformerCacheCapacity(numCounters, maxCost int64) CachingPerformerLookupOption {
	return func(c *cachingPerformerLookupConfig) {
		if numCounters > 0 {
			c.numCounters = numCounters
		}
		if maxCost > 0 {
			c.maxCost = maxCost
		}
	}
}

// NewCachingPerformerLookup builds a CachingPerformerLookup around inner.
func NewCachingPerformerLookup(inner PerformerLookup, opts ...CachingPerformerLookupOption) (*CachingPerformerLookup, error) {
	cfg := cachingPerformerLookupConfig{
		ttl:         DefaultPerformerCacheTTL,
		numCounters: defaultPerformerCacheNumCounters,
		maxCost:     defaultPerformerCacheMaxCost,
		bufferItems: defaultPerformerCacheBufferItems,
	}
	for _, o := range opts {
		o(&cfg)
	}

	cache, err := ristretto.NewCache[string, cachedPerformer](&ristretto.Config[string, cachedPerformer]{
		NumCounters: cfg.numCounters,
		MaxCost:     cfg.maxCost,
		BufferItems: cfg.bufferItems,
	})
	if err != nil {
		return nil, err
	}

	return &CachingPerformerLookup{inner: inner, cache: cache, ttl: cfg.ttl}, nil
}

// GetPerformer implements PerformerLookup, serving cached results when fresh.
func (c *CachingPerformerLookup) GetPerformer(ctx context.Context, identifier string) (openapi.PerformerResource, bool, error) {
	key := strings.TrimSpace(identifier)

	if hit, ok := c.cache.Get(key); ok {
		return hit.performer, hit.found, nil
	}

	performer, found, err := c.inner.GetPerformer(ctx, key)
	if err != nil {
		// Don't cache transient failures; retry next time.
		return performer, found, err
	}

	entry := cachedPerformer{performer: performer, found: found}
	if c.ttl > 0 {
		c.cache.SetWithTTL(key, entry, performerCacheCost, c.ttl)
	} else {
		c.cache.Set(key, entry, performerCacheCost)
	}
	// Ristretto applies sets asynchronously; make the entry visible.
	c.cache.Wait()

	return performer, found, nil
}

// Clear empties the cache.
func (c *CachingPerformerLookup) Clear() { c.cache.Clear() }

// Close releases cache resources. The cache must not be used afterward.
func (c *CachingPerformerLookup) Close() { c.cache.Close() }

// TTL returns the configured cache TTL.
func (c *CachingPerformerLookup) TTL() time.Duration { return c.ttl }

package porndb

import (
	"context"
	"strings"
	"time"

	"github.com/dgraph-io/ristretto/v2"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"

	oapicache "github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi/cache"
)

// DefaultPerformerCacheTTL is how long a performer lookup (hit or miss) is
// cached before re-querying PornDB.
const DefaultPerformerCacheTTL = 15 * time.Minute

const performerCacheCost = 1

// CachingPerformerLookup is a PerformerLookup that memoizes results in memory
// with Ristretto. Successful lookups and not-found results are cached for TTL;
// errors are never cached. Safe for concurrent use. Wrap another
// PerformerLookup (e.g. NewOpenAPIPerformerLookup).
type CachingPerformerLookup struct {
	inner PerformerLookup
	cache *ristretto.Cache[string, oapicache.CachedPerformer]
	ttl   time.Duration
}

// CachingPerformerLookupOption configures a CachingPerformerLookup.
type CachingPerformerLookupOption func(*cachingPerformerLookupConfig)

// cachingPerformerLookupConfig holds mutable construction settings.
type cachingPerformerLookupConfig struct {
	ttl time.Duration
}

// WithPerformerCacheTTL allows the construction of a caching lookup with an override
// of the default TTL.
func WithPerformerCacheTTL(ttl time.Duration) CachingPerformerLookupOption {
	return func(c *cachingPerformerLookupConfig) {
		c.ttl = ttl
	}
}

// NewCachingPerformerLookup builds a CachingPerformerLookup around inner.
func NewCachingPerformerLookup(inner PerformerLookup, cache *ristretto.Cache[string, oapicache.CachedPerformer], opts ...CachingPerformerLookupOption) *CachingPerformerLookup {
	cfg := cachingPerformerLookupConfig{
		ttl: DefaultPerformerCacheTTL,
	}
	for _, o := range opts {
		o(&cfg)
	}

	return &CachingPerformerLookup{inner: inner, cache: cache, ttl: cfg.ttl}
}

// GetPerformer implements PerformerLookup, serving cached results when fresh.
func (c *CachingPerformerLookup) GetPerformer(ctx context.Context, identifier string) (openapi.PerformerResource, bool, error) {
	key := strings.TrimSpace(identifier)

	if hit, ok := c.cache.Get(key); ok {
		performer, found := hit.Performer()

		return performer, found, nil
	}

	performer, found, err := c.inner.GetPerformer(ctx, key)
	if err != nil {
		// Don't cache transient failures; retry next time.
		return performer, found, err
	}

	var entry oapicache.CachedPerformer
	if found {
		entry = oapicache.NewCachedPerformer(performer)
	} else {
		entry = oapicache.CachedPerformerMiss()
	}

	if c.ttl > 0 {
		c.cache.SetWithTTL(key, entry, performerCacheCost, c.ttl)
	} else {
		c.cache.Set(key, entry, performerCacheCost)
	}
	// Ristretto applies sets asynchronously; make the entry visible.
	c.cache.Wait()

	return performer, found, nil
}

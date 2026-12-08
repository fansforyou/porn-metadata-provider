package porndb

import (
	"context"
	"errors"
	"sync"
	"time"

	backoff "github.com/cenkalti/backoff/v4"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

// Client is the subset of the generated PornDB OpenAPI client used by this
// project. Both *openapi.Client and *RateLimitingClient implement it.
type Client interface {
	// SearchScenes searches scenes.
	SearchScenes(ctx context.Context, params openapi.SearchScenesParams) (*openapi.SearchScenesOK, error)
	// GetScene fetches one scene by identifier.
	GetScene(ctx context.Context, params openapi.GetSceneParams) (openapi.GetSceneRes, error)
	// GetPerformer fetches one performer by identifier.
	GetPerformer(ctx context.Context, params openapi.GetPerformerParams) (openapi.GetPerformerRes, error)
	// ListPerformers lists and searches canonical performers.
	ListPerformers(ctx context.Context, params openapi.ListPerformersParams) (*openapi.ListPerformersOK, error)
}

// Compile-time checks that Client is satisfied by the generated client and the
// rate-limiting wrapper.
var (
	_ Client = (*openapi.Client)(nil)
	_ Client = (*RateLimitingClient)(nil)
)

// Rate-limit settings for The PornDB API.
const (
	// RateLimitMaxRequests is the maximum number of requests allowed per window.
	RateLimitMaxRequests = 15
	// RateLimitWindow is the sliding window over which RateLimitMaxRequests applies.
	RateLimitWindow = 10 * time.Second
)

// errRateLimitReached is returned internally to drive backoff retries until a
// request slot is available; it is never surfaced to callers.
var errRateLimitReached = errors.New("porndb: rate limit reached")

// RateLimitingClient is a Client that throttles requests to at most
// RateLimitMaxRequests per RateLimitWindow, delegating to an inner Client.
// Requests are admitted on a sliding window; callers block (with context
// cancellation) until a slot is available. Safe for concurrent use.
type RateLimitingClient struct {
	inner Client

	maxRequests int
	window      time.Duration
	now         func() time.Time

	mu     sync.Mutex
	recent []time.Time // admission times of recent requests, oldest first
}

// NewRateLimitingClient builds a RateLimitingClient around inner, allowing
// RateLimitMaxRequests per RateLimitWindow. inner must be non-nil.
func NewRateLimitingClient(inner Client) *RateLimitingClient {
	return &RateLimitingClient{
		inner:       inner,
		maxRequests: RateLimitMaxRequests,
		window:      RateLimitWindow,
		now:         time.Now,
		recent:      nil,
	}
}

// SearchScenes implements Client.
func (c *RateLimitingClient) SearchScenes(ctx context.Context, params openapi.SearchScenesParams) (*openapi.SearchScenesOK, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}

	return c.inner.SearchScenes(ctx, params)
}

// GetScene implements Client.
func (c *RateLimitingClient) GetScene(ctx context.Context, params openapi.GetSceneParams) (openapi.GetSceneRes, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}

	return c.inner.GetScene(ctx, params)
}

// GetPerformer implements Client.
func (c *RateLimitingClient) GetPerformer(ctx context.Context, params openapi.GetPerformerParams) (openapi.GetPerformerRes, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}

	return c.inner.GetPerformer(ctx, params)
}

// ListPerformers lists and searches canonical performers.
func (c *RateLimitingClient) ListPerformers(ctx context.Context, params openapi.ListPerformersParams) (*openapi.ListPerformersOK, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}

	return c.inner.ListPerformers(ctx, params)
}

// acquire blocks until a request slot is available in the sliding window,
// reserving it. It returns early with ctx.Err() if ctx is canceled.
func (c *RateLimitingClient) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	b := backoff.WithContext(&rateLimitBackOff{client: c}, ctx)

	return backoff.Retry(c.tryReserve, b)
}

// tryReserve admits one request if a slot is free in the current window,
// recording its admission time. It returns errRateLimitReached when the window
// is full.
func (c *RateLimitingClient) tryReserve() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.timeNow()
	c.pruneLocked(now)

	if len(c.recent) >= c.limit() {
		return errRateLimitReached
	}

	c.recent = append(c.recent, now)

	return nil
}

// pruneLocked drops admission times that have aged out of the window. Caller
// must hold c.mu.
func (c *RateLimitingClient) pruneLocked(now time.Time) {
	cutoff := now.Add(-c.period())
	keep := 0
	for keep < len(c.recent) && !c.recent[keep].After(cutoff) {
		keep++
	}
	c.recent = c.recent[keep:]
}

func (c *RateLimitingClient) timeNow() time.Time {
	if c.now != nil {
		return c.now()
	}

	return time.Now()
}

func (c *RateLimitingClient) limit() int {
	if c.maxRequests > 0 {
		return c.maxRequests
	}

	return RateLimitMaxRequests
}

func (c *RateLimitingClient) period() time.Duration {
	if c.window > 0 {
		return c.window
	}

	return RateLimitWindow
}

// rateLimitBackOff is a cenkalti/backoff policy that reports the time until
// the next request slot opens in the sliding window.
type rateLimitBackOff struct {
	client *RateLimitingClient
}

// Reset implements backoff.BackOff. Nothing accumulates between retries.
func (b *rateLimitBackOff) Reset() {}

// NextBackOff implements backoff.BackOff, returning the wait until the oldest
// in-window request ages out, or zero if a slot is already free.
func (b *rateLimitBackOff) NextBackOff() time.Duration {
	c := b.client

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.timeNow()
	c.pruneLocked(now)

	if len(c.recent) < c.limit() {
		return 0
	}

	wait := c.period() - now.Sub(c.recent[0])
	if wait < 0 {
		wait = 0
	}

	return wait
}

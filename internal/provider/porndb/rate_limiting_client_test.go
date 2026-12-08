package porndb

import (
	"context"
	"errors"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

// fakePornDBClient records calls and returns canned results/errors.
type fakePornDBClient struct {
	mu sync.Mutex

	searchScenesCalls   int
	getSceneCalls       int
	getPerformerCalls   int
	listPerformersCalls int

	searchScenesParams   []openapi.SearchScenesParams
	getSceneParams       []openapi.GetSceneParams
	getPerformerParams   []openapi.GetPerformerParams
	listPerformersParams []openapi.ListPerformersParams

	// admissionTimes records when each GetScene call reached the inner client.
	admissionTimes []time.Time

	searchScenesResult   *openapi.SearchScenesOK
	getSceneResult       openapi.GetSceneRes
	getPerformerResult   openapi.GetPerformerRes
	listPerformersResult *openapi.ListPerformersOK

	searchScenesErr   error
	getSceneErr       error
	getPerformerErr   error
	listPerformersErr error
}

func (f *fakePornDBClient) SearchScenes(_ context.Context, params openapi.SearchScenesParams) (*openapi.SearchScenesOK, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.searchScenesCalls++
	f.searchScenesParams = append(f.searchScenesParams, params)
	if f.searchScenesErr != nil {
		return nil, f.searchScenesErr
	}

	if f.searchScenesResult != nil {
		return f.searchScenesResult, nil
	}

	return &openapi.SearchScenesOK{}, nil
}

func (f *fakePornDBClient) GetScene(_ context.Context, params openapi.GetSceneParams) (openapi.GetSceneRes, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.getSceneCalls++
	f.getSceneParams = append(f.getSceneParams, params)
	f.admissionTimes = append(f.admissionTimes, time.Now())
	if f.getSceneErr != nil {
		return nil, f.getSceneErr
	}

	if f.getSceneResult != nil {
		return f.getSceneResult, nil
	}

	return &openapi.R404{}, nil
}

func (f *fakePornDBClient) GetPerformer(_ context.Context, params openapi.GetPerformerParams) (openapi.GetPerformerRes, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.getPerformerCalls++
	f.getPerformerParams = append(f.getPerformerParams, params)
	if f.getPerformerErr != nil {
		return nil, f.getPerformerErr
	}

	if f.getPerformerResult != nil {
		return f.getPerformerResult, nil
	}

	return &openapi.R404{}, nil
}

func (f *fakePornDBClient) ListPerformers(_ context.Context, params openapi.ListPerformersParams) (*openapi.ListPerformersOK, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.listPerformersCalls++
	f.listPerformersParams = append(f.listPerformersParams, params)
	if f.listPerformersErr != nil {
		return nil, f.listPerformersErr
	}

	if f.listPerformersResult != nil {
		return f.listPerformersResult, nil
	}

	return &openapi.ListPerformersOK{}, nil
}

func (f *fakePornDBClient) calls() (int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.searchScenesCalls, f.getSceneCalls, f.getPerformerCalls
}

func (f *fakePornDBClient) sceneAdmissionTimes() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]time.Time, len(f.admissionTimes))
	copy(out, f.admissionTimes)

	return out
}

// newTestRateLimitingClient builds a RateLimitingClient with a small window
// and low request cap for testing, around inner.
func newTestRateLimitingClient(inner Client, maxRequests int, window time.Duration) *RateLimitingClient {
	c := NewRateLimitingClient(inner)
	c.maxRequests = maxRequests
	c.window = window

	return c
}

var _ = Describe("RateLimitingClient", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = context.Background()
	})

	Describe("configuration", func() {
		It("enforces 19 requests per 10 seconds by default", func() {
			Expect(RateLimitMaxRequests).To(Equal(19))
			Expect(RateLimitWindow).To(Equal(10 * time.Second))

			c := NewRateLimitingClient(&fakePornDBClient{})
			Expect(c.maxRequests).To(Equal(19))
			Expect(c.window).To(Equal(10 * time.Second))
		})

		It("satisfies the Client interface", func() {
			var _ Client = NewRateLimitingClient(&fakePornDBClient{})
		})
	})

	Describe("BuildOAPIClient wiring", func() {
		It("returns a rate-limiting client delegating to the generated OpenAPI client", func() {
			inner, err := BuildOAPIClient(nil, time.Second, "http://example.invalid", "token")
			Expect(err).ToNot(HaveOccurred())

			rl, ok := inner.(*RateLimitingClient)
			Expect(ok).To(BeTrue(), "BuildOAPIClient should return *RateLimitingClient, got %T", inner)

			// The wrapped inner client is the generated OpenAPI implementation.
			Expect(rl.inner).To(BeAssignableToTypeOf(&openapi.Client{}))
		})
	})

	Describe("delegation", func() {
		It("delegates SearchScenes with params and returns the inner result", func() {
			want := &openapi.SearchScenesOK{}
			inner := &fakePornDBClient{searchScenesResult: want}
			c := NewRateLimitingClient(inner)

			params := openapi.SearchScenesParams{Q: openapi.NewOptString("kristen"), Page: openapi.NewOptInt(2)}
			got, err := c.SearchScenes(ctx, params)
			Expect(err).ToNot(HaveOccurred())
			Expect(got).To(BeIdenticalTo(want))

			searchCalls, _, _ := inner.calls()
			Expect(searchCalls).To(Equal(1))
			inner.mu.Lock()
			Expect(inner.searchScenesParams).To(Equal([]openapi.SearchScenesParams{params}))
			inner.mu.Unlock()
		})

		It("propagates SearchScenes errors", func() {
			boom := errors.New("boom")
			inner := &fakePornDBClient{searchScenesErr: boom}
			c := NewRateLimitingClient(inner)

			_, err := c.SearchScenes(ctx, openapi.SearchScenesParams{})
			Expect(err).To(MatchError(boom))
		})

		It("delegates GetScene with params and returns the inner result", func() {
			want := &openapi.R404{}
			inner := &fakePornDBClient{getSceneResult: want}
			c := NewRateLimitingClient(inner)

			params := openapi.GetSceneParams{Identifier: "kristen-scott"}
			got, err := c.GetScene(ctx, params)
			Expect(err).ToNot(HaveOccurred())
			Expect(got).To(BeIdenticalTo(want))

			inner.mu.Lock()
			Expect(inner.getSceneParams).To(Equal([]openapi.GetSceneParams{params}))
			inner.mu.Unlock()
		})

		It("propagates GetScene errors", func() {
			boom := errors.New("boom")
			inner := &fakePornDBClient{getSceneErr: boom}
			c := NewRateLimitingClient(inner)

			_, err := c.GetScene(ctx, openapi.GetSceneParams{Identifier: "x"})
			Expect(err).To(MatchError(boom))
		})

		It("delegates GetPerformer with params and returns the inner result", func() {
			want := &openapi.R404{}
			inner := &fakePornDBClient{getPerformerResult: want}
			c := NewRateLimitingClient(inner)

			params := openapi.GetPerformerParams{Identifier: "kristen-scott"}
			got, err := c.GetPerformer(ctx, params)
			Expect(err).ToNot(HaveOccurred())
			Expect(got).To(BeIdenticalTo(want))

			inner.mu.Lock()
			Expect(inner.getPerformerParams).To(Equal([]openapi.GetPerformerParams{params}))
			inner.mu.Unlock()
		})

		It("propagates GetPerformer errors", func() {
			boom := errors.New("boom")
			inner := &fakePornDBClient{getPerformerErr: boom}
			c := NewRateLimitingClient(inner)

			_, err := c.GetPerformer(ctx, openapi.GetPerformerParams{Identifier: "x"})
			Expect(err).To(MatchError(boom))
		})
	})

	Describe("rate limiting", func() {
		It("allows maxRequests immediately, then throttles to one window slot at a time", func() {
			window := 120 * time.Millisecond
			inner := &fakePornDBClient{}
			c := newTestRateLimitingClient(inner, 2, window)

			for i := 0; i < 4; i++ {
				_, err := c.GetScene(ctx, openapi.GetSceneParams{Identifier: "x"})
				Expect(err).ToNot(HaveOccurred())
			}

			times := inner.sceneAdmissionTimes()
			Expect(times).To(HaveLen(4))

			// First `maxRequests` are admitted immediately.
			Expect(times[1].Sub(times[0])).To(BeNumerically("<", window))
			// Later requests wait for slots to age out of the window.
			Expect(times[2].Sub(times[0])).To(BeNumerically(">=", window))
			Expect(times[3].Sub(times[1])).To(BeNumerically(">=", window))
		})

		It("shares one sliding window across all methods", func() {
			window := 120 * time.Millisecond
			inner := &fakePornDBClient{}
			c := newTestRateLimitingClient(inner, 2, window)

			_, err := c.SearchScenes(ctx, openapi.SearchScenesParams{})
			Expect(err).ToNot(HaveOccurred())
			_, err = c.GetScene(ctx, openapi.GetSceneParams{Identifier: "x"})
			Expect(err).ToNot(HaveOccurred())

			start := time.Now()
			_, err = c.GetPerformer(ctx, openapi.GetPerformerParams{Identifier: "x"})
			Expect(err).ToNot(HaveOccurred())

			// Both earlier slots are still in the window; this waits.
			Expect(time.Since(start)).To(BeNumerically(">=", window-20*time.Millisecond))
		})

		It("admits a full window worth of concurrent requests within one window and the rest afterwards", func() {
			window := 150 * time.Millisecond
			maxRequests := 4
			inner := &fakePornDBClient{}
			c := newTestRateLimitingClient(inner, maxRequests, window)

			const total = 12

			start := time.Now()

			var wg sync.WaitGroup
			for i := 0; i < total; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, _ = c.GetScene(ctx, openapi.GetSceneParams{Identifier: "x"})
				}()
			}
			wg.Wait()

			elapsed := time.Since(start)
			_, sceneCalls, _ := inner.calls()
			Expect(sceneCalls).To(Equal(total))

			// `total` requests at `maxRequests` per `window` need at least
			// total/maxRequests - 1 extra windows.
			extraWindows := time.Duration(total/maxRequests-1) * window
			Expect(elapsed).To(BeNumerically(">=", extraWindows))
		})

		It("stops waiting when the context is canceled", func() {
			inner := &fakePornDBClient{}
			c := newTestRateLimitingClient(inner, 1, time.Second)

			_, err := c.GetScene(ctx, openapi.GetSceneParams{Identifier: "x"})
			Expect(err).ToNot(HaveOccurred())

			ctxTimeout, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()

			start := time.Now()
			_, err = c.GetScene(ctxTimeout, openapi.GetSceneParams{Identifier: "x"})
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue())
			Expect(time.Since(start)).To(BeNumerically("<", time.Second))

			_, sceneCalls, _ := inner.calls()
			Expect(sceneCalls).To(Equal(1)) // second request never reached inner
		})

		It("returns immediately when the context is already canceled", func() {
			inner := &fakePornDBClient{}
			c := NewRateLimitingClient(inner)

			ctxCanceled, cancel := context.WithCancel(ctx)
			cancel()

			_, err := c.GetScene(ctxCanceled, openapi.GetSceneParams{Identifier: "x"})
			Expect(errors.Is(err, context.Canceled)).To(BeTrue())

			_, sceneCalls, _ := inner.calls()
			Expect(sceneCalls).To(Equal(0))
		})
	})
})

var _ = Describe("RateLimitingClient sliding window", func() {
	newFakeClockClient := func(maxRequests int, window time.Duration, start time.Time) (*RateLimitingClient, *time.Time) {
		now := start
		c := newTestRateLimitingClient(&fakePornDBClient{}, maxRequests, window)
		c.now = func() time.Time { return now }

		return c, &now
	}

	It("admits up to maxRequests in the window and rejects the rest", func() {
		c, _ := newFakeClockClient(19, 10*time.Second, time.Unix(1_000, 0))
		b := &rateLimitBackOff{client: c}

		for i := 0; i < 18; i++ {
			Expect(c.tryReserve()).ToNot(HaveOccurred())
		}
		// 19th request in the window is admitted.
		Expect(c.tryReserve()).ToNot(HaveOccurred())
		// 20th is rejected until a slot ages out.
		Expect(c.tryReserve()).To(MatchError(errRateLimitReached))
		Expect(b.NextBackOff()).To(Equal(10 * time.Second))
	})

	It("reports the time until the oldest request leaves the window", func() {
		c, now := newFakeClockClient(2, 10*time.Second, time.Unix(1_000, 0))
		b := &rateLimitBackOff{client: c}

		Expect(c.tryReserve()).ToNot(HaveOccurred())
		*now = now.Add(time.Second)
		Expect(c.tryReserve()).ToNot(HaveOccurred())

		Expect(c.tryReserve()).To(MatchError(errRateLimitReached))
		// Oldest request (1s ago) leaves the window in 9s.
		Expect(b.NextBackOff()).To(Equal(9 * time.Second))

		*now = now.Add(3 * time.Second)
		Expect(b.NextBackOff()).To(Equal(6 * time.Second))
	})

	It("slides: as old requests age out, slots free up one at a time", func() {
		c, now := newFakeClockClient(19, 10*time.Second, time.Unix(1_000, 0))

		for i := 0; i < 19; i++ {
			Expect(c.tryReserve()).ToNot(HaveOccurred())
		}
		Expect(c.tryReserve()).To(MatchError(errRateLimitReached))

		*now = now.Add(10 * time.Second)
		Expect(c.tryReserve()).ToNot(HaveOccurred())
	})

	It("admits requests exactly at the window boundary", func() {
		c, now := newFakeClockClient(1, 10*time.Second, time.Unix(1_000, 0))

		Expect(c.tryReserve()).ToNot(HaveOccurred())
		*now = now.Add(10*time.Second - time.Nanosecond)
		Expect(c.tryReserve()).To(MatchError(errRateLimitReached))
		*now = now.Add(time.Nanosecond)
		Expect(c.tryReserve()).ToNot(HaveOccurred())
	})

	It("returns zero backoff when a slot is free", func() {
		c, _ := newFakeClockClient(19, 10*time.Second, time.Unix(1_000, 0))
		b := &rateLimitBackOff{client: c}

		Expect(b.NextBackOff()).To(Equal(time.Duration(0)))
	})
})

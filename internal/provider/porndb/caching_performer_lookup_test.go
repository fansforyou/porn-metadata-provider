package porndb

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

// fakePerformerLookup counts calls and returns canned results.
type fakePerformerLookup struct {
	calls     atomic.Int64
	performer openapi.PerformerResource
	found     bool
	err       error
}

func (f *fakePerformerLookup) GetPerformer(_ context.Context, _ string) (openapi.PerformerResource, bool, error) {
	f.calls.Add(1)

	return f.performer, f.found, f.err
}

var _ = Describe("CachingPerformerLookup", func() {
	var ctx context.Context

	BeforeEach(func() { ctx = context.Background() })

	It("caches a successful lookup for repeated identifiers", func() {
		inner := &fakePerformerLookup{performer: openapi.PerformerResource{Name: openapi.NewOptString("Kristen Scott")}, found: true}
		c, err := NewCachingPerformerLookup(inner)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)

		perf1, ok1, err1 := c.GetPerformer(ctx, "kristen-scott")
		Expect(err1).NotTo(HaveOccurred())
		Expect(ok1).To(BeTrue())
		Expect(perf1.Name.Value).To(Equal("Kristen Scott"))

		perf2, ok2, err2 := c.GetPerformer(ctx, "kristen-scott")
		Expect(err2).NotTo(HaveOccurred())
		Expect(ok2).To(BeTrue())
		Expect(perf2.Name.Value).To(Equal("Kristen Scott"))

		Expect(inner.calls.Load()).To(Equal(int64(1)))
	})

	It("caches a not-found result", func() {
		inner := &fakePerformerLookup{found: false}
		c, err := NewCachingPerformerLookup(inner)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)

		_, ok1, err1 := c.GetPerformer(ctx, "nope")
		_, ok2, err2 := c.GetPerformer(ctx, "nope")
		Expect(err1).NotTo(HaveOccurred())
		Expect(err2).NotTo(HaveOccurred())
		Expect(ok1).To(BeFalse())
		Expect(ok2).To(BeFalse())
		Expect(inner.calls.Load()).To(Equal(int64(1)))
	})

	It("does not cache errors", func() {
		inner := &fakePerformerLookup{err: errors.New("boom")}
		c, err := NewCachingPerformerLookup(inner)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)

		_, _, err1 := c.GetPerformer(ctx, "kristen-scott")
		_, _, err2 := c.GetPerformer(ctx, "kristen-scott")
		Expect(err1).To(HaveOccurred())
		Expect(err2).To(HaveOccurred())
		Expect(inner.calls.Load()).To(Equal(int64(2)))
	})

	It("normalizes the cache key", func() {
		inner := &fakePerformerLookup{found: true}
		c, err := NewCachingPerformerLookup(inner)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)

		_, _, _ = c.GetPerformer(ctx, "kristen-scott")
		_, _, _ = c.GetPerformer(ctx, "  kristen-scott  ")
		Expect(inner.calls.Load()).To(Equal(int64(1)))
	})

	It("defaults to a 15-minute TTL", func() {
		c, err := NewCachingPerformerLookup(&fakePerformerLookup{})
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)
		Expect(c.TTL()).To(Equal(15 * time.Minute))
		Expect(DefaultPerformerCacheTTL).To(Equal(15 * time.Minute))
	})

	It("supports a custom TTL", func() {
		c, err := NewCachingPerformerLookup(&fakePerformerLookup{}, WithPerformerCacheTTL(time.Second))
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)
		Expect(c.TTL()).To(Equal(time.Second))
	})

	It("expires cached entries after the TTL", func() {
		inner := &fakePerformerLookup{found: true}
		c, err := NewCachingPerformerLookup(inner, WithPerformerCacheTTL(40*time.Millisecond))
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)

		_, _, _ = c.GetPerformer(ctx, "kristen-scott")
		_, _, _ = c.GetPerformer(ctx, "kristen-scott")
		Expect(inner.calls.Load()).To(Equal(int64(1)))

		time.Sleep(80 * time.Millisecond)

		_, _, _ = c.GetPerformer(ctx, "kristen-scott")
		Expect(inner.calls.Load()).To(Equal(int64(2)))
	})

	It("can Clear the cache", func() {
		inner := &fakePerformerLookup{found: true}
		c, err := NewCachingPerformerLookup(inner)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Close)

		_, _, _ = c.GetPerformer(ctx, "kristen-scott")
		c.Clear()
		_, _, _ = c.GetPerformer(ctx, "kristen-scott")
		Expect(inner.calls.Load()).To(Equal(int64(2)))
	})
})

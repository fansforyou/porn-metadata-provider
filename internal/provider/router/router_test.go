package router

import (
	"context"
	"errors"
	"io"
	"log/slog"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

type fakeSource struct {
	result    scene.SearchResult
	found     bool
	searchErr error

	searches int

	gotID   string
	byID    *scene.Scene
	idFound bool
	idErr   error
}

func (f *fakeSource) SearchScenes(_ context.Context, _ scene.SearchQuery) (scene.SearchResult, bool, error) {
	f.searches++
	if f.searchErr != nil {
		return scene.SearchResult{}, false, f.searchErr
	}

	return f.result, f.found, nil
}

func (f *fakeSource) GetSceneByID(_ context.Context, id string) (scene.Scene, bool, error) {
	f.gotID = id
	if f.idErr != nil {
		return scene.Scene{}, false, f.idErr
	}
	if !f.idFound || f.byID == nil {
		return scene.Scene{}, false, nil
	}

	return *f.byID, true, nil
}

type classifierSource struct {
	*fakeSource
	canMatch func(scene.SearchQuery) bool
}

func (c *classifierSource) CanMatch(q scene.SearchQuery) bool { return c.canMatch(q) }

func mustRouter(routes ...Route) *Source {
	src, err := NewSource(testLogger(), routes...)
	Expect(err).NotTo(HaveOccurred())

	return src
}

var _ = Describe("router.Source", func() {
	It("routes to the first accepting classifier", func() {
		onlyfans := &classifierSource{
			fakeSource: &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "of-1"}}, Total: 1}},
			canMatch:   func(q scene.SearchQuery) bool { return q.Filename == "onlyfans.mp4" },
		}
		pmvhaven := &classifierSource{
			fakeSource: &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "pmv-1"}}, Total: 1}},
			canMatch:   func(q scene.SearchQuery) bool { return q.Filename == "pmv.mp4" },
		}
		porndb := &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "pdb-1"}}, Total: 1}}
		src := mustRouter(
			Route{Name: "onlyfans", Source: onlyfans},
			Route{Name: "pmvhaven", Source: pmvhaven},
			Route{Name: "porndb", Source: porndb},
		)

		tests := []struct {
			filename   string
			wantGUID   string
			wantSelect *fakeSource
		}{
			{filename: "onlyfans.mp4", wantGUID: "onlyfans-of-1", wantSelect: onlyfans.fakeSource},
			{filename: "pmv.mp4", wantGUID: "pmvhaven-pmv-1", wantSelect: pmvhaven.fakeSource},
			{filename: "other.mp4", wantGUID: "porndb-pdb-1", wantSelect: porndb},
		}

		for _, tt := range tests {
			onlyfans.searches, pmvhaven.searches, porndb.searches = 0, 0, 0

			result, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Filename: tt.filename})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(result.Scenes).To(HaveLen(1))
			Expect(result.Scenes[0].GUID).To(Equal(tt.wantGUID))
			Expect(tt.wantSelect.searches).To(Equal(1))
		}
	})

	It("uses SourceHint to keep a title-only retry on the original source", func() {
		pmvhaven := &classifierSource{fakeSource: &fakeSource{}, canMatch: func(scene.SearchQuery) bool { return false }}
		porndb := &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "pdb-1"}}}}
		src := mustRouter(Route{Name: "pmvhaven", Source: pmvhaven}, Route{Name: "porndb", Source: porndb})

		_, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "Porn Perfection", SourceHint: "pmvhaven"})
		Expect(err).NotTo(HaveOccurred())
		Expect(pmvhaven.searches).To(Equal(1))
		Expect(porndb.searches).To(Equal(0))
	})

	It("does not fall through after a classifier claims a file", func() {
		onlyfans := &classifierSource{fakeSource: &fakeSource{}, canMatch: func(scene.SearchQuery) bool { return true }}
		porndb := &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "pdb-1"}}}}
		src := mustRouter(Route{Name: "onlyfans", Source: onlyfans}, Route{Name: "porndb", Source: porndb})

		_, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Filename: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
		Expect(onlyfans.searches).To(Equal(1))
		Expect(porndb.searches).To(Equal(0))
	})

	It("routes a prefixed key to the named source", func() {
		onlyfansScene := scene.Scene{GUID: "Petittits-268440502", Title: "OnlyFans scene"}
		onlyfans := &fakeSource{idFound: true, byID: &onlyfansScene}
		porndb := &fakeSource{}
		src := mustRouter(Route{Name: "onlyfans", Source: onlyfans}, Route{Name: "porndb", Source: porndb})

		sc, found, err := src.GetSceneByID(context.Background(), "onlyfans-Petittits-268440502")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(onlyfans.gotID).To(Equal("Petittits-268440502"))
		Expect(sc.GUID).To(Equal("onlyfans-Petittits-268440502"))
		Expect(porndb.gotID).To(BeEmpty())
	})

	It("propagates source errors", func() {
		src := mustRouter(Route{Name: "porndb", Source: &fakeSource{searchErr: context.DeadlineExceeded}})

		_, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue())
	})

	DescribeTable("rejects invalid routes",
		func(routes []Route) {
			_, err := NewSource(testLogger(), routes...)
			Expect(err).To(HaveOccurred())
		},
		Entry("no routes", nil),
		Entry("empty name", []Route{{Name: "", Source: &fakeSource{}}}),
		Entry("unsafe name", []Route{{Name: "only-fans", Source: &fakeSource{}}}),
		Entry("nil source", []Route{{Name: "porndb"}}),
		Entry("duplicate", []Route{{Name: "porndb", Source: &fakeSource{}}, {Name: "PornDB", Source: &fakeSource{}}}),
	)
})

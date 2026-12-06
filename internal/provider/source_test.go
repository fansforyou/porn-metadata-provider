package provider

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// stubSource is a SceneSource test double that returns canned results/errors
// and records the calls it received.
type stubSource struct {
	name  string
	order *[]string

	// SearchScenes canned behavior.
	searchResult scene.SearchResult
	searchFound  bool
	searchErr    error

	// GetSceneByID canned behavior.
	scene scene.Scene
	found bool
	idErr error

	// recorded calls
	searchCalls int
	queries     []scene.SearchQuery
	searchCtxs  []context.Context
	idCalls     int
	ids         []string
	idCtxs      []context.Context
}

func (s *stubSource) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	s.searchCalls++
	s.queries = append(s.queries, q)
	s.searchCtxs = append(s.searchCtxs, ctx)
	if s.order != nil {
		*s.order = append(*s.order, s.name)
	}
	if s.searchErr != nil {
		return scene.SearchResult{}, false, s.searchErr
	}

	return s.searchResult, s.searchFound, nil
}

func (s *stubSource) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	s.idCalls++
	s.ids = append(s.ids, id)
	s.idCtxs = append(s.idCtxs, ctx)
	if s.order != nil {
		*s.order = append(*s.order, s.name)
	}
	if s.idErr != nil {
		return scene.Scene{}, false, s.idErr
	}

	return s.scene, s.found, nil
}

var _ SceneSource = (*stubSource)(nil)
var _ SceneSource = (*FallthroughSceneSource)(nil)

var _ = Describe("FallthroughSceneSource", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = context.Background()
	})

	Describe("NewFallthroughSceneSource", func() {
		It("constructs a source with no scene sources", func() {
			ft := NewFallthroughSceneSource()

			Expect(ft).NotTo(BeNil())
		})

		It("does not mutate the caller's slice", func() {
			first := &stubSource{}
			second := &stubSource{}
			sources := []SceneSource{first, second}

			NewFallthroughSceneSource(sources...)

			Expect(sources).To(HaveLen(2))
			Expect(sources[0]).To(BeIdenticalTo(first))
			Expect(sources[1]).To(BeIdenticalTo(second))
		})

		It("keeps its own copy of the scene sources", func() {
			first := &stubSource{name: "first"}
			second := &stubSource{
				name:         "second",
				searchFound:  true,
				searchResult: scene.SearchResult{Scenes: []scene.Scene{{GUID: "second-scene"}}},
			}
			sources := []SceneSource{first, second}

			ft := NewFallthroughSceneSource(sources...)

			// Mutating the caller's slice afterwards must not affect ft.
			sources[0] = &stubSource{name: "impostor", searchFound: true, searchResult: scene.SearchResult{Scenes: []scene.Scene{{GUID: "impostor-scene"}}}}
			sources[1] = nil

			result, found, err := ft.SearchScenes(ctx, scene.SearchQuery{})

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(result.Scenes).To(Equal([]scene.Scene{{GUID: "second-scene"}}))
			Expect(first.searchCalls).To(Equal(1))
			Expect(second.searchCalls).To(Equal(1))
		})

		It("preserves source order", func() {
			var order []string
			first := &stubSource{name: "first", order: &order}
			second := &stubSource{name: "second", order: &order, searchFound: true}
			third := &stubSource{name: "third", order: &order, searchFound: true}

			ft := NewFallthroughSceneSource(first, second, third)
			_, _, err := ft.SearchScenes(ctx, scene.SearchQuery{})

			Expect(err).NotTo(HaveOccurred())
			Expect(order).To(Equal([]string{"first", "second"}))
			Expect(third.searchCalls).To(BeZero())
		})
	})

	Describe("SearchScenes", func() {
		It("returns not found and no error when there are no sources", func() {
			ft := NewFallthroughSceneSource()

			result, found, err := ft.SearchScenes(ctx, scene.SearchQuery{Title: "x"})

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(result).To(Equal(scene.SearchResult{}))
		})

		It("returns the result of the only matching source", func() {
			want := scene.SearchResult{
				Scenes: []scene.Scene{{GUID: "a", Title: "A"}, {GUID: "b", Title: "B"}},
				Total:  7,
			}
			src := &stubSource{searchFound: true, searchResult: want}
			ft := NewFallthroughSceneSource(src)

			result, found, err := ft.SearchScenes(ctx, scene.SearchQuery{Title: "x"})

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(result).To(Equal(want))
			Expect(src.searchCalls).To(Equal(1))
		})

		It("falls through sources that report no match, in order", func() {
			var order []string
			first := &stubSource{name: "first", order: &order}
			second := &stubSource{name: "second", order: &order}
			third := &stubSource{
				name:         "third",
				order:        &order,
				searchFound:  true,
				searchResult: scene.SearchResult{Scenes: []scene.Scene{{GUID: "third"}}, Total: 1},
			}
			ft := NewFallthroughSceneSource(first, second, third)

			result, found, err := ft.SearchScenes(ctx, scene.SearchQuery{Title: "x"})

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(result.Scenes).To(Equal([]scene.Scene{{GUID: "third"}}))
			Expect(result.Total).To(Equal(1))
			Expect(order).To(Equal([]string{"first", "second", "third"}))
		})

		It("returns the first match and does not query later sources", func() {
			first := &stubSource{searchFound: true, searchResult: scene.SearchResult{Scenes: []scene.Scene{{GUID: "first"}}}}
			second := &stubSource{searchFound: true, searchResult: scene.SearchResult{Scenes: []scene.Scene{{GUID: "second"}}}}
			ft := NewFallthroughSceneSource(first, second)

			result, found, err := ft.SearchScenes(ctx, scene.SearchQuery{})

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(result.Scenes).To(Equal([]scene.Scene{{GUID: "first"}}))
			Expect(first.searchCalls).To(Equal(1))
			Expect(second.searchCalls).To(BeZero())
		})

		It("returns not found and no error when no source has a match", func() {
			first := &stubSource{}
			second := &stubSource{}
			ft := NewFallthroughSceneSource(first, second)

			result, found, err := ft.SearchScenes(ctx, scene.SearchQuery{Title: "nothing"})

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(result).To(Equal(scene.SearchResult{}))
			Expect(first.searchCalls).To(Equal(1))
			Expect(second.searchCalls).To(Equal(1))
		})

		It("passes the context and query through unchanged", func() {
			type ctxKey struct{}

			src := &stubSource{}
			ft := NewFallthroughSceneSource(src)
			ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
			q := scene.SearchQuery{
				Title:      "Some Scene",
				Year:       2021,
				Filename:   "/media/some-scene.mp4",
				Guid:       "porndb://external/30668",
				Limit:      10,
				Page:       2,
				SourceHint: "porndb",
			}

			_, _, err := ft.SearchScenes(ctx, q)

			Expect(err).NotTo(HaveOccurred())
			Expect(src.queries).To(Equal([]scene.SearchQuery{q}))
			Expect(src.searchCtxs).To(HaveLen(1))
			Expect(src.searchCtxs[0]).To(BeIdenticalTo(ctx))
		})

		It("passes the query to every source it tries", func() {
			first := &stubSource{}
			second := &stubSource{searchFound: true}
			ft := NewFallthroughSceneSource(first, second)
			q := scene.SearchQuery{Title: "x", Year: 2021, Page: 3}

			_, _, err := ft.SearchScenes(ctx, q)

			Expect(err).NotTo(HaveOccurred())
			Expect(first.queries).To(Equal([]scene.SearchQuery{q}))
			Expect(second.queries).To(Equal([]scene.SearchQuery{q}))
		})

		Context("when a source returns an error", func() {
			It("wraps the error and reports not found with an empty result", func() {
				errBoom := errors.New("boom")
				src := &stubSource{searchErr: errBoom}
				ft := NewFallthroughSceneSource(src)

				result, found, err := ft.SearchScenes(ctx, scene.SearchQuery{})

				Expect(found).To(BeFalse())
				Expect(result).To(Equal(scene.SearchResult{}))
				Expect(err).To(HaveOccurred())
				Expect(err).To(MatchError(ContainSubstring("failed to search scenes with fallthrough")))
				Expect(err).To(MatchError(errBoom))
			})

			It("stops at the first error and does not query later sources", func() {
				failing := &stubSource{searchErr: errors.New("boom")}
				later := &stubSource{searchFound: true}
				ft := NewFallthroughSceneSource(failing, later)

				_, _, err := ft.SearchScenes(ctx, scene.SearchQuery{})

				Expect(err).To(HaveOccurred())
				Expect(failing.searchCalls).To(Equal(1))
				Expect(later.searchCalls).To(BeZero())
			})

			It("propagates an error from a later source after earlier sources miss", func() {
				miss := &stubSource{}
				failing := &stubSource{searchErr: errors.New("boom")}
				later := &stubSource{searchFound: true}
				ft := NewFallthroughSceneSource(miss, failing, later)

				_, found, err := ft.SearchScenes(ctx, scene.SearchQuery{})

				Expect(err).To(HaveOccurred())
				Expect(found).To(BeFalse())
				Expect(miss.searchCalls).To(Equal(1))
				Expect(failing.searchCalls).To(Equal(1))
				Expect(later.searchCalls).To(BeZero())
			})
		})
	})

	Describe("GetSceneByID", func() {
		It("returns not found and no error when there are no sources", func() {
			ft := NewFallthroughSceneSource()

			sc, found, err := ft.GetSceneByID(ctx, "abc-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(sc).To(Equal(scene.Scene{}))
		})

		It("returns the scene from the only source that knows the id", func() {
			want := scene.Scene{GUID: "abc-123", Title: "Scene", Site: &scene.Site{Name: "Site"}, Tags: []string{"tag"}}
			src := &stubSource{scene: want, found: true}
			ft := NewFallthroughSceneSource(src)

			sc, found, err := ft.GetSceneByID(ctx, "abc-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(sc).To(Equal(want))
			Expect(src.idCalls).To(Equal(1))
			Expect(src.ids).To(Equal([]string{"abc-123"}))
		})

		It("falls through sources that report not found, in order", func() {
			var order []string
			first := &stubSource{name: "first", order: &order}
			second := &stubSource{name: "second", order: &order, scene: scene.Scene{GUID: "abc-123"}, found: true}
			ft := NewFallthroughSceneSource(first, second)

			sc, found, err := ft.GetSceneByID(ctx, "abc-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(sc).To(Equal(scene.Scene{GUID: "abc-123"}))
			Expect(order).To(Equal([]string{"first", "second"}))
		})

		It("returns the first match and does not query later sources", func() {
			first := &stubSource{scene: scene.Scene{GUID: "abc-123", Title: "First"}, found: true}
			second := &stubSource{scene: scene.Scene{GUID: "abc-123", Title: "Second"}, found: true}
			ft := NewFallthroughSceneSource(first, second)

			sc, found, err := ft.GetSceneByID(ctx, "abc-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(sc.Title).To(Equal("First"))
			Expect(first.idCalls).To(Equal(1))
			Expect(second.idCalls).To(BeZero())
		})

		It("returns not found and no error when no source knows the id", func() {
			first := &stubSource{}
			second := &stubSource{}
			ft := NewFallthroughSceneSource(first, second)

			sc, found, err := ft.GetSceneByID(ctx, "missing")

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(sc).To(Equal(scene.Scene{}))
			Expect(first.idCalls).To(Equal(1))
			Expect(second.idCalls).To(Equal(1))
			Expect(first.ids).To(Equal([]string{"missing"}))
			Expect(second.ids).To(Equal([]string{"missing"}))
		})

		It("passes the context and id through unchanged", func() {
			type ctxKey struct{}

			src := &stubSource{}
			ft := NewFallthroughSceneSource(src)
			ctx := context.WithValue(context.Background(), ctxKey{}, "marker")

			_, _, err := ft.GetSceneByID(ctx, "some/id with spaces")

			Expect(err).NotTo(HaveOccurred())
			Expect(src.ids).To(Equal([]string{"some/id with spaces"}))
			Expect(src.idCtxs).To(HaveLen(1))
			Expect(src.idCtxs[0]).To(BeIdenticalTo(ctx))
		})

		Context("when a source returns an error", func() {
			It("wraps the error, reports not found and an empty scene", func() {
				errBoom := errors.New("boom")
				src := &stubSource{idErr: errBoom}
				ft := NewFallthroughSceneSource(src)

				sc, found, err := ft.GetSceneByID(ctx, "abc-123")

				Expect(found).To(BeFalse())
				Expect(sc).To(Equal(scene.Scene{}))
				Expect(err).To(HaveOccurred())
				Expect(err).To(MatchError(ContainSubstring("failed to retrieve scene by ID 'abc-123' with fallthrough")))
				Expect(err).To(MatchError(errBoom))
			})

			It("stops at the first error and does not query later sources", func() {
				failing := &stubSource{idErr: errors.New("boom")}
				later := &stubSource{scene: scene.Scene{GUID: "abc-123"}, found: true}
				ft := NewFallthroughSceneSource(failing, later)

				_, _, err := ft.GetSceneByID(ctx, "abc-123")

				Expect(err).To(HaveOccurred())
				Expect(failing.idCalls).To(Equal(1))
				Expect(later.idCalls).To(BeZero())
			})

			It("propagates an error from a later source after earlier sources miss", func() {
				miss := &stubSource{}
				failing := &stubSource{idErr: errors.New("boom")}
				later := &stubSource{scene: scene.Scene{GUID: "abc-123"}, found: true}
				ft := NewFallthroughSceneSource(miss, failing, later)

				_, found, err := ft.GetSceneByID(ctx, "abc-123")

				Expect(err).To(HaveOccurred())
				Expect(found).To(BeFalse())
				Expect(miss.idCalls).To(Equal(1))
				Expect(failing.idCalls).To(Equal(1))
				Expect(later.idCalls).To(BeZero())
			})
		})
	})
})

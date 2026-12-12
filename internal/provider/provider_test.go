package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/plex"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// mustURL parses raw as an absolute URL, failing the current spec if invalid.
func mustURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	return u
}

// --- fake source -----------------------------------------------------------

const (
	testSlug  = "test"
	testTitle = "Test Provider"
)

var testIdentifier = mustProviderIdentifier(testSlug, false)

// mustProviderIdentifier builds a provider identifier, failing if slug is invalid.
func mustProviderIdentifier(slug string, devMode bool) string {
	id, err := ProviderIdentifier(slug, devMode)
	if err != nil {
		panic(err)
	}

	return id
}

// newTestService constructs a Service with the default test identity.
func newTestService(source SceneSource, opts ...Option) *Service {
	svc, err := NewService(testSlug, testTitle, source, opts...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	return svc
}

type fakeSource struct {
	scenes    []scene.Scene
	found     bool
	err       error
	lastQuery scene.SearchQuery
	queries   []scene.SearchQuery
	total     int
	gotID     string
	byID      *scene.Scene
	idFound   bool
	idErr     error
}

func (f *fakeSource) SearchScenes(_ context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	f.lastQuery = q
	f.queries = append(f.queries, q)
	if f.err != nil {
		return scene.SearchResult{}, false, f.err
	}
	if !f.found {
		return scene.SearchResult{Total: f.total}, false, nil
	}

	total := len(f.scenes)
	if f.total > 0 {
		total = f.total
	}

	return scene.SearchResult{Scenes: f.scenes, Total: total}, true, nil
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

// pagedSource serves scenes from a fixed list using SearchQuery.Page and
// SearchQuery.Limit, so tests can verify the exact window returned to Plex.
type pagedSource struct {
	scenes  []scene.Scene
	queries []scene.SearchQuery
}

func (p *pagedSource) SearchScenes(_ context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	p.queries = append(p.queries, q)

	page := q.Page
	if page <= 0 {
		page = 1
	}
	limit := q.Limit
	if limit <= 0 {
		limit = len(p.scenes)
	}

	start := (page - 1) * limit
	if start >= len(p.scenes) {
		// Past the end: report the known total with an empty page.
		return scene.SearchResult{Total: len(p.scenes)}, false, nil
	}
	end := min(start+limit, len(p.scenes))

	return scene.SearchResult{
		Scenes: append([]scene.Scene(nil), p.scenes[start:end]...),
		Total:  len(p.scenes),
	}, true, nil
}

func (p *pagedSource) GetSceneByID(_ context.Context, _ string) (scene.Scene, bool, error) {
	return scene.Scene{}, false, nil
}

// --- scene mapping ---------------------------------------------------------

var _ = Describe("SceneToPlexMetadata", func() {
	Context("with a fully populated scene", func() {
		var (
			sc scene.Scene
			md plex.Metadata
		)

		BeforeEach(func() {
			sc = scene.Scene{
				GUID:          "d284e2a0-789d-4e6c-beb9-6e61c24e8b84",
				Title:         "Smokin Hot Brunette",
				Description:   new("a scene"),
				Date:          new(time.Date(2021, 11, 15, 0, 0, 0, 0, time.UTC)),
				Duration:      new(1000 * time.Second),
				PosterURL:     mustURL("https://example/poster.jpg"),
				BackgroundURL: mustURL("https://example/bg.jpg"),
				Site:          &scene.Site{Name: "Naughty Office"},
				Tags:          []string{"Brunette", "Office"},
				Performers:    []scene.Performer{{Name: "Silvia Saige", Character: new("Silvia"), FaceURL: mustURL("https://example/face.jpg")}},
				Directors:     []scene.Person{{Name: "Some Director", FaceURL: mustURL("https://example/director-face.jpg")}},
			}
			md = SceneToPlexMetadata(sc, testIdentifier, slog.Default())
		})

		It("maps identity and routing fields", func() {
			Expect(md.Type).To(Equal(plex.TypeMovie))
			Expect(md.RatingKey).To(Equal(sc.GUID))
			Expect(md.Key).To(Equal(MetadataKeyPrefix + "/" + sc.GUID))
			Expect(md.Guid).To(Equal(testIdentifier + "://movie/" + sc.GUID))
			Expect(md.Title).To(Equal(sc.Title))
		})

		It("maps date and duration", func() {
			Expect(md.OriginallyAvailableAt).To(Equal("2021-11-15"))
			Expect(md.Year).To(Equal(2021))
			Expect(md.Duration).To(Equal(1000 * 1000))
		})

		It("maps artwork", func() {
			Expect(md.Thumb).To(Equal(sc.PosterURL.String()))
			Expect(md.Art).To(Equal(sc.BackgroundURL.String()))

			var hasPoster, hasBg bool
			for _, im := range md.Image {
				if im.Type == plex.ImageCoverPoster && im.URL == sc.PosterURL.String() {
					hasPoster = true
				}
				if im.Type == plex.ImageBackground && im.URL == sc.BackgroundURL.String() {
					hasBg = true
				}
			}
			Expect(hasPoster).To(BeTrue(), "poster image missing")
			Expect(hasBg).To(BeTrue(), "background image missing")
		})

		It("maps studio, genres, performers and directors", func() {
			Expect(md.Studio).To(Equal("Naughty Office"))
			Expect(md.Genre).To(HaveLen(2))
			Expect(md.Role).To(HaveLen(1))
			Expect(md.Role[0].Tag).To(Equal("Silvia Saige"))
			Expect(md.Role[0].Role).To(Equal("Silvia"))
			Expect(md.Director).To(HaveLen(1))
			Expect(md.Director[0].Tag).To(Equal("Some Director"))
			Expect(md.Director[0].Thumb).To(Equal("https://example/director-face.jpg"))
		})

		It("marks the item as adult with an XXX rating", func() {
			Expect(md.IsAdult).To(BeTrue())
			Expect(md.ContentRating).To(Equal(plex.ContentRatingAdult))
			Expect(md.ContentRating).To(Equal("XXX"))
		})
	})

	Context("with a minimal scene", func() {
		var md plex.Metadata

		BeforeEach(func() {
			md = SceneToPlexMetadata(scene.Scene{GUID: "abc", Title: "Only Title"}, testIdentifier, slog.Default())
		})

		It("leaves optional metadata empty", func() {
			Expect(md.Summary).To(BeEmpty())
			Expect(md.OriginallyAvailableAt).To(BeEmpty())
			Expect(md.Year).To(BeZero())
			Expect(md.Duration).To(BeZero())
		})

		It("has no artwork", func() {
			Expect(md.Thumb).To(BeEmpty())
			Expect(md.Art).To(BeEmpty())
			Expect(md.Image).To(BeEmpty())
		})

		It("still marks the item as adult with an XXX rating", func() {
			Expect(md.IsAdult).To(BeTrue())
			Expect(md.ContentRating).To(Equal("XXX"))
		})

		It("does not invent external guids", func() {
			for _, g := range md.GuidArray {
				Expect(g.ID).NotTo(HavePrefix("porndb://external/"))
			}
		})

		It("emits only provider-scoped and external guids", func() {
			for _, g := range md.GuidArray {
				Expect(g.ID).NotTo(HavePrefix("porndb://scene/"))
			}
		})
	})
})

var _ = Describe("sanitizeRatingKey", func() {
	It("preserves UUIDs", func() {
		Expect(sanitizeRatingKey("d284e2a0-789d-4e6c-beb9-6e61c24e8b84")).
			To(Equal("d284e2a0-789d-4e6c-beb9-6e61c24e8b84"))
	})

	It("replaces unsafe characters", func() {
		got := sanitizeRatingKey("weird/key with spaces!")
		Expect(got).NotTo(ContainSubstring(" "))
		Expect(got).NotTo(ContainSubstring("/"))
		Expect(got).NotTo(ContainSubstring("!"))
	})
})

// --- match -----------------------------------------------------------------

var _ = Describe("Match", func() {
	var (
		source SceneSource
		svc    *Service
	)

	JustBeforeEach(func() {
		svc = newTestService(source)
	})

	Context("when the request is not a movie", func() {
		BeforeEach(func() {
			source = &fakeSource{found: true, scenes: []scene.Scene{{GUID: "1"}}}
		})

		It("returns an empty container", func() {
			mc, err := svc.Match(context.Background(), plex.MatchRequest{Type: plex.MetadataTypeShow, Title: "foo"}, plex.Paging{})
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(BeZero())
			Expect(mc.Metadata).To(BeEmpty())
		})
	})

	Context("when nothing is found", func() {
		BeforeEach(func() {
			source = &fakeSource{found: false}
		})

		It("returns an empty container and no error", func() {
			mc, err := svc.Match(context.Background(), plex.MatchRequest{Type: 1, Title: "nothing"}, plex.Paging{})
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(BeZero())
		})
	})

	Context("when there is no searchable query", func() {
		BeforeEach(func() {
			source = &fakeSource{found: true, scenes: []scene.Scene{{GUID: "1"}}}
		})

		It("returns an empty container", func() {
			mc, err := svc.Match(context.Background(), plex.MatchRequest{Type: 1}, plex.Paging{})
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(BeZero())
		})
	})

	Context("when scenes have unusable ids", func() {
		BeforeEach(func() {
			// A non-empty GUID that sanitizes to an empty ratingKey is dropped.
			source = &fakeSource{found: true, scenes: []scene.Scene{{GUID: "!!!", Title: "x"}}}
		})

		It("returns an empty container", func() {
			mc, err := svc.Match(context.Background(), plex.MatchRequest{Type: 1, Title: "x"}, plex.Paging{})
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(BeZero())
			Expect(mc.Metadata).To(BeEmpty())
		})
	})

	Context("when a scene id would be rewritten by sanitization", func() {
		BeforeEach(func() {
			// The sanitized key would not round-trip to the source id, so the
			// scene is unaddressable and must be dropped.
			source = &fakeSource{found: true, scenes: []scene.Scene{{GUID: "abc def", Title: "x"}}}
		})

		It("drops the scene instead of emitting an unaddressable key", func() {
			mc, err := svc.Match(context.Background(), plex.MatchRequest{Type: 1, Title: "x"}, plex.Paging{})
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(BeZero())
			Expect(mc.Metadata).To(BeEmpty())
		})
	})

	Context("with a title search", func() {
		BeforeEach(func() {
			source = &fakeSource{
				found:  true,
				scenes: []scene.Scene{{GUID: "1", Title: "First"}, {GUID: "2", Title: "Second"}},
			}
		})

		When("manual is not set", func() {
			It("returns only the best match", func() {
				mc, err := svc.Match(context.Background(), plex.MatchRequest{Type: plex.MetadataTypeMovie, Title: "foo"}, plex.Paging{})
				Expect(err).NotTo(HaveOccurred())
				Expect(mc.Size).To(Equal(1))
				Expect(mc.Metadata).To(HaveLen(1))
				Expect(mc.Metadata[0].RatingKey).To(Equal("1"))
				Expect(mc.Identifier).To(Equal(testIdentifier))
			})

			It("ignores a page offset for the single best match", func() {
				mc, err := svc.Match(
					context.Background(),
					plex.MatchRequest{Type: plex.MetadataTypeMovie, Title: "foo"},
					plex.Paging{Start: 5, Size: 20},
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(mc.Size).To(Equal(1))
				Expect(mc.Offset).To(BeZero())
				Expect(mc.Metadata[0].RatingKey).To(Equal("1"))
			})
		})

		When("manual is set", func() {
			BeforeEach(func() {
				source = &fakeSource{
					found:  true,
					scenes: []scene.Scene{{GUID: "1"}, {GUID: "2"}, {GUID: "3"}},
				}
			})

			It("returns the full list", func() {
				mc, err := svc.Match(
					context.Background(),
					plex.MatchRequest{Type: plex.MetadataTypeMovie, Title: "foo", Manual: 1},
					plex.Paging{Size: 20},
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(mc.Size).To(Equal(3))
				Expect(mc.TotalSize).To(Equal(3))
			})
		})
	})

	Context("when the year does not match", func() {
		var src *fakeSource

		BeforeEach(func() {
			src = &fakeSource{found: false}
			source = src
		})

		It("retries without the year", func() {
			_, _ = svc.Match(context.Background(), plex.MatchRequest{Type: 1, Title: "x", Year: 2021}, plex.Paging{})

			Expect(src.queries).To(HaveLen(2))
			Expect(src.queries[0].Year).To(Equal(2021))
			Expect(src.queries[1].Year).To(BeZero())
		})

		It("does not retry without the year on a deep page", func() {
			_, _ = svc.Match(
				context.Background(),
				plex.MatchRequest{Type: 1, Title: "x", Year: 2021, Manual: 1},
				plex.Paging{Start: 40, Size: 20},
			)

			Expect(src.queries).To(HaveLen(1))
			Expect(src.queries[0].Year).To(Equal(2021))
			Expect(src.queries[0].Page).To(Equal(3))
		})
	})

	Context("when an empty page has a known total", func() {
		BeforeEach(func() {
			// found=false with a non-zero total must not look like "no match".
			source = &fakeSource{found: false, total: 5}
		})

		It("preserves the total and clamps the offset", func() {
			mc, err := svc.Match(
				context.Background(),
				plex.MatchRequest{Type: 1, Title: "x", Manual: 1},
				plex.Paging{Start: 40, Size: 20},
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(BeZero())
			Expect(mc.TotalSize).To(Equal(5))
			Expect(mc.Offset).To(Equal(5))
		})
	})

	Context("with a guid", func() {
		var (
			src  *fakeSource
			guid string
		)

		BeforeEach(func() {
			sc := scene.Scene{GUID: "abc-123", Title: "T"}
			src = &fakeSource{idFound: true, byID: &sc}
			source = src
			guid = testIdentifier + "://movie/abc-123"
		})

		It("resolves the guid and returns it on the result", func() {
			mc, err := svc.Match(context.Background(), plex.MatchRequest{Type: 1, Guid: guid}, plex.Paging{})
			Expect(err).NotTo(HaveOccurred())
			Expect(src.gotID).To(Equal("abc-123"))
			Expect(mc.Size).To(Equal(1))
			Expect(mc.Metadata[0].Guid).To(Equal(guid))
		})

		It("ignores a page offset for a direct guid hit", func() {
			mc, err := svc.Match(
				context.Background(),
				plex.MatchRequest{Type: 1, Guid: guid},
				plex.Paging{Start: 5, Size: 20},
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(Equal(1))
			Expect(mc.Offset).To(BeZero())
		})

		When("the lookup fails", func() {
			BeforeEach(func() {
				src.idErr = context.DeadlineExceeded
			})

			It("propagates the error instead of falling back to a search", func() {
				_, err := svc.Match(context.Background(), plex.MatchRequest{Type: 1, Guid: guid}, plex.Paging{})
				Expect(err).To(MatchError(context.DeadlineExceeded))
				Expect(src.queries).To(BeEmpty())
			})
		})
	})

	Context("with a foreign guid", func() {
		var src *fakeSource

		BeforeEach(func() {
			src = &fakeSource{found: true, scenes: []scene.Scene{{GUID: "found", Title: "T"}}}
			source = src
		})

		It("treats it as a search hint instead of a direct scene id", func() {
			mc, err := svc.Match(
				context.Background(),
				plex.MatchRequest{Type: 1, Title: "x", Guid: "porndb://scene/other-provider-id"},
				plex.Paging{},
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(src.gotID).To(BeEmpty())
			Expect(src.queries).To(HaveLen(1))
			Expect(src.queries[0].Guid).To(Equal("porndb://scene/other-provider-id"))
			Expect(mc.Metadata[0].RatingKey).To(Equal("found"))
		})
	})

	Context("with a filename", func() {
		var src *fakeSource

		BeforeEach(func() {
			src = &fakeSource{found: true, scenes: []scene.Scene{{GUID: "1", Title: "X"}}}
			source = src
		})

		It("derives the title from the filename", func() {
			_, _ = svc.Match(
				context.Background(),
				plex.MatchRequest{Type: 1, Filename: "/Movies/Some Scene Title (2021).mp4"},
				plex.Paging{},
			)
			Expect(src.lastQuery.Title).To(ContainSubstring("Some Scene Title"))
		})
	})

	Context("with paging", func() {
		BeforeEach(func() {
			source = &fakeSource{
				found:  true,
				scenes: []scene.Scene{{GUID: "1"}, {GUID: "2"}, {GUID: "3"}, {GUID: "4"}},
			}
		})

		It("applies the offset and page size", func() {
			mc, err := svc.Match(
				context.Background(),
				plex.MatchRequest{Type: 1, Title: "x", Manual: 1},
				plex.Paging{Start: 1, Size: 2},
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Size).To(Equal(2))
			Expect(mc.Metadata[0].RatingKey).To(Equal("2"))
			Expect(mc.Offset).To(Equal(1))
		})

		It("clamps an out-of-range offset instead of panicking", func() {
			mc, err := svc.Match(
				context.Background(),
				plex.MatchRequest{Type: 1, Title: "x", Manual: 1},
				plex.Paging{Start: int(^uint(0) >> 1), Size: 2},
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(mc.Offset).To(Equal(4))
			Expect(mc.Size).To(BeNumerically("==", 2))
			Expect(mc.TotalSize).To(Equal(4))
		})

		Context("for a deep manual page", func() {
			var src *fakeSource

			BeforeEach(func() {
				src = &fakeSource{
					found:  true,
					total:  100,
					scenes: []scene.Scene{{GUID: "1"}, {GUID: "2"}, {GUID: "3"}, {GUID: "4"}},
				}
				source = src
			})

			It("requests that upstream page instead of over-fetching a window", func() {
				mc, err := svc.Match(
					context.Background(),
					plex.MatchRequest{Type: 1, Title: "x", Manual: 1},
					plex.Paging{Start: 40, Size: 20},
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(src.queries).To(HaveLen(1))
				Expect(src.queries[0].Page).To(Equal(3))
				Expect(src.queries[0].Limit).To(Equal(20))
				Expect(mc.Offset).To(Equal(40))
				Expect(mc.TotalSize).To(Equal(100))
			})
		})

		Context("over a paged source", func() {
			var src *pagedSource

			BeforeEach(func() {
				scenes := make([]scene.Scene, 45)
				for i := range scenes {
					scenes[i] = scene.Scene{GUID: fmt.Sprintf("s%02d", i)}
				}
				src = &pagedSource{scenes: scenes}
				source = src
			})

			It("stitches two upstream pages for a misaligned start", func() {
				mc, err := svc.Match(
					context.Background(),
					plex.MatchRequest{Type: 1, Title: "x", Manual: 1},
					plex.Paging{Start: 5, Size: 10},
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(src.queries).To(HaveLen(2))
				Expect(src.queries[0].Page).To(Equal(1))
				Expect(src.queries[1].Page).To(Equal(2))
				Expect(mc.Offset).To(Equal(5))
				Expect(mc.TotalSize).To(Equal(45))
				Expect(mc.Size).To(Equal(10))

				want := []string{"s05", "s06", "s07", "s08", "s09", "s10", "s11", "s12", "s13", "s14"}
				got := make([]string, 0, len(mc.Metadata))
				for _, md := range mc.Metadata {
					got = append(got, md.RatingKey)
				}
				Expect(got).To(Equal(want))
			})

			It("preserves the total for a past-the-end page", func() {
				mc, err := svc.Match(
					context.Background(),
					plex.MatchRequest{Type: 1, Title: "x", Year: 2021, Manual: 1},
					plex.Paging{Start: 60, Size: 10},
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(src.queries).To(HaveLen(1))
				Expect(mc.Size).To(BeZero())
				Expect(mc.TotalSize).To(Equal(45))
				Expect(mc.Offset).To(Equal(45))
			})

		})
	})

	Context("when the source errors", func() {
		BeforeEach(func() {
			source = &fakeSource{err: context.DeadlineExceeded}
		})

		It("propagates the error instead of reporting not-found", func() {
			_, err := svc.Match(context.Background(), plex.MatchRequest{Type: 1, Title: "x"}, plex.Paging{})
			Expect(err).To(MatchError(context.DeadlineExceeded))
		})
	})
})

var _ = Describe("searchWithFallback", func() {
	It("retries artist + title with title only on the same source", func() {
		source := &fakeSource{found: false, total: 0}
		svc := newTestService(source)
		q := scene.SearchQuery{
			Title:      "Maddy2000pmv Porn Perfection",
			Filename:   `PMVs\Maddy2000pmv\Maddy2000pmv Porn Perfection`,
			SourceHint: "pmvhaven",
			Page:       1,
		}

		_, found, _, err := svc.searchWithFallback(context.Background(), q)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
		Expect(source.queries).To(HaveLen(2))
		Expect(source.queries[0].Title).To(Equal("Maddy2000pmv Porn Perfection"))
		Expect(source.queries[1].Title).To(Equal("Porn Perfection"))
		Expect(source.queries[1].SourceHint).To(Equal("pmvhaven"))
		Expect(source.queries[1].Filename).To(Equal(q.Filename))
	})
})

// --- paging ----------------------------------------------------------------

var _ = Describe("ParsePaging", func() {
	DescribeTable("normalizes Plex paging parameters",
		func(start, size string, defaultSize, wantStart, wantSize int) {
			p := ParsePaging(start, size, defaultSize)
			Expect(p.Start).To(Equal(wantStart))
			Expect(p.Size).To(Equal(wantSize))
		},
		Entry(`treats start "1" as offset 0`, "1", "", 20, 0, 20),
		Entry(`honors size "5"`, "0", "5", 20, 0, 5),
		Entry(`treats start "20" as offset 19`, "20", "", 20, 19, 20),
		Entry(`normalizes start "11" and keeps size "10"`, "11", "10", 20, 10, 10),
		Entry("uses the defaults when empty", "", "", 20, 0, 20),
		Entry("caps an oversized page size", "1", "100000", 20, 0, MaxPageSize),
		Entry("caps an oversized start", "9223372036854775807", "", 20, MaxPageStart, 20),
		Entry("caps a size configured above the maximum", "", "", 100000, 0, MaxPageSize),
		Entry("normalizes a negative start", "-5", "", 20, 0, 20),
	)
})

var _ = Describe("matchFilename", func() {
	It("prefers an explicit filename", func() {
		Expect(matchFilename(plex.MatchRequest{Filename: `/real/file.mp4`, Title: `PMVs\Artist\Other`})).To(Equal(`/real/file.mp4`))
	})

	It("keeps a raw PMV path from title when filename is empty", func() {
		Expect(matchFilename(plex.MatchRequest{Title: `PMVs\Nideroi\Nideroi - 2026-11-23 - Breathtaking`})).To(Equal(`PMVs\Nideroi\Nideroi - 2026-11-23 - Breathtaking`))
	})

	It("does not treat a plain title as a filename", func() {
		Expect(matchFilename(plex.MatchRequest{Title: "Nideroi Breathtaking"})).To(BeEmpty())
	})
})

var _ = Describe("matchQuery", func() {
	DescribeTable("adds artist names from file paths",
		func(req plex.MatchRequest, want string) {
			Expect(matchQuery(req)).To(Equal(want))
		},
		Entry("artist in containing folder", plex.MatchRequest{Filename: "/pmvs/Nideroi/Breathtaking.mp4"}, "Nideroi Breathtaking"),
		Entry("artist in containing folder with explicit title", plex.MatchRequest{Title: "Breathtaking", Filename: `C:\PMVs\Nideroi\Breathtaking.mp4`}, "Nideroi Breathtaking"),
		Entry("artist in filename", plex.MatchRequest{Filename: "Nideroi - 2026-11-03 - Breathtaking.mp4"}, "Nideroi Breathtaking"),
		Entry("artist in filename with explicit title", plex.MatchRequest{Title: "Breathtaking", Filename: "Nideroi - 2026-11-03 - Breathtaking.mp4"}, "Nideroi Breathtaking"),
		Entry("Plex normalized date in title", plex.MatchRequest{Title: `PMVs\Nideroi\Nideroi 2026 11 23 Breathtaking`}, "Nideroi Breathtaking"),
		Entry("Plex normalized date without separators", plex.MatchRequest{Title: `PMVs\Nideroi\Nideroi 20261123 Breathtaking`}, "Nideroi Breathtaking"),
		Entry("hyphenated date with normalized separators", plex.MatchRequest{Title: `PMVs\Nideroi\Nideroi - 2026 11 23 - Breathtaking`}, "Nideroi Breathtaking"),
		Entry("skips PMVs containing folder", plex.MatchRequest{Filename: "/PMVs/Breathtaking.mp4"}, "Breathtaking"),
		Entry("skips PMV containing folder case-insensitively", plex.MatchRequest{Filename: "/pmv/Breathtaking.mp4"}, "Breathtaking"),
		Entry("skips PMVs containing folder case-insensitively", plex.MatchRequest{Filename: `/PmVs\Breathtaking.mp4`}, "Breathtaking"),
	)
})

var _ = Describe("Provider feature gating", func() {
	featureTypes := func(svc *Service) []string {
		var out []string
		for _, f := range svc.Provider().MediaProvider.Feature {
			out = append(out, f.Type)
		}
		return out
	}

	It("advertises collection only when WithCollections is enabled", func() {
		plain, err := NewService("porndb", "PornDB", stubSceneSource{})
		Expect(err).NotTo(HaveOccurred())
		Expect(featureTypes(plain)).To(ConsistOf("metadata", "match"))
		Expect(featureTypes(plain)).NotTo(ContainElement("collection"))

		withCollections, err := NewService("porndb", "PornDB", stubSceneSource{}, WithCollections(true))
		Expect(err).NotTo(HaveOccurred())
		Expect(featureTypes(withCollections)).To(ContainElement("collection"))
	})
})

type stubSceneSource struct{}

func (stubSceneSource) SearchScenes(ctx context.Context, q scene.SearchQuery) (scene.SearchResult, bool, error) {
	return scene.SearchResult{}, false, nil
}

func (stubSceneSource) GetSceneByID(ctx context.Context, id string) (scene.Scene, bool, error) {
	return scene.Scene{}, false, nil
}

var _ = Describe("titleFromFilename", func() {
	DescribeTable("derives a title from a path",
		func(in, want string) {
			Expect(titleFromFilename(in)).To(Equal(want))
		},
		Entry("strips directories and extension", "/Movies/Back to the Future (1985).mp4", "Back to the Future (1985)"),
		Entry("handles Windows paths", `C:\TV Shows\Adventure Time S08E01.mp4`, "Adventure Time S08E01"),
		Entry("keeps a bare filename", "scene.mp4", "scene"),
		Entry("returns empty for an empty path", "", ""),
	)
})

var _ = Describe("SceneToPlexMatch", func() {
	It("uses the canonical scene title so Plex imports it unchanged", func() {
		sc := scene.Scene{
			GUID:  "668fd90390c393c83960a0ae",
			Title: "BREATHTAKING",
			Site:  &scene.Site{Name: "Nideroi"},
		}

		match := SceneToPlexMatch(sc, testIdentifier, slog.Default())
		metadata := SceneToPlexMetadata(sc, testIdentifier, slog.Default())

		Expect(match.Title).To(Equal("BREATHTAKING"))
		Expect(metadata.Title).To(Equal("BREATHTAKING"))
	})
})

var _ = Describe("extractSceneID", func() {
	var svc *Service

	BeforeEach(func() {
		svc = newTestService(&fakeSource{})
	})

	It("extracts the id from its own movie scheme", func() {
		id, ok := svc.extractSceneID(testIdentifier + "://movie/abc-123")
		Expect(ok).To(BeTrue())
		Expect(id).To(Equal("abc-123"))
	})

	It("matches the scheme case-insensitively", func() {
		id, ok := svc.extractSceneID(strings.ToUpper(testIdentifier) + "://movie/abc-123")
		Expect(ok).To(BeTrue())
		Expect(id).To(Equal("abc-123"))
	})

	It("rejects bare ids", func() {
		_, ok := svc.extractSceneID("abc-123")
		Expect(ok).To(BeFalse())
	})

	It("rejects the porndb namespace", func() {
		_, ok := svc.extractSceneID("porndb://scene/uuid-here")
		Expect(ok).To(BeFalse())
	})

	It("rejects the external namespace", func() {
		_, ok := svc.extractSceneID("porndb://external/30668")
		Expect(ok).To(BeFalse())
	})

	It("ignores foreign schemes", func() {
		_, ok := svc.extractSceneID("imdb://tt123")
		Expect(ok).To(BeFalse())
	})

	DescribeTable("rejects malformed own GUIDs",
		func(guid string) {
			_, ok := svc.extractSceneID(guid)
			Expect(ok).To(BeFalse())
		},
		Entry("missing type", testIdentifier+"://abc-123"),
		Entry("empty id", testIdentifier+"://movie/"),
		Entry("non-movie type", testIdentifier+"://show/abc-123"),
		Entry("nested id", testIdentifier+"://movie/abc/123"),
	)
})

var _ = Describe("ProviderIdentifier", func() {
	DescribeTable("builds the Plex provider identifier",
		func(slug, want string) {
			got, err := ProviderIdentifier(slug, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal(want))
		},
		Entry("appends the slug", "porndb", "tv.plex.agents.custom.fansforyou.porndb"),
		Entry("trims surrounding whitespace", "  example  ", "tv.plex.agents.custom.fansforyou.example"),
		Entry("replaces invalid characters", "my provider!", "tv.plex.agents.custom.fansforyou.my.provider"),
	)

	It("appends .development when dev mode is enabled", func() {
		got, err := ProviderIdentifier("porndb", true)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal("tv.plex.agents.custom.fansforyou.porndb.development"))
	})

	DescribeTable("rejects an empty slug",
		func(slug string, devMode bool) {
			_, err := ProviderIdentifier(slug, devMode)
			Expect(err).To(HaveOccurred())
		},
		Entry("empty", "", false),
		Entry("whitespace only", "   ", false),
		Entry("only invalid characters", "!!!", false),
		Entry("in dev mode", "", true),
	)
})

var _ = Describe("NewService", func() {
	It("rejects a nil source", func() {
		_, err := NewService("test", "Title", nil)
		Expect(err).To(HaveOccurred())
	})

	It("rejects an empty slug", func() {
		_, err := NewService(" ", "Title", &fakeSource{})
		Expect(err).To(HaveOccurred())
	})

	It("rejects an empty title", func() {
		_, err := NewService("test", " ", &fakeSource{})
		Expect(err).To(HaveOccurred())
	})
})

// --- provider definition ---------------------------------------------------

var _ = Describe("Provider", func() {
	var resp plex.MediaProviderResponse

	BeforeEach(func() {
		resp = newTestService(&fakeSource{}).Provider()
	})

	It("identifies the provider", func() {
		Expect(resp.MediaProvider.Identifier).To(Equal(testIdentifier))
		Expect(resp.MediaProvider.Title).To(Equal(testTitle))
	})

	It("declares the movie type and scheme", func() {
		Expect(resp.MediaProvider.Types).To(HaveLen(1))
		Expect(resp.MediaProvider.Types[0].Type).To(Equal(plex.MetadataTypeMovie))
		Expect(resp.MediaProvider.Types[0].Scheme).
			To(ContainElement(plex.Scheme{Scheme: resp.MediaProvider.Identifier}))
	})

	It("advertises relative metadata and match feature keys", func() {
		Expect(resp.MediaProvider.Feature).
			To(ContainElement(plex.Feature{Type: plex.FeatureMetadata, Key: MetadataFeaturePath}))
		Expect(resp.MediaProvider.Feature).
			To(ContainElement(plex.Feature{Type: plex.FeatureMatch, Key: MatchFeaturePath}))
	})

	It("serializes to JSON", func() {
		_, err := json.Marshal(resp)
		Expect(err).NotTo(HaveOccurred())
	})
})

// --- dev mode --------------------------------------------------------------

var _ = Describe("dev mode", func() {
	It("reports development identity information when dev mode is enabled", func() {
		svc := newTestService(&fakeSource{}, WithDevMode(true))
		wantIdentifier := testIdentifier + ".development"
		wantTitle := testTitle + " (Development)"

		// identity exposed by the service
		Expect(svc.Identifier()).To(Equal(wantIdentifier))
		Expect(svc.Title()).To(Equal(wantTitle))

		// identity in the Plex provider definition
		prov := svc.Provider().MediaProvider
		Expect(prov.Identifier).To(Equal(wantIdentifier))
		Expect(prov.Title).To(Equal(wantTitle))
		Expect(prov.Version).To(Equal(ProviderVersion))
		Expect(prov.Types).To(HaveLen(1))
		Expect(prov.Types[0].Type).To(Equal(plex.MetadataTypeMovie))
		Expect(prov.Types[0].Scheme).To(ContainElement(plex.Scheme{Scheme: wantIdentifier}))
	})
})

// --- base path -------------------------------------------------------------

var _ = Describe("WithBasePath", func() {
	It("normalizes the base path", func() {
		svc := newTestService(&fakeSource{}, WithBasePath("custom/"))
		Expect(svc.BasePath()).To(Equal("/custom"))
		Expect(svc.FeaturePath(MatchFeaturePath)).To(Equal("/custom" + MatchFeaturePath))
	})

	It("treats a slash as the root", func() {
		svc := newTestService(&fakeSource{}, WithBasePath("/"))
		Expect(svc.BasePath()).To(BeEmpty())
	})
})

// --- request logging -------------------------------------------------------

var _ = Describe("redactedRequestURI", func() {
	It("masks known-sensitive query parameters", func() {
		req := httptest.NewRequest(http.MethodGet, "/test/library/metadata/1?X-Plex-Token=secret&size=5", nil)
		got := redactedRequestURI(req)
		Expect(got).NotTo(ContainSubstring("secret"))
		Expect(got).To(ContainSubstring("REDACTED"))
		Expect(got).To(ContainSubstring("size=5"))
	})

	It("leaves an unremarkable URI unchanged", func() {
		req := httptest.NewRequest(http.MethodGet, "/test/library/metadata/1", nil)
		Expect(redactedRequestURI(req)).To(Equal("/test/library/metadata/1"))
	})

	It("matches sensitive parameter names case-insensitively", func() {
		req := httptest.NewRequest(http.MethodGet, "/test?Token=secret&API_KEY=also-secret&size=5", nil)
		got := redactedRequestURI(req)
		Expect(got).NotTo(ContainSubstring("secret"))
		Expect(got).NotTo(ContainSubstring("also-secret"))
		Expect(strings.Count(got, "REDACTED")).To(Equal(2))
		Expect(got).To(ContainSubstring("size=5"))
	})
})

var _ = Describe("requestLogging", func() {
	It("keeps routine requests quiet at info level", func() {
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		handler := requestLogging(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}), logger)

		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test", nil))

		Expect(buf.String()).To(BeEmpty())
	})
})

// trackingBody records Close and serves reads from an underlying reader.
type trackingBody struct {
	reader io.Reader
	closed bool
}

func (b *trackingBody) Read(p []byte) (int, error) { return b.reader.Read(p) }

func (b *trackingBody) Close() error {
	b.closed = true

	return nil
}

// errorReader always fails, simulating a body read error.
type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

var _ = Describe("logRequestBody", func() {
	var logger *slog.Logger

	BeforeEach(func() {
		logger = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})

	It("replays the body for the handler and closes the original", func() {
		body := &trackingBody{reader: strings.NewReader(`{"title":"x"}`)}
		req := httptest.NewRequest(http.MethodPost, "/test", nil)
		req.Body = body

		logRequestBody(logger, req)

		got, err := io.ReadAll(req.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(`{"title":"x"}`))
		Expect(req.Body.Close()).To(Succeed())
		Expect(body.closed).To(BeTrue())
	})

	It("restores the body even when reading fails", func() {
		readErr := errors.New("read failed")
		body := &trackingBody{reader: errorReader{err: readErr}}
		req := httptest.NewRequest(http.MethodPost, "/test", nil)
		req.Body = body

		logRequestBody(logger, req)

		Expect(req.Body).NotTo(BeNil())
		_, err := io.ReadAll(req.Body)
		Expect(err).To(MatchError(readErr))
		Expect(req.Body.Close()).To(Succeed())
		Expect(body.closed).To(BeTrue())
	})
})

// --- HTTP handler ----------------------------------------------------------

var _ = Describe("HTTP handler", func() {
	Context("with a provider and a matching scene", func() {
		var (
			handler http.Handler
			sc      scene.Scene
		)

		BeforeEach(func() {
			sc = scene.Scene{
				GUID:          "1",
				Title:         "Scene One",
				Date:          new(time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)),
				PosterURL:     mustURL("https://example/poster.jpg"),
				BackgroundURL: mustURL("https://example/bg.jpg"),
			}
			src := &fakeSource{found: true, scenes: []scene.Scene{sc}, idFound: true, byID: &sc}
			handler = NewHTTPHandler([]*Service{newTestService(src)}, nil)
		})

		It("serves the provider definition at the root", func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test/", nil))
			Expect(rec.Code).To(Equal(http.StatusOK))

			var prov plex.MediaProviderResponse
			Expect(json.Unmarshal(rec.Body.Bytes(), &prov)).To(Succeed())
			Expect(prov.MediaProvider.Identifier).To(Equal(testIdentifier))
		})

		It("accepts a manual match request", func() {
			rec := httptest.NewRecorder()
			body := `{"type":1,"title":"Scene","manual":1}`
			req := httptest.NewRequest(http.MethodPost, "/test/library/metadata/matches", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			handler.ServeHTTP(rec, req)
			Expect(rec.Code).To(Equal(http.StatusOK))

			var resp struct {
				MediaContainer plex.MediaContainer `json:"MediaContainer"`
			}
			Expect(json.Unmarshal(rec.Body.Bytes(), &resp)).To(Succeed())
			Expect(resp.MediaContainer.Size).To(Equal(1))
		})

		It("serves metadata by rating key", func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test/library/metadata/1", nil))
			Expect(rec.Code).To(Equal(http.StatusOK))
		})

		It("serves images by rating key", func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test/library/metadata/1/images", nil))
			Expect(rec.Code).To(Equal(http.StatusOK))
		})

		It("rejects malformed JSON", func() {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/test/library/metadata/matches", strings.NewReader("{nope"))
			handler.ServeHTTP(rec, req)
			Expect(rec.Code).To(Equal(http.StatusBadRequest))
		})

		It("rejects an oversized match body", func() {
			rec := httptest.NewRecorder()
			// Whitespace is valid JSON padding, so the decoder reads until the
			// byte limit instead of failing on the first invalid token.
			body := strings.Repeat(" ", maxMatchBodyBytes+1)
			req := httptest.NewRequest(http.MethodPost, "/test/library/metadata/matches", strings.NewReader(body))
			handler.ServeHTTP(rec, req)
			Expect(rec.Code).To(Equal(http.StatusRequestEntityTooLarge))
		})
	})

	Context("when the scene is missing", func() {
		It("returns 404 for metadata", func() {
			handler := NewHTTPHandler([]*Service{newTestService(&fakeSource{})}, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test/library/metadata/missing", nil))
			Expect(rec.Code).To(Equal(http.StatusNotFound))
		})

		It("does not log not-found at warn level", func() {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			handler := NewHTTPHandler([]*Service{newTestService(&fakeSource{})}, logger)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test/library/metadata/missing", nil))
			Expect(rec.Code).To(Equal(http.StatusNotFound))
			Expect(buf.String()).NotTo(ContainSubstring("level=WARN"))
		})
	})

	DescribeTable("mounts multiple providers on one listener",
		func(slug, title, guid, sceneTitle string) {
			sc := scene.Scene{GUID: guid, Title: sceneTitle}
			src := &fakeSource{
				found:   true,
				scenes:  []scene.Scene{sc},
				idFound: true,
				byID:    &sc,
			}
			svc, err := NewService(slug, title, src)
			Expect(err).NotTo(HaveOccurred())
			base := "/" + slug
			id := mustProviderIdentifier(slug, false)
			Expect(svc.BasePath()).To(Equal(base))
			handler := NewHTTPHandler([]*Service{svc}, nil)

			for _, root := range []string{base, base + "/"} {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, root, nil))
				Expect(rec.Code).To(Equal(http.StatusOK))

				var prov plex.MediaProviderResponse
				Expect(json.Unmarshal(rec.Body.Bytes(), &prov)).To(Succeed())
				Expect(prov.MediaProvider.Identifier).To(Equal(id))
				Expect(prov.MediaProvider.Title).To(Equal(title))

				for _, f := range prov.MediaProvider.Feature {
					switch f.Type {
					case plex.FeatureMetadata:
						Expect(f.Key).To(Equal(MetadataFeaturePath))
					case plex.FeatureMatch:
						Expect(f.Key).To(Equal(MatchFeaturePath))
					}
				}
			}

			// The match endpoint is mounted under this provider only.
			rec := httptest.NewRecorder()
			body := `{"type":1,"title":"x","manual":1}`
			req := httptest.NewRequest(http.MethodPost, base+MatchFeaturePath, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			handler.ServeHTTP(rec, req)
			Expect(rec.Code).To(Equal(http.StatusOK))

			var resp struct {
				MediaContainer plex.MediaContainer `json:"MediaContainer"`
			}
			Expect(json.Unmarshal(rec.Body.Bytes(), &resp)).To(Succeed())
			Expect(resp.MediaContainer.Identifier).To(Equal(id))
			Expect(resp.MediaContainer.Metadata).To(HaveLen(1))

			wantKey := MetadataKeyPrefix + "/" + guid
			Expect(resp.MediaContainer.Metadata[0].Key).To(Equal(wantKey))

			// Plex resolves the relative key against the provider root URL.
			// Metadata endpoints themselves remain mounted under the base.
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+wantKey, nil))
			Expect(rec.Code).To(Equal(http.StatusOK))
		},
		Entry("provider one", "one", "Provider One", "a", "One scene"),
		Entry("provider two", "two", "Provider Two", "b", "Two scene"),
	)
})

var _ = Describe("NewHTTPHandler with multiple providers", func() {
	It("routes each mount to its own source", func() {
		porndbScene := scene.Scene{GUID: "porndb-scene", Title: "PornDB scene"}
		onlyfansScene := scene.Scene{GUID: "onlyfans-scene", Title: "OnlyFans scene"}

		porndbService, err := NewService("porndb", "The FansForYou PornDB Provider", &fakeSource{
			found:   true,
			scenes:  []scene.Scene{porndbScene},
			idFound: true,
			byID:    &porndbScene,
		})
		Expect(err).NotTo(HaveOccurred())

		onlyfansService, err := NewService("onlyfans", "The FansForYou OnlyFans Provider", &fakeSource{
			found:   true,
			scenes:  []scene.Scene{onlyfansScene},
			idFound: true,
			byID:    &onlyfansScene,
		})
		Expect(err).NotTo(HaveOccurred())

		handler := NewHTTPHandler([]*Service{porndbService, onlyfansService}, nil)

		tests := []struct {
			base       string
			identifier string
			sc         scene.Scene
		}{
			{base: "/porndb", identifier: mustProviderIdentifier("porndb", false), sc: porndbScene},
			{base: "/onlyfans", identifier: mustProviderIdentifier("onlyfans", false), sc: onlyfansScene},
		}

		for _, tt := range tests {
			rec := httptest.NewRecorder()
			body := `{"type":1,"title":"x","manual":1}`
			req := httptest.NewRequest(http.MethodPost, tt.base+MatchFeaturePath, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			handler.ServeHTTP(rec, req)
			Expect(rec.Code).To(Equal(http.StatusOK))

			var match struct {
				MediaContainer plex.MediaContainer `json:"MediaContainer"`
			}
			Expect(json.Unmarshal(rec.Body.Bytes(), &match)).To(Succeed())
			Expect(match.MediaContainer.Identifier).To(Equal(tt.identifier))
			Expect(match.MediaContainer.Metadata).To(HaveLen(1))
			Expect(match.MediaContainer.Metadata[0].Title).To(Equal(tt.sc.Title))

			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.base+MetadataKeyPrefix+"/"+tt.sc.GUID, nil))
			Expect(rec.Code).To(Equal(http.StatusOK))

			var metadata struct {
				MediaContainer plex.MediaContainer `json:"MediaContainer"`
			}
			Expect(json.Unmarshal(rec.Body.Bytes(), &metadata)).To(Succeed())
			Expect(metadata.MediaContainer.Identifier).To(Equal(tt.identifier))
			Expect(metadata.MediaContainer.Metadata).To(HaveLen(1))
			Expect(metadata.MediaContainer.Metadata[0].Title).To(Equal(tt.sc.Title))
		}
	})
})

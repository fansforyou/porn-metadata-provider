package pmvhaven

import (
	"context"
	"embed"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// Additional example API responses can be dropped into testdata/ and loaded by
// filename with exampleResponse.
//
//go:embed testdata/*.json
var exampleResponses embed.FS

type recordingPerformerResolver struct {
	calls     int
	received  openapi.PerformerResource
	performer scene.Performer
	ok        bool
}

func (r *recordingPerformerResolver) ResolvePerformer(_ context.Context, p openapi.PerformerResource) (scene.Performer, bool, error) {
	r.calls++
	r.received = p

	return r.performer, r.ok, nil
}

var _ porndb.PerformerResolver = (*recordingPerformerResolver)(nil)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func exampleResponse(name string) string {
	GinkgoHelper()

	data, err := exampleResponses.ReadFile("testdata/" + name)
	Expect(err).NotTo(HaveOccurred())

	return string(data)
}

type recordedRequest struct {
	path  string
	query url.Values
}

func newTestServer(handler http.HandlerFunc) string {
	GinkgoHelper()

	srv := httptest.NewServer(handler)
	DeferCleanup(srv.Close)

	return srv.URL
}

func newTestSource(baseURL string, performerResolvers ...porndb.PerformerResolver) *Source {
	GinkgoHelper()

	src, err := NewSource(testLogger(), baseURL, http.DefaultClient, time.Second, performerResolvers...)
	Expect(err).NotTo(HaveOccurred())

	return src
}

func newResponseSource(matchPath func(string) bool, responseJSON string, performerResolvers ...porndb.PerformerResolver) (*Source, *recordedRequest) {
	GinkgoHelper()

	got := &recordedRequest{}
	baseURL := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if !matchPath(r.URL.Path) {
			http.NotFound(w, r)

			return
		}
		got.path = r.URL.Path
		got.query = r.URL.Query()
		if responseJSON == "" {
			http.NotFound(w, r)

			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(responseJSON))
	})

	return newTestSource(baseURL, performerResolvers...), got
}

// newSearchSource serves responseJSON from the search endpoint and records the
// request made by the source.
func newSearchSource(responseJSON string, performerResolvers ...porndb.PerformerResolver) (*Source, *recordedRequest) {
	GinkgoHelper()

	return newResponseSource(func(path string) bool { return path == APIPath+"/search" }, responseJSON, performerResolvers...)
}

// newSceneByIDSource serves responseJSON from the by-ID endpoint and records the
// request made by the source. An empty responseJSON produces a 404.
func newSceneByIDSource(responseJSON string, performerResolvers ...porndb.PerformerResolver) (*Source, *recordedRequest) {
	GinkgoHelper()

	return newResponseSource(func(path string) bool {
		return strings.HasPrefix(path, APIPath+"/") && path != APIPath+"/search"
	}, responseJSON, performerResolvers...)
}

func expectMappedScene(sc scene.Scene) {
	GinkgoHelper()

	Expect(sc.GUID).To(Equal("668fd90390c393c83960a0ae"))
	Expect(sc.Title).To(Equal("A PMV"))
	Expect(sc.Description).To(HaveValue(Equal("desc")))
	Expect(sc.Duration).To(HaveValue(Equal(2346 * time.Second)))
	Expect(sc.Date).To(HaveValue(BeTemporally("==", time.Date(2024, 7, 11, 13, 7, 15, 0, time.UTC))))
	Expect(sc.Site).NotTo(BeNil())
	Expect(sc.Site.Name).To(Equal("Creator"))
	Expect(sc.Directors).To(HaveLen(1))
	Expect(sc.Directors[0].Name).To(Equal("Creator"))
	Expect(sc.Directors[0].FaceURL).NotTo(BeNil())
	Expect(sc.Directors[0].FaceURL.String()).To(Equal("https://example.test/avatar.webp"))
	Expect(sc.Tags).To(Equal([]string{"Binaural", "Story", "PMV"}))
	Expect(sc.Performers).To(HaveLen(1))
	Expect(sc.Performers[0].Name).To(Equal("Performer"))
	Expect(sc.PosterURL).NotTo(BeNil())
	Expect(sc.PosterURL.String()).To(Equal("https://example.test/thumb.webp"))
	Expect(sc.ExternalGUID).To(HaveValue(Equal("pmvhaven://video/668fd90390c393c83960a0ae")))
}

var _ = Describe("PMVHaven Source", func() {
	Describe("SearchScenes", func() {
		It("queries the search endpoint and maps a full scene response", func() {
			src, got := newSearchSource(exampleResponse("search_scenes.json"))

			res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{
				Title:    "A PMV",
				Filename: "/PMVs/A PMV.mp4",
				Limit:    20,
				Page:     1,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(got.path).To(Equal(APIPath + "/search"))
			Expect(got.query.Get("q")).To(Equal("A PMV"))
			Expect(got.query.Get("limit")).To(Equal("20"))
			Expect(got.query.Get("page")).To(Equal("1"))
			Expect(res.Scenes).To(HaveLen(1))
			Expect(res.Total).To(Equal(33))
			expectMappedScene(res.Scenes[0])
		})

		It("resolves performers with the PornDB performer resolver", func() {
			faceURL, err := url.Parse("https://example.test/performer-face.jpg")
			Expect(err).NotTo(HaveOccurred())
			resolver := &recordingPerformerResolver{
				performer: scene.Performer{Name: "Canonical Performer", FaceURL: faceURL},
				ok:        true,
			}
			src, _ := newSearchSource(exampleResponse("search_performer_resolution.json"), resolver)

			res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{
				Title:    "A PMV",
				Filename: "/PMVs/A PMV.mp4",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(res.Scenes).To(HaveLen(1))
			Expect(res.Scenes[0].Performers).To(HaveLen(1))

			performer := res.Scenes[0].Performers[0]
			Expect(performer.Name).To(Equal("Canonical Performer"))
			Expect(performer.FaceURL).NotTo(BeNil())
			Expect(performer.FaceURL.String()).To(Equal(faceURL.String()))
			Expect(resolver.calls).To(Equal(1))
			name, ok := resolver.received.Name.Get()
			Expect(ok).To(BeTrue())
			Expect(name).To(Equal("Performer Name"))
			slug, ok := resolver.received.Slug.Get()
			Expect(ok).To(BeTrue())
			Expect(slug).To(Equal("performer-name"))
		})
	})

	Describe("GetSceneByID", func() {
		It("fetches and maps a scene by ID", func() {
			const id = "668fd90390c393c83960a0ae"
			src, got := newSceneByIDSource(exampleResponse("get_scene_by_id.json"))

			sc, found, err := src.GetSceneByID(context.Background(), id)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(got.path).To(Equal(APIPath + "/" + id))
			expectMappedScene(sc)
		})

		It("returns not found when the API responds 404", func() {
			src, _ := newSceneByIDSource("")

			_, found, err := src.GetSceneByID(context.Background(), "668fd90390c393c83960a0ae")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})

		It("rejects invalid IDs", func() {
			src := newTestSource(DefaultBaseURL)

			_, found, err := src.GetSceneByID(context.Background(), "not-an-id")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})

		When("the uploader is PMVArchive", func() {
			It("prefers creators over uploader as directors", func() {
				const id = "68e59d0bcdaea8d82ecae49f"
				src, got := newSceneByIDSource(exampleResponse("get_scene_by_id_pmvarchive.json"))

				sc, found, err := src.GetSceneByID(context.Background(), id)
				Expect(err).NotTo(HaveOccurred())
				Expect(found).To(BeTrue())
				Expect(got.path).To(Equal(APIPath + "/" + id))
				Expect(sc.Directors).To(HaveLen(2))
				Expect(sc.Directors[0].Name).To(Equal("Creator 1"))
				Expect(sc.Directors[1].Name).To(Equal("Creator 2"))
			})
		})
	})
})

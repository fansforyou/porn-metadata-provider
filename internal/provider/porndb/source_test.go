package porndb

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func newMockPornDB(handler http.HandlerFunc) *Source {
	GinkgoHelper()

	return newMockPornDBWithLogger(testLogger(), handler)
}

func newMockPornDBWithLogger(logger *slog.Logger, handler http.HandlerFunc) *Source {
	GinkgoHelper()
	srv := httptest.NewServer(handler)
	DeferCleanup(srv.Close)

	oapiClient, err := buildOAPIClient(srv)
	Expect(err).ToNot(HaveOccurred())

	performerLookup := NewOpenAPIPerformerLookup(oapiClient, slog.Default())
	performerResolver := NewPornDBPerformerResolver(slog.Default(), performerLookup)

	return NewSource(logger, oapiClient, performerResolver)
}

func buildOAPIClient(srv *httptest.Server) (Client, error) {
	GinkgoHelper()

	return BuildOAPIClient(http.DefaultClient, 5*time.Second, srv.URL, "test-token")
}

var _ = Describe("Source", func() {
	Describe("CanMatch", func() {
		It("is a catch-all for ordinary scenes", func() {
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {})
			Expect(src.CanMatch(scene.SearchQuery{Title: "Some Movie"})).To(BeTrue())
		})

		It("opts out of OnlyFans files", func() {
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {})
			Expect(src.CanMatch(scene.SearchQuery{Filename: "/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Title.mp4"})).To(BeFalse())
		})

		It("opts out of PMV folder files", func() {
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {})
			Expect(src.CanMatch(scene.SearchQuery{Filename: "/media/PMVs/Artist/Scene.mp4"})).To(BeFalse())
		})
	})

	Describe("SearchScenes", func() {
		It("does not query PornDB for files a specific source owns", func() {
			requests := 0
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				requests++
				_, _ = w.Write([]byte(`{"data": [], "meta": {"total": 0}}`))
			})

			_, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{
				Title:    "Dirty Talk and POV",
				Filename: "/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(requests).To(Equal(0))
		})

		It("caps per_page and forwards the page", func() {
			var gotPerPage, gotPage string
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				gotPerPage = r.URL.Query().Get("per_page")
				gotPage = r.URL.Query().Get("page")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data": [], "meta": {"total": 0}}`))
			})

			_, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x", Limit: 1000, Page: 7})
			Expect(err).NotTo(HaveOccurred())
			Expect(gotPerPage).To(Equal("25"))
			Expect(gotPage).To(Equal("7"))
		})

		It("maps a full scene response", func() {
			var gotAuth, gotQ, gotPath string
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				gotQ = r.URL.Query().Get("q")
				gotPath = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"data": [{
						"id": "d284e2a0-789d-4e6c-beb9-6e61c24e8b84",
						"_id": 30668,
						"title": "Smokin Hot Brunette",
						"type": "Scene",
						"slug": "smokin-hot-brunette",
						"external_id": "30668",
						"description": "a scene",
						"rating": 4.5,
						"site_id": 1,
						"date": "2021-11-15",
						"duration": 1000,
						"image": "https://img/x.jpg",
						"poster_image": "https://img/poster.jpg",
						"background": {"full": "https://img/bg.jpg"},
						"performers": [{"id": "p1", "name": "Silvia Saige", "thumbnail": "https://img/p.jpg"}],
						"tags": [{"id": 1, "name": "Brunette"}],
						"site": {"id": 1, "name": "Naughty Office", "short_name": "no", "url": "https://naughtyamerica.com"}
					}],
					"meta": {"total": 1, "per_page": 20, "current_page": 1, "last": 1}
				}`))
			})

			res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "silvia", Limit: 5})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(gotPath).To(Equal("/scenes"))
			Expect(gotAuth).To(Equal("Bearer test-token"))
			Expect(gotQ).To(Equal("silvia"))
			Expect(res.Scenes).To(HaveLen(1))

			sc := res.Scenes[0]
			Expect(sc.GUID).To(Equal("d284e2a0-789d-4e6c-beb9-6e61c24e8b84"))
			Expect(sc.Title).To(Equal("Smokin Hot Brunette"))
			Expect(sc.Date).NotTo(BeNil())
			Expect(sc.Date.Equal(time.Date(2021, 11, 15, 0, 0, 0, 0, time.UTC))).To(BeTrue())
			Expect(sc.Duration).NotTo(BeNil())
			Expect(*sc.Duration).To(Equal(1000 * time.Second))
			Expect(sc.PosterURL).NotTo(BeNil())
			Expect(sc.PosterURL.String()).To(Equal("https://img/poster.jpg"))
			Expect(sc.BackgroundURL).NotTo(BeNil())
			Expect(sc.BackgroundURL.String()).To(Equal("https://img/bg.jpg"))
			Expect(sc.Site).NotTo(BeNil())
			Expect(sc.Site.Name).To(Equal("Naughty Office"))
			Expect(sc.Performers).To(HaveLen(1))
			Expect(sc.Performers[0].Name).To(Equal("Silvia Saige"))
			Expect(sc.Performers[0].ThumbnailURL).NotTo(BeNil())
			Expect(sc.Performers[0].ThumbnailURL.String()).To(Equal("https://img/p.jpg"))
			Expect(sc.Tags).To(Equal([]string{"Brunette"}))
			Expect(res.Total).To(Equal(1))
		})

		It("accepts null optional fields and null site relationships", func() {
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"data": [{
						"id": "d284e2a0-789d-4e6c-beb9-6e61c24e8b84",
						"title": "The Art of Threesome",
						"duration": null,
						"trailer": null,
						"format": null,
						"sku": null,
						"links": [],
						"site": {
							"name": "Club Sweethearts",
							"network": null,
							"parent": null
						}
					}],
					"meta": {"total": 1}
				}`))
			})

			res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "club sweethearts"})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(res.Scenes).To(HaveLen(1))
			Expect(res.Scenes[0].Duration).To(BeNil())
			Expect(res.Scenes[0].Site).NotTo(BeNil())
			Expect(res.Scenes[0].Site.Name).To(Equal("Club Sweethearts"))
		})

		It("reports not-found for an empty result", func() {
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data": [], "meta": {"total": 0}}`))
			})

			_, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "nope"})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})

		It("preserves the known total for an empty page", func() {
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data": [], "meta": {"total": 123}}`))
			})

			res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "deep", Page: 9})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(res.Scenes).To(BeEmpty())
			Expect(res.Total).To(Equal(123))
		})

		It("drops scenes without an id and logs at info level", func() {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
			src := newMockPornDBWithLogger(logger, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				// first scene has no id -> dropped; second has id -> kept
				_, _ = w.Write([]byte(`{"data":[
					{"title":"No ID scene","external_id":"999"},
					{"id":"keep-1","title":"Has ID"}
				],"meta":{"total":2}}`))
			})

			res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(res.Scenes).To(HaveLen(1))
			Expect(res.Scenes[0].GUID).To(Equal("keep-1"))

			out := buf.String()
			Expect(out).To(ContainSubstring("dropping scene with missing id"))
			Expect(out).To(ContainSubstring("level=INFO"))
			Expect(out).To(ContainSubstring("No ID scene"))
		})
	})

	Describe("GetSceneByID", func() {
		It("returns the scene", func() {
			var gotPath string
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data": {"id": "abc-123", "title": "T"}}`))
			})

			sc, found, err := src.GetSceneByID(context.Background(), "abc-123")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(gotPath).To(Equal("/scenes/abc-123"))
			Expect(sc.GUID).To(Equal("abc-123"))
		})

		It("reports not-found for a JSON 404", func() {
			src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message": "Not found"}`))
			})

			_, found, err := src.GetSceneByID(context.Background(), "nope")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})

		It("reports not-found for a text/plain 404", func() {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("not found"))
			}))
			DeferCleanup(srv.Close)

			oapiClient, err := buildOAPIClient(srv)
			Expect(err).ToNot(HaveOccurred())

			performerLookup := NewOpenAPIPerformerLookup(oapiClient, slog.Default())
			performerResolver := NewPornDBPerformerResolver(slog.Default(), performerLookup)

			src := NewSource(testLogger(), oapiClient, performerResolver)

			_, found, err := src.GetSceneByID(context.Background(), "nope")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})

		It("applies 404 normalization to a supplied client", func() {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("not found"))
			}))
			DeferCleanup(srv.Close)

			oapiClient, err := buildOAPIClient(srv)
			Expect(err).ToNot(HaveOccurred())

			performerLookup := NewOpenAPIPerformerLookup(oapiClient, slog.Default())
			performerResolver := NewPornDBPerformerResolver(slog.Default(), performerLookup)

			src := NewSource(testLogger(), oapiClient, performerResolver)

			_, found, err := src.GetSceneByID(context.Background(), "nope")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})

		It("reports not-found and logs when the scene has no id", func() {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
			src := newMockPornDBWithLogger(logger, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"title":"No id here"}}`))
			})

			_, found, err := src.GetSceneByID(context.Background(), "abc-123")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(buf.String()).To(ContainSubstring("dropping scene with missing id"))
		})
	})
})

// --- performer picture fallback -------------------------------------------

// pathRecorder records request paths for assertions (safe for concurrent use).
type pathRecorder struct {
	mu    sync.Mutex
	paths []string
}

func (r *pathRecorder) add(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, p)
}

func (r *pathRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.paths))
	copy(out, r.paths)

	return out
}

func (r *pathRecorder) countPrefix(prefix string) int {
	n := 0
	for _, p := range r.snapshot() {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}

	return n
}

// sceneWithPerformerJSON returns a minimal scene response wrapping the given
// performer JSON.
func sceneWithPerformerJSON(performer string) string {
	return `{"data":[{"id":"scene-1","title":"T","performers":[` + performer + `]}],"meta":{"total":1}}`
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

var _ = Describe("performer picture fallback", func() {
	const scenePerformerNoPicture = `{"id":"p1","name":"Silvia Saige","face":null,"image":null,"thumbnail":null}`

	It("performs a performer lookup to backfill picture details when scene data has none", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			switch r.URL.Path {
			case "/scenes":
				writeJSON(w, sceneWithPerformerJSON(scenePerformerNoPicture))
			case "/performers/p1":
				writeJSON(w, `{"data":{"id":"p1","name":"Silvia Saige","face":"https://img/face.jpg","image":"https://img/image.jpg","thumbnail":"https://img/thumb.jpg","posters":[{"url":"https://img/poster.jpg"}]}}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(res.Scenes).To(HaveLen(1))
		Expect(res.Scenes[0].Performers).To(HaveLen(1))

		perf := res.Scenes[0].Performers[0]
		Expect(perf.Name).To(Equal("Silvia Saige"))
		Expect(perf.FaceURL).NotTo(BeNil())
		Expect(perf.FaceURL.String()).To(Equal("https://img/face.jpg"))
		Expect(perf.ImageURL).NotTo(BeNil())
		Expect(perf.ImageURL.String()).To(Equal("https://img/image.jpg"))
		Expect(perf.ThumbnailURL).NotTo(BeNil())
		Expect(perf.ThumbnailURL.String()).To(Equal("https://img/thumb.jpg"))

		Expect(rec.countPrefix("/performers/")).To(Equal(1))
		Expect(rec.snapshot()).To(ContainElement("/performers/p1"))
	})

	It("falls back to a poster from the performer lookup when no explicit image is set", func() {
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/scenes":
				writeJSON(w, sceneWithPerformerJSON(scenePerformerNoPicture))
			case "/performers/p1":
				writeJSON(w, `{"data":{"id":"p1","name":"Silvia Saige","posters":[{"url":"https://img/poster1.jpg"},{"url":"https://img/poster2.jpg"}]}}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		perf := res.Scenes[0].Performers[0]
		Expect(perf.ImageURL).NotTo(BeNil())
		Expect(perf.ImageURL.String()).To(Equal("https://img/poster1.jpg"))
	})

	It("uses the performer slug when no id is present", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			switch r.URL.Path {
			case "/scenes":
				writeJSON(w, sceneWithPerformerJSON(`{"slug":"silvia-saige","name":"Silvia Saige"}`))
			case "/performers/silvia-saige":
				writeJSON(w, `{"data":{"slug":"silvia-saige","name":"Silvia Saige","face":"https://img/face.jpg"}}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.Scenes[0].Performers[0].FaceURL.String()).To(Equal("https://img/face.jpg"))
		Expect(rec.snapshot()).To(ContainElement("/performers/silvia-saige"))
	})

	It("retries performer picture lookup by slug when name-based lookup cannot provide a picture", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			switch r.URL.Path {
			case "/scenes":
				writeJSON(w, sceneWithPerformerJSON(`{"id":"p1","slug":"red-fox","name":"Michelle","face":null,"image":null,"thumbnail":null}`))
			case "/performers/p1":
				w.WriteHeader(http.StatusNotFound)
			case "/performers/red-fox":
				writeJSON(w, `{"data":{"id":"p-red-fox","slug":"red-fox","name":"Red Fox","face":"https://img/red-fox-face.jpg","thumbnail":"https://img/red-fox-thumb.jpg"}}`)
			case "/performers":
				writeJSON(w, `{"data":[]}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.Scenes).To(HaveLen(1))
		Expect(res.Scenes[0].Performers).To(HaveLen(1))

		perf := res.Scenes[0].Performers[0]
		Expect(perf.Name).To(Equal("Michelle"))
		Expect(perf.FaceURL).NotTo(BeNil())
		Expect(perf.FaceURL.String()).To(Equal("https://img/red-fox-face.jpg"))
		Expect(perf.ThumbnailURL).NotTo(BeNil())
		Expect(perf.ThumbnailURL.String()).To(Equal("https://img/red-fox-thumb.jpg"))

		Expect(rec.snapshot()).To(ContainElement("/performers/p1"))
		Expect(rec.snapshot()).To(ContainElement("/performers/red-fox"))
	})

	It("does not retry by slug when the slug matches the performer name", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			switch r.URL.Path {
			case "/scenes":
				writeJSON(w, sceneWithPerformerJSON(`{"id":"p1","slug":"Michelle","name":"Michelle","face":null,"image":null,"thumbnail":null}`))
			case "/performers/p1", "/performers/Michelle":
				w.WriteHeader(http.StatusNotFound)
			case "/performers":
				writeJSON(w, `{"data":[]}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.Scenes[0].Performers).To(HaveLen(1))
		Expect(res.Scenes[0].Performers[0].FaceURL).To(BeNil())
		Expect(res.Scenes[0].Performers[0].ImageURL).To(BeNil())
		Expect(res.Scenes[0].Performers[0].ThumbnailURL).To(BeNil())
		// id and slug are tried as normal identifier candidates; no extra slug-only retry.
		Expect(rec.countPrefix("/performers/p1")).To(Equal(1))
		Expect(rec.countPrefix("/performers/Michelle")).To(Equal(1))
	})

	It("does not perform a lookup when the scene already has a usable picture", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			if r.URL.Path == "/scenes" {
				writeJSON(w, sceneWithPerformerJSON(`{"id":"p1","name":"Silvia Saige","thumbnail":"https://img/p.jpg"}`))

				return
			}
			w.WriteHeader(http.StatusNotFound)
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.Scenes[0].Performers[0].ThumbnailURL.String()).To(Equal("https://img/p.jpg"))
		Expect(rec.countPrefix("/performers/")).To(Equal(0))
	})

	It("does not perform a lookup when the scene has an embedded poster", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			if r.URL.Path == "/scenes" {
				writeJSON(w, sceneWithPerformerJSON(`{"id":"p1","name":"Silvia Saige","posters":[{"url":"https://img/embedded-poster.jpg"}]}`))

				return
			}
			w.WriteHeader(http.StatusNotFound)
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		perf := res.Scenes[0].Performers[0]
		Expect(perf.ImageURL).NotTo(BeNil())
		Expect(perf.ImageURL.String()).To(Equal("https://img/embedded-poster.jpg"))
		Expect(rec.countPrefix("/performers/")).To(Equal(0))
	})

	It("does not perform a lookup when the performer has no id or slug", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			if r.URL.Path == "/scenes" {
				writeJSON(w, sceneWithPerformerJSON(`{"name":"Silvia Saige"}`))

				return
			}
			w.WriteHeader(http.StatusNotFound)
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		perf := res.Scenes[0].Performers[0]
		Expect(perf.Name).To(Equal("Silvia Saige"))
		Expect(perf.FaceURL).To(BeNil())
		Expect(perf.ImageURL).To(BeNil())
		Expect(perf.ThumbnailURL).To(BeNil())
		Expect(rec.countPrefix("/performers/")).To(Equal(0))
	})

	It("keeps the performer without a picture when the lookup errors", func() {
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/scenes" {
				writeJSON(w, sceneWithPerformerJSON(scenePerformerNoPicture))

				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		perf := res.Scenes[0].Performers[0]
		Expect(perf.Name).To(Equal("Silvia Saige"))
		Expect(perf.FaceURL).To(BeNil())
		Expect(perf.ImageURL).To(BeNil())
		Expect(perf.ThumbnailURL).To(BeNil())
	})

	It("keeps the performer without a picture when the lookup finds nothing", func() {
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/scenes" {
				writeJSON(w, sceneWithPerformerJSON(scenePerformerNoPicture))

				return
			}
			w.WriteHeader(http.StatusNotFound)
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		perf := res.Scenes[0].Performers[0]
		Expect(perf.Name).To(Equal("Silvia Saige"))
		Expect(perf.FaceURL).To(BeNil())
	})

	It("does not perform a lookup for a performer that would be dropped for having no name", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			if r.URL.Path == "/scenes" {
				writeJSON(w, sceneWithPerformerJSON(`{"id":"p1","face":"https://img/face.jpg"}`))

				return
			}
			w.WriteHeader(http.StatusNotFound)
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.Scenes[0].Performers).To(BeEmpty())
		Expect(rec.countPrefix("/performers/")).To(Equal(0))
	})

	It("recovers from a panic in one performer's mapping and drops only that performer", func() {
		// nil client makes GetPerformer panic inside the concurrent mapping;
		// the recovered panic must not crash the test, and the panicking
		// performer is dropped while siblings are kept.
		performerLookup := NewOpenAPIPerformerLookup(nil, slog.Default())
		performerResolver := NewPornDBPerformerResolver(slog.Default(), performerLookup)

		src := NewSource(testLogger(), nil, performerResolver)

		in := []openapi.PerformerResource{
			{Name: openapi.NewOptString("Bad Performer"), ID: openapi.NewOptString("bad")},                        // triggers panic in lookup
			{Name: openapi.NewOptString("Good Performer"), Face: openapi.NewOptNilString("https://img/face.jpg")}, // no lookup, no panic
		}

		out := src.mapPerformers(context.Background(), in)
		Expect(out).To(HaveLen(1))
		Expect(out[0].Name).To(Equal("Good Performer"))
		Expect(out[0].FaceURL.String()).To(Equal("https://img/face.jpg"))
	})

	It("retries with a scene slug stripped of its numeric prefix when ids do not resolve", func() {
		var rec pathRecorder
		src := newMockPornDB(func(w http.ResponseWriter, r *http.Request) {
			rec.add(r.URL.Path)
			switch r.URL.Path {
			case "/scenes":
				writeJSON(w, sceneWithPerformerJSON(`{"id":"scene-performer-uuid","slug":"3374-tommy-pistol","name":"Tommy Pistol","_id":1564189}`))
			case "/performers/tommy-pistol":
				writeJSON(w, `{"data":{"id":"2091d75d-6cdb-4699-84c2-8733b50a11ae","slug":"tommy-pistol","name":"Tommy Pistol","face":"https://img/face.jpg","image":"https://img/image.jpg","thumbnail":"https://img/thumb.jpg"}}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		res, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
		Expect(err).NotTo(HaveOccurred())
		perf := res.Scenes[0].Performers[0]
		Expect(perf.FaceURL.String()).To(Equal("https://img/face.jpg"))
		Expect(perf.ImageURL.String()).To(Equal("https://img/image.jpg"))
		Expect(perf.ThumbnailURL.String()).To(Equal("https://img/thumb.jpg"))

		paths := rec.snapshot()
		Expect(paths).To(ContainElement("/performers/tommy-pistol"))
		Expect(paths).To(ContainElement("/performers/3374-tommy-pistol")) // tried first, 404
	})
})

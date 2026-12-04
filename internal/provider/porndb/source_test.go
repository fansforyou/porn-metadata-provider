package porndb

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

const httpTimeout = 5 * time.Second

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

	return NewSource(logger, oapiClient)
}

func buildOAPIClient(srv *httptest.Server) (*openapi.Client, error) {
	GinkgoHelper()

	return BuildOAPIClient(http.DefaultClient, 5*time.Second, srv.URL, "test-token")
}

var _ = Describe("Source", func() {
	Describe("SearchScenes", func() {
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

			src := NewSource(testLogger(), oapiClient)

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

			src := NewSource(testLogger(), oapiClient)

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

	Describe("identity", func() {
		It("names itself and uses the Plex provider identifier", func() {
			oapiClient, err := BuildOAPIClient(http.DefaultClient, httpTimeout, "https://api.theporndb.net", "test-token")
			Expect(err).ToNot(HaveOccurred())

			src := NewSource(testLogger(), oapiClient)

			Expect(src.Name()).To(Equal("porndb"))
			Expect(src.Identifier()).To(Equal(provider.ProviderIdentifier("porndb")))
			Expect(src.Title()).NotTo(BeEmpty())
		})
	})
})

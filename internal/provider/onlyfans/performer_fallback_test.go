package onlyfans

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	porndbopenapi "github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
	pmpurl "github.com/fansforyou/porn-metadata-provider/internal/url"
)

type fakePerformerResolver struct {
	calls     []porndbopenapi.PerformerResource
	performer scene.Performer
	ok        bool
	err       error
}

func (f *fakePerformerResolver) ResolvePerformer(_ context.Context, p porndbopenapi.PerformerResource) (scene.Performer, bool, error) {
	f.calls = append(f.calls, p)

	return f.performer, f.ok, f.err
}

func fallbackTestSource(resolver *fakePerformerResolver) *Source {
	src, err := NewSource(testLogger(), "", "", "", http.DefaultClient, time.Second, resolver)
	Expect(err).NotTo(HaveOccurred())

	return src
}

func porndbPictureResolver() *fakePerformerResolver {
	return &fakePerformerResolver{
		performer: scene.Performer{
			Name:         "PornDB Name",
			ImageURL:     pmpurl.URLPtr("https://porndb.example/image.jpg"),
			ThumbnailURL: pmpurl.URLPtr("https://porndb.example/thumbnail.jpg"),
			FaceURL:      pmpurl.URLPtr("https://porndb.example/face.jpg"),
		},
		ok: true,
	}
}

var _ = Describe("OnlyFans PornDB performer picture fallback", func() {
	It("backfills missing pictures without replacing OnlyFans performer data", func() {
		resolver := porndbPictureResolver()
		src := fallbackTestSource(resolver)

		sc := src.withPerformerPictureFallback(context.Background(), scene.Scene{
			Performers: []scene.Performer{{Name: "Kristen Scott"}},
		})

		Expect(resolver.calls).To(HaveLen(1))
		Expect(resolver.calls[0].Name.Value).To(Equal("Kristen Scott"))
		Expect(resolver.calls[0].FullName.Value).To(Equal("Kristen Scott"))
		Expect(resolver.calls[0].Slug.Value).To(Equal("kristen-scott"))
		Expect(sc.Performers[0].Name).To(Equal("Kristen Scott"))
		Expect(sc.Performers[0].ImageURL.String()).To(Equal("https://porndb.example/image.jpg"))
		Expect(sc.Performers[0].ThumbnailURL.String()).To(Equal("https://porndb.example/thumbnail.jpg"))
		Expect(sc.Performers[0].FaceURL.String()).To(Equal("https://porndb.example/face.jpg"))
	})

	It("does not query PornDB when OnlyFans already has a picture", func() {
		resolver := porndbPictureResolver()
		src := fallbackTestSource(resolver)
		existing := pmpurl.URLPtr("https://onlyfans.example/avatar.jpg")

		sc := src.withPerformerPictureFallback(context.Background(), scene.Scene{
			Performers: []scene.Performer{{Name: "Petittits", ImageURL: existing}},
		})

		Expect(resolver.calls).To(BeEmpty())
		Expect(sc.Performers[0].ImageURL).To(Equal(existing))
	})

	It("falls back when OnlyFans profile lookup fails", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/users/Petittits" {
				w.WriteHeader(http.StatusPaymentRequired)

				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		resolver := porndbPictureResolver()
		src, err := NewSource(testLogger(), srv.URL, "secret", "", http.DefaultClient, time.Second, resolver)
		Expect(err).NotTo(HaveOccurred())

		res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/pmvs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"))
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(resolver.calls).To(HaveLen(1))
		Expect(resolver.calls[0].Name.Value).To(Equal("Petittits"))
		Expect(res.Scenes[0].Performers[0].ImageURL.String()).To(Equal("https://porndb.example/image.jpg"))
	})

	It("uses embedded OnlyFans author picture before PornDB", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/users/Petittits":
				w.WriteHeader(http.StatusPaymentRequired)
			case "/api/acct_1/posts/268440502":
				_, _ = w.Write([]byte(`{
					"statusCode": 200,
					"data": {
						"id": 268440502,
						"author": {
							"name": "Thestartofus",
							"username": "Petittits",
							"avatar": "https://onlyfans.example/author.jpg",
							"avatarThumbs": {"c50": "https://onlyfans.example/c50.jpg", "c144": "https://onlyfans.example/c144.jpg"}
						},
						"postedAt": "2022-02-10T12:00:00+00:00",
						"text": "Dirty Talk and POV"
					}
				}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		resolver := porndbPictureResolver()
		src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second, resolver)
		Expect(err).NotTo(HaveOccurred())

		res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/pmvs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"))
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(resolver.calls).To(BeEmpty())

		performer := res.Scenes[0].Performers[0]
		Expect(performer.Name).To(Equal("Thestartofus"))
		Expect(performer.ImageURL.String()).To(Equal("https://onlyfans.example/author.jpg"))
		Expect(performer.ThumbnailURL.String()).To(Equal("https://onlyfans.example/c144.jpg"))
		Expect(performer.FaceURL.String()).To(Equal("https://onlyfans.example/c50.jpg"))
	})

	It("keeps OnlyFans data when PornDB has no match", func() {
		resolver := &fakePerformerResolver{ok: false}
		src := fallbackTestSource(resolver)

		sc := src.withPerformerPictureFallback(context.Background(), scene.Scene{
			Performers: []scene.Performer{{Name: "Petittits"}},
		})

		Expect(resolver.calls).To(HaveLen(1))
		Expect(sc.Performers[0].Name).To(Equal("Petittits"))
		Expect(sc.Performers[0].ImageURL).To(BeNil())
		Expect(sc.Performers[0].ThumbnailURL).To(BeNil())
		Expect(sc.Performers[0].FaceURL).To(BeNil())
	})

	It("keeps OnlyFans data when PornDB lookup fails", func() {
		resolver := &fakePerformerResolver{err: errors.New("PornDB unavailable")}
		src := fallbackTestSource(resolver)

		sc := src.withPerformerPictureFallback(context.Background(), scene.Scene{
			Performers: []scene.Performer{{Name: "Petittits"}},
		})

		Expect(resolver.calls).To(HaveLen(1))
		Expect(sc.Performers[0].Name).To(Equal("Petittits"))
		Expect(sc.Performers[0].ImageURL).To(BeNil())
	})

	It("retries pictureless cached scenes without replacing cached metadata", func() {
		resolver := &fakePerformerResolver{
			performer: scene.Performer{ImageURL: pmpurl.URLPtr("https://porndb.example/image.jpg")},
			ok:        true,
		}
		src := fallbackTestSource(resolver)

		const id = "Petittits-268440502-d20220210"
		src.cache.Store(id, scene.Scene{
			GUID:       id,
			Title:      "Cached title",
			Performers: []scene.Performer{{Name: "Petittits"}},
		})

		sc, found, err := src.GetSceneByID(context.Background(), id)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(sc.Title).To(Equal("Cached title"))
		Expect(sc.Performers[0].ImageURL.String()).To(Equal("https://porndb.example/image.jpg"))
		Expect(resolver.calls).To(HaveLen(1))
	})
})

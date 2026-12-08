package onlyfans

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

var _ = Describe("OnlyFans Source", func() {
	It("parses OnlyFans filenames", func() {
		name := parseOnlyFansName("/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4")
		Expect(name.accountID).To(Equal("Petittits"))
		Expect(name.date).To(Equal("2022-02-10"))
		Expect(name.postID).To(Equal("268440502"))
		Expect(name.title).To(Equal("Dirty Talk and POV"))
	})

	It("synthesizes hidden posts with public creator data", func() {
		var gotAPIKey, gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAPIKey = r.Header.Get(APIKeyHeader)
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/users/Petittits" {
				_, _ = w.Write([]byte(`{
					"statusCode": 200,
					"message": "Success",
					"data": {
						"id": 123,
						"name": "Petittits",
						"username": "Petittits",
						"displayName": "Petittits",
						"avatar": "https://cdn.example/face.jpg",
						"avatarThumbs": {"c50": "https://cdn.example/c50.jpg", "c144": "https://cdn.example/c144.jpg"},
						"isVerified": true,
						"isPerformer": true,
						"isRealPerformer": true
					}
				}`))

				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		src, err := NewSource(testLogger(), srv.URL, "secret", "", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())

		res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/pmvs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"))
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(gotAPIKey).To(Equal("secret"))
		Expect(gotPath).To(Equal("/api/users/Petittits"))
		Expect(res.Scenes).To(HaveLen(1))

		sc := res.Scenes[0]
		Expect(sc.GUID).To(Equal("Petittits-268440502-d20220210"))
		Expect(sc.Title).To(Equal("Dirty Talk and POV"))
		Expect(sc.Date).NotTo(BeNil())
		Expect(sc.Date.Equal(time.Date(2022, 2, 10, 0, 0, 0, 0, time.UTC))).To(BeTrue())
		Expect(sc.Site).NotTo(BeNil())
		Expect(sc.Site.Name).To(Equal("Petittits"))
		Expect(sc.PosterURL).To(BeNil())
		Expect(sc.ExternalGUID).NotTo(BeNil())
		Expect(*sc.ExternalGUID).To(Equal("onlyfans://Petittits-268440502"))
		Expect(sc.Performers).To(HaveLen(1))
		Expect(sc.Performers[0].Name).To(Equal("Petittits"))
		Expect(sc.Performers[0].FaceURL).NotTo(BeNil())
		Expect(sc.Performers[0].FaceURL.String()).To(Equal("https://cdn.example/c50.jpg"))
	})

	It("prefers filename title over post caption", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/users/Petittits":
				_, _ = w.Write([]byte(`{"statusCode": 200, "data": {"id": 123, "name": "Petittits", "username": "Petittits"}}`))
			case "/api/acct_1/posts/268440502":
				_, _ = w.Write([]byte(`{
					"statusCode": 200,
					"data": {"id": 268440502, "postedAt": "2022-02-10T12:00:00+00:00", "text": "<p>Watch the full scene now!</p>"}
				}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())

		res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/pmvs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"))
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(res.Scenes[0].Title).To(Equal("Dirty Talk and POV"))
	})

	DescribeTable("CanMatch requires OnlyFans filename shape",
		func(query scene.SearchQuery, want bool) {
			src, err := NewSource(testLogger(), DefaultBaseURL, "secret", "", http.DefaultClient, time.Second, &fakePerformerResolver{})
			Expect(err).NotTo(HaveOccurred())
			Expect(src.CanMatch(query)).To(Equal(want))
		},
		Entry("filename", scene.SearchQuery{Filename: "/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"}, true),
		Entry("title", scene.SearchQuery{Title: "OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV"}, true),
		Entry("ordinary file", scene.SearchQuery{Filename: "/media/Some Movie (2022).mp4"}, false),
		Entry("malformed", scene.SearchQuery{Filename: "OnlyFans - Petittits - 2022-02-10 - abc - Bad.mp4"}, false),
	)

	It("returns a cached match", func() {
		src, err := NewSource(testLogger(), "", "secret", "", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())
		sc := sceneScene("Petittits-268440502", "Dirty Talk and POV")
		src.cache.Store(sc.GUID, sc)

		got, found, err := src.GetSceneByID(context.Background(), sc.GUID)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(got.Title).To(Equal(sc.Title))
	})

	It("recovers date from rating key on a cold lookup", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		src, err := NewSource(testLogger(), srv.URL, "", "", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())

		const id = "Petittits-268440502-d20220210"
		got, found, err := src.GetSceneByID(context.Background(), id)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(got.GUID).To(Equal(id))
		Expect(got.Title).To(Equal("OnlyFans post 268440502"))
		Expect(got.Date).NotTo(BeNil())
		Expect(got.Date.Equal(time.Date(2022, 2, 10, 0, 0, 0, 0, time.UTC))).To(BeTrue())
		Expect(got.Performers).To(HaveLen(1))
		Expect(got.Performers[0].Name).To(Equal("Petittits"))
	})

	It("fetches the exact post on a cold lookup", func() {
		var gotPostPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/users/Petittits":
				_, _ = w.Write([]byte(`{"statusCode": 200, "data": {"id": 123, "name": "Petittits", "username": "Petittits"}}`))
			case "/api/acct_1/posts/268440502":
				gotPostPath = r.URL.Path
				_, _ = w.Write([]byte(`{
					"statusCode": 200,
					"data": {
						"id": 268440502,
						"author": {"id": 123, "name": "Petittits", "username": "Petittits"},
						"postedAt": "2022-02-10T12:00:00+00:00",
						"text": "<p>Dirty Talk and POV</p>",
						"media": [{"id": 1, "duration": 120, "files": {"full": {"url": "https://cdn.example/video.mp4"}, "thumb": {"url": "https://cdn.example/thumb.jpg"}}}]
					}
				}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())

		const id = "Petittits-268440502-d20220210"
		got, found, err := src.GetSceneByID(context.Background(), id)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(gotPostPath).To(Equal("/api/acct_1/posts/268440502"))
		Expect(got.GUID).To(Equal(id))
		Expect(got.Title).To(Equal("Dirty Talk and POV"))
		Expect(got.Date).NotTo(BeNil())
		Expect(got.Date.Format("2006-01-02")).To(Equal("2022-02-10"))
		Expect(got.PosterURL).NotTo(BeNil())
		Expect(got.PosterURL.String()).To(Equal("https://cdn.example/thumb.jpg"))
	})

	It("keeps legacy rating keys stable", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/users/Petittits":
				_, _ = w.Write([]byte(`{"statusCode": 200, "data": {"id": 123, "name": "Petittits"}}`))
			case "/api/acct_1/posts/268440502":
				_, _ = w.Write([]byte(`{"statusCode": 200, "data": {"id": 268440502, "postedAt": "2022-02-10T12:00:00+00:00", "text": "Dirty Talk and POV"}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())

		const legacyID = "Petittits-268440502"
		got, found, err := src.GetSceneByID(context.Background(), legacyID)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(got.GUID).To(Equal(legacyID))
		Expect(got.Date).NotTo(BeNil())
		Expect(got.Date.Format("2006-01-02")).To(Equal("2022-02-10"))
	})

	It("rejects non-OnlyFans input without lookup", func() {
		requests := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			http.NotFound(w, r)
		}))
		defer srv.Close()

		src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())

		res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/media/Some Movie (2022).mp4"))
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
		Expect(res.Total).To(Equal(0))
		Expect(res.Scenes).To(BeEmpty())
		Expect(requests).To(Equal(0))
	})

	It("rejects malformed OnlyFans input without lookup", func() {
		requests := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			http.NotFound(w, r)
		}))
		defer srv.Close()

		src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second, &fakePerformerResolver{})
		Expect(err).NotTo(HaveOccurred())

		filenames := []string{
			"OnlyFans - Petittits - 2022-02-30 - 268440502 - Bad Date.mp4",
			"OnlyFans - Petittits - 2022-02-10 - abc - Not Numeric.mp4",
			"OnlyFans - Petittits - 2022-02-10 - 268440502 - .mp4",
			"OnlyFans -  - 2022-02-10 - 268440502 - No Account.mp4",
			"OnlyFans - Petittits - 2022-02-10 - 268440502.mp4",
			"AnotherSite - Petittits - 2022-02-10 - 268440502 - Wrong Site.mp4",
		}
		for _, filename := range filenames {
			res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery(filename))
			Expect(err).NotTo(HaveOccurred(), filename)
			Expect(found).To(BeFalse(), filename)
			Expect(res.Total).To(Equal(0), filename)
			Expect(res.Scenes).To(BeEmpty(), filename)
		}
		Expect(requests).To(Equal(0))
	})

	DescribeTable("parseOnlyFansSceneID",
		func(id string, want onlyFansName) {
			Expect(parseOnlyFansSceneID(id)).To(Equal(want))
		},
		Entry("legacy", "Petittits-268440502", onlyFansName{accountID: "Petittits", postID: "268440502"}),
		Entry("date suffix", "Petittits-268440502-d20220210", onlyFansName{accountID: "Petittits", date: "2022-02-10", postID: "268440502"}),
		Entry("account with hyphens", "Some-Account-268440502-d20220210", onlyFansName{accountID: "Some-Account", date: "2022-02-10", postID: "268440502"}),
		Entry("bad date token", "Petittits-268440502-d2022021", onlyFansName{}),
		Entry("bad date suffix", "Petittits-268440502-d2022021x", onlyFansName{}),
		Entry("missing post", "Petittits", onlyFansName{}),
	)

	DescribeTable("externalGUID uses a single path component",
		func(account, postID, want string) {
			Expect(externalGUID(account, postID)).To(Equal(want))
		},
		Entry("normal", "Petittits", "268440502", "onlyfans://Petittits-268440502"),
		Entry("empty account", "", "268440502", "onlyfans://unknown-268440502"),
		Entry("account with space", "Some Account", "", "onlyfans://Some-Account-0"),
	)
})

func sceneSearchQuery(filename string) scene.SearchQuery {
	return scene.SearchQuery{Filename: filename}
}

func sceneScene(guid, title string) scene.Scene {
	return scene.Scene{GUID: guid, Title: title}
}

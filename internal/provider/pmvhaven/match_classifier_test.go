package pmvhaven

import (
	"context"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

var _ = Describe("PMV match classification", func() {
	var src *Source

	BeforeEach(func() {
		var err error
		src, err = NewSource(testLogger(), DefaultBaseURL, http.DefaultClient, time.Second)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("CanMatch requires a PMV folder",
		func(query scene.SearchQuery, want bool) {
			Expect(src.CanMatch(query)).To(Equal(want))
		},
		Entry("PMVs folder", scene.SearchQuery{Filename: "/media/PMVs/Artist/Scene.mp4"}, true),
		Entry("PMV folder", scene.SearchQuery{Filename: `/media/pmv/Scene.mp4`}, true),
		Entry("PMV folder in title", scene.SearchQuery{Title: `/media/PMVs/Scene`}, true),
		Entry("ordinary folder", scene.SearchQuery{Filename: "/media/Artist/Scene.mp4"}, false),
		Entry("PMV in title only", scene.SearchQuery{Title: "A PMV"}, false),
		Entry("file named PMV", scene.SearchQuery{Filename: "/media/Artist/PMV.mp4"}, false),
		Entry("source hint keeps title-only retry on PMVHaven", scene.SearchQuery{Title: "Porn Perfection", SourceHint: "pmvhaven"}, true),
	)

	It("does not query PMVHaven without a PMV folder", func() {
		requests := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			_, _ = w.Write([]byte(`{"success": true, "videos": [], "pagination": {"total": 0}}`))
		}))
		defer srv.Close()

		var err error
		src, err = NewSource(testLogger(), srv.URL, http.DefaultClient, time.Second)
		Expect(err).NotTo(HaveOccurred())

		res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "A PMV", Filename: "/media/Artist/A PMV.mp4"})
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
		Expect(res.Scenes).To(BeEmpty())
		Expect(requests).To(Equal(0))
	})
})

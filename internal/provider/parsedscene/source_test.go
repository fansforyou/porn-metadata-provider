package parsedscene

import (
	"context"
	"io"
	"log/slog"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// recordingPerformerResolver records calls and resolves to a picture-less performer.
type recordingPerformerResolver struct {
	mu    sync.Mutex
	calls []openapi.PerformerResource
}

func (r *recordingPerformerResolver) ResolvePerformer(_ context.Context, p openapi.PerformerResource) (scene.Performer, bool, error) {
	r.mu.Lock()
	r.calls = append(r.calls, p)
	r.mu.Unlock()

	name, _ := p.Name.Get()

	return scene.Performer{Name: name}, true, nil
}

func (r *recordingPerformerResolver) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]string, 0, len(r.calls))
	for _, c := range r.calls {
		name, _ := c.Name.Get()
		out = append(out, name)
	}

	return out
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestSource(resolver porndb.PerformerResolver) *ParsedSceneSource {
	cache, err := BuildSceneCache()
	if err != nil {
		panic(err)
	}

	return NewParsedSceneSource(discardLogger(), resolver, cache)
}

var _ = Describe("ParseSceneName", func() {
	DescribeTable("canonical Studio - Actors - Date - Title layout",
		func(raw, title, studio string, actors []string, date string) {
			p := ParseSceneName(raw)
			Expect(p.Title).To(Equal(title))
			Expect(p.Studio).To(Equal(studio))
			Expect(p.Actors).To(Equal(actors))
			if date == "" {
				Expect(p.Date).To(BeNil())
			} else {
				Expect(p.Date).NotTo(BeNil())
				Expect(p.Date.Format("2006-01-02")).To(Equal(date))
			}
		},
		Entry("full form", "Brazzers - Kristen Scott - 2024-01-15 - Scene Title", "Scene Title", "Brazzers", []string{"Kristen Scott"}, "2024-01-15"),
		Entry("multiple actors comma", "Brazzers - Kristen Scott, Riley Reid - 2024-01-15 - Scene Title", "Scene Title", "Brazzers", []string{"Kristen Scott", "Riley Reid"}, "2024-01-15"),
		Entry("multiple actors ampersand", "Studio - Kristen Scott & Riley Reid - 2024-01-15 - Title", "Title", "Studio", []string{"Kristen Scott", "Riley Reid"}, "2024-01-15"),
		Entry("multiple actors and", "Studio - Kristen Scott and Riley Reid - 2024-01-15 - Title", "Title", "Studio", []string{"Kristen Scott", "Riley Reid"}, "2024-01-15"),
		Entry("date first", "Brazzers - 2024-01-15 - Kristen Scott - Scene Title", "Scene Title", "Brazzers", []string{"Kristen Scott"}, "2024-01-15"),
		Entry("date last", "Brazzers - Kristen Scott - Scene Title - 2024-01-15", "Scene Title", "Brazzers", []string{"Kristen Scott"}, "2024-01-15"),
		Entry("no actors", "Brazzers - 2024-01-15 - Scene Title", "Scene Title", "Brazzers", nil, "2024-01-15"),
		Entry("compact date", "Studio - Kristen Scott - 20240115 - Title", "Title", "Studio", []string{"Kristen Scott"}, "2024-01-15"),
		Entry("dotted date", "/media/Studio - Kristen Scott - 2024.01.15 - Scene Title.mp4", "Scene Title", "Studio", []string{"Kristen Scott"}, "2024-01-15"),
		Entry("parenthesized date", "Brazzers - Kristen Scott - (2024-01-15) - Scene Title", "Scene Title", "Brazzers", []string{"Kristen Scott"}, "2024-01-15"),
		Entry("studio + title only", "Brazzers - Scene Title", "Scene Title", "Brazzers", nil, ""),
		Entry("title only", "Scene Title", "Scene Title", "", nil, ""),
		Entry("labeled segments", "Studio: Brazzers - Actors: Kristen Scott, Riley Reid - Title: Scene Title - Date: 2024-01-15", "Scene Title", "Brazzers", []string{"Kristen Scott", "Riley Reid"}, "2024-01-15"),
		Entry("extra actors middle", "Studio - Actor1, Actor2; Actor3 - 2024-01-15 - Title", "Title", "Studio", []string{"Actor1", "Actor2", "Actor3"}, "2024-01-15"),
		Entry("comma actors + title containing dash", "Digital Sin - 2023-03-11 - Emma Hix, Lucas Frost - In the Room I Like to Watch 1 - Scene 3", "In the Room I Like to Watch 1 - Scene 3", "Digital Sin", []string{"Emma Hix", "Lucas Frost"}, "2023-03-11"),
		Entry("comma in title after actor", "Studio - 2024-01-15 - Kristen Scott - Title, Part Two", "Title, Part Two", "Studio", []string{"Kristen Scott"}, "2024-01-15"),
		Entry("multiple actors with comma in title", "Brazzers - 2024-01-15 - Kristen Scott, Riley Reid - Scene Title, Part Two", "Scene Title, Part Two", "Brazzers", []string{"Kristen Scott", "Riley Reid"}, "2024-01-15"),
		Entry("comma in title after date-first actor", `M:\Porn\PornHub\Mark Rockwell\Mark Rockwell - 2017-03-11 - Sasha Foxxx - Sasha, First Person View.mkv`, "Sasha, First Person View", "Mark Rockwell", []string{"Sasha Foxxx"}, "2017-03-11"),
	)
})

var _ = Describe("ParsedSceneSource", func() {
	var resolver *recordingPerformerResolver
	var source *ParsedSceneSource

	BeforeEach(func() {
		resolver = &recordingPerformerResolver{}
		source = newTestSource(resolver)
	})

	It("synthesizes a scene from a search that cannot match upstream", func() {
		q := scene.SearchQuery{
			Title:    "Brazzers Kristen Scott Scene Title", // transformed
			Filename: "Brazzers - Kristen Scott - 2024-01-15 - Scene Title.mp4",
		}
		result, found, err := source.SearchScenes(context.Background(), q)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(result.Scenes).To(HaveLen(1))

		sc := result.Scenes[0]
		Expect(sc.Title).To(Equal("Scene Title"))
		Expect(sc.Site).NotTo(BeNil())
		Expect(sc.Site.Name).To(Equal("Brazzers"))
		Expect(sc.Date).NotTo(BeNil())
		Expect(sc.Date.Format("2006-01-02")).To(Equal("2024-01-15"))
		Expect(sc.Performers).To(HaveLen(1))
		Expect(sc.Performers[0].Name).To(Equal("Kristen Scott"))

		// Non-empty rating-key-safe GUID.
		Expect(sc.GUID).NotTo(BeEmpty())
		Expect(sc.GUID).To(HavePrefix("parsed-"))

		// PornDB performer resolver used to look up parsed actors.
		Expect(resolver.names()).To(ConsistOf("Kristen Scott"))
		Expect(resolver.calls[0].Slug.Value).To(Equal("kristen-scott"))
	})

	It("resolves multiple actors concurrently in order", func() {
		q := scene.SearchQuery{Title: "Studio - Actor One, Actor Two - 2024-01-15 - Title"}
		result, found, err := source.SearchScenes(context.Background(), q)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(resolver.names()).To(ConsistOf("Actor One", "Actor Two"))
		names := []string{result.Scenes[0].Performers[0].Name, result.Scenes[0].Performers[1].Name}
		Expect(names).To(Equal([]string{"Actor One", "Actor Two"}))
	})

	It("parses the raw title when no filename is given", func() {
		q := scene.SearchQuery{RawTitle: "Brazzers - Kristen Scott - 2024-01-15 - Scene Title", Title: "mangled query"}
		result, found, err := source.SearchScenes(context.Background(), q)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		sc := result.Scenes[0]
		Expect(sc.Title).To(Equal("Scene Title"))
		Expect(sc.Site.Name).To(Equal("Brazzers"))
		Expect(sc.Date.Format("2006-01-02")).To(Equal("2024-01-15"))
		Expect(sc.Performers[0].Name).To(Equal("Kristen Scott"))
	})

	It("returns a stable GUID and serves GetSceneByID from cache", func() {
		q := scene.SearchQuery{Title: "Studio - Kristen Scott - 2024-01-15 - Scene Title"}
		r1, _, err := source.SearchScenes(context.Background(), q)
		Expect(err).NotTo(HaveOccurred())
		r2, _, err := source.SearchScenes(context.Background(), q)
		Expect(err).NotTo(HaveOccurred())
		Expect(r1.Scenes[0].GUID).To(Equal(r2.Scenes[0].GUID))

		sc, found, err := source.GetSceneByID(context.Background(), r1.Scenes[0].GUID)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(sc.Title).To(Equal("Scene Title"))

		_, found, err = source.GetSceneByID(context.Background(), "unknown-id")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
	})

	It("keeps parsed actors when the resolver drops or errors", func() {
		failing := newTestSource(failingResolver{})
		result, found, err := failing.SearchScenes(context.Background(), scene.SearchQuery{Title: "Studio - Kristen Scott - 2024-01-15 - Title"})
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(result.Scenes[0].Performers).To(Equal([]scene.Performer{{Name: "Kristen Scott"}}))
	})

	It("is not found for an empty search", func() {
		_, found, err := source.SearchScenes(context.Background(), scene.SearchQuery{})
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
	})

	It("opts out of OnlyFans and PMV matches", func() {
		for _, q := range []scene.SearchQuery{
			{Filename: "/media/OnlyFans - acct - 2022-02-10 - 268440502 - Title.mp4"},
			{Filename: "/media/PMVs/Artist/Scene.mp4"},
		} {
			_, found, err := source.SearchScenes(context.Background(), q)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		}
	})
})

type failingResolver struct{}

func (failingResolver) ResolvePerformer(_ context.Context, p openapi.PerformerResource) (scene.Performer, bool, error) {
	name, _ := p.Name.Get()

	return scene.Performer{Name: name}, false, errResolver
}

var errResolver = &resolverError{"boom"}

type resolverError struct{ msg string }

func (e *resolverError) Error() string { return e.msg }

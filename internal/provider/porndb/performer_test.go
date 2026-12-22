package porndb

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

var _ = Describe("performer names", func() {
	DescribeTable("numeric disambiguation handling",
		func(in, parent, want string) {
			p := openapi.PerformerResource{Name: openapi.NewOptString(in)}
			if parent != "" {
				p.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString(parent)})
			}

			Expect(performerDisplayName(p, in)).To(Equal(want))
		},
		Entry("removes a numeric suffix when canonical name differs", "Sybil 57574", "Sybil Kailena", "Sybil"),
		Entry("removes a numeric suffix after a multi-part name", "Sybil Kailena 57574", "Sybil Kailena", "Sybil Kailena"),
		Entry("removes repeated whitespace before a numeric suffix", "Sybil  57574", "Sybil Kailena", "Sybil"),
		Entry("removes only the extra suffix from a legitimate numeric name", "La Sirena 69 123", "La Sirena 69", "La Sirena 69"),
		Entry("preserves La Sirena 69", "La Sirena 69", "La Sirena 69", "La Sirena 69"),
		Entry("preserves Jack23", "Jack23", "Jack23", "Jack23"),
		Entry("preserves Jack23 with unrelated per-site data", "Jack23", "Jack23 canonical", "Jack23"),
		Entry("preserves Jack 23 when canonical differs only by separators", "Jack 23", "Jack23", "Jack 23"),
		Entry("preserves the separator variant when removing an extra suffix", "Jack 23 123", "Jack23", "Jack 23"),
		Entry("preserves a numeric canonical name with different separators", "La Sirena 69", "LaSirena69", "La Sirena 69"),
		Entry("preserves a legitimate numeric canonical name", "Sybil 57574", "Sybil 57574", "Sybil 57574"),
		Entry("preserves a numeric suffix without canonical data", "Sybil 57574", "", "Sybil 57574"),
		Entry("preserves numeric characters inside the name", "Sybil 57574 Kailena", "Sybil Kailena", "Sybil 57574 Kailena"),
		Entry("preserves attached numeric characters", "Sybil57574", "Sybil", "Sybil57574"),
		Entry("preserves a non-numeric suffix", "Sybil 57574a", "Sybil", "Sybil 57574a"),
		Entry("uses the canonical name for a shortened per-site name", "Abella", "Abella Danger", "Abella Danger"),
		Entry("uses the canonical name for a shortened multi-word per-site name", "Malena", "Malena Nazionale", "Malena Nazionale"),
		Entry("uses canonical casing for a shortened per-site name", "Aj", "AJ Applegate", "AJ Applegate"),
		Entry("preserves a shortened name when canonical differs", "Bella", "Abella Danger", "Bella"),
		Entry("does not extend a character prefix", "Ana", "Anastasia", "Ana"),
		Entry("leaves an unsuffixed name unchanged when canonical matches", "Sybil", "Sybil", "Sybil"),
		Entry("leaves a shortened name unchanged without canonical data", "Abella", "", "Abella"),
		Entry("leaves a numeric-only name unchanged", "57574", "Sybil", "57574"),
		Entry("leaves an empty name empty", "", "Sybil", ""),
	)

	DescribeTable("attached numeric aliases",
		func(canonical string, aliases []string, want string) {
			p := openapi.PerformerResource{Name: openapi.NewOptString(canonical)}
			p.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString(canonical)})
			full := openapi.PerformerResource{Name: openapi.NewOptString(canonical)}
			full.Aliases.SetTo(aliases)

			Expect(performerAliasDisplayName(p, full)).To(Equal(want))
		},
		Entry("uses an alias matching the base name", "Subgirl0831", []string{"Subgirl", "Sub Girl"}, "Subgirl"),
		Entry("ignores aliases for a separated numeric name", "La Sirena 69", []string{"La Sirena"}, ""),
		Entry("ignores aliases that do not match the base name", "Model1234", []string{"Other Name"}, ""),
		Entry("ignores missing aliases", "Jack23", nil, ""),
	)

	It("returns the cleaned name from a scene-embedded performer", func() {
		resolver := NewPornDBPerformerResolver(testLogger(), nil)
		resource := openapi.PerformerResource{
			Name: openapi.NewOptString("Sybil 57574"),
			Face: openapi.NewOptNilString("https://img/face.jpg"),
		}
		resource.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString("Sybil Kailena")})

		perf, ok, err := resolver.ResolvePerformer(context.Background(), resource)

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("Sybil"))
		Expect(perf.Character).To(BeNil())
	})

	It("cleans a full-name fallback when no per-site name is present", func() {
		resolver := NewPornDBPerformerResolver(testLogger(), nil)
		resource := openapi.PerformerResource{
			FullName: openapi.NewOptString("Sybil 57574"),
			Face:     openapi.NewOptNilString("https://img/face.jpg"),
		}
		resource.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString("Sybil Kailena")})

		perf, ok, err := resolver.ResolvePerformer(context.Background(), resource)

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("Sybil"))
	})

	It("preserves legitimate numeric names in a scene-embedded performer", func() {
		resolver := NewPornDBPerformerResolver(testLogger(), nil)
		resource := openapi.PerformerResource{
			Name: openapi.NewOptString("La Sirena 69"),
			Face: openapi.NewOptNilString("https://img/face.jpg"),
		}
		resource.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString("La Sirena 69")})

		perf, ok, err := resolver.ResolvePerformer(context.Background(), resource)

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("La Sirena 69"))
	})

	It("preserves Jack 23 from a per-site name when canonical is Jack23", func() {
		resolver := NewPornDBPerformerResolver(testLogger(), nil)
		resource := openapi.PerformerResource{
			Name: openapi.NewOptString("Jack 23"),
			Face: openapi.NewOptNilString("https://img/face.jpg"),
		}
		resource.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString("Jack23")})

		perf, ok, err := resolver.ResolvePerformer(context.Background(), resource)

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("Jack 23"))
	})

	It("uses canonical parent names for shortened per-site names", func() {
		resolver := NewPornDBPerformerResolver(testLogger(), nil)

		for siteName, canonicalName := range map[string]string{
			"Abella": "Abella Danger",
			"Malena": "Malena Nazionale",
		} {
			resource := openapi.PerformerResource{
				Name: openapi.NewOptString(siteName),
				Face: openapi.NewOptNilString("https://img/face.jpg"),
			}
			resource.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString(canonicalName)})

			perf, ok, err := resolver.ResolvePerformer(context.Background(), resource)

			Expect(err).NotTo(HaveOccurred())
			Expect(ok).To(BeTrue())
			Expect(perf.Name).To(Equal(canonicalName))
			Expect(perf.Character).NotTo(BeNil())
			Expect(*perf.Character).To(Equal(siteName))
		}
	})

	It("uses a canonical alias for an attached numeric site suffix", func() {
		full := openapi.PerformerResource{Name: openapi.NewOptString("Subgirl0831")}
		full.Aliases.SetTo([]string{"Subgirl", "Sub Girl"})
		lookup := &fakePerformerLookup{performer: full, found: true}
		resolver := NewPornDBPerformerResolver(testLogger(), lookup)

		resource := openapi.PerformerResource{
			Name: openapi.NewOptString("Subgirl0831"),
			Face: openapi.NewOptNilString("https://img/face.jpg"),
		}
		resource.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString("Subgirl0831")})

		perf, ok, err := resolver.ResolvePerformer(context.Background(), resource)

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("Subgirl"))
		Expect(perf.Character).To(BeNil())
		Expect(lookup.calls.Load()).To(Equal(int64(1)))
	})

	It("preserves an attached numeric name when no matching alias exists", func() {
		full := openapi.PerformerResource{Name: openapi.NewOptString("Jack23")}
		lookup := &fakePerformerLookup{performer: full, found: true}
		resolver := NewPornDBPerformerResolver(testLogger(), lookup)

		resource := openapi.PerformerResource{
			Name: openapi.NewOptString("Jack23"),
			Face: openapi.NewOptNilString("https://img/face.jpg"),
		}
		resource.Parent.SetTo(openapi.PerformerParentResource{Name: openapi.NewOptString("Jack23")})

		perf, ok, err := resolver.ResolvePerformer(context.Background(), resource)

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("Jack23"))
	})
})

type performerSiteMatchClient struct {
	performers  []openapi.PerformerResource
	directCalls []string
	listQueries []string
	listPerPage []int
}

func (c *performerSiteMatchClient) SearchScenes(_ context.Context, _ openapi.SearchScenesParams) (*openapi.SearchScenesOK, error) {
	return &openapi.SearchScenesOK{}, nil
}

func (c *performerSiteMatchClient) GetScene(_ context.Context, _ openapi.GetSceneParams) (openapi.GetSceneRes, error) {
	return &openapi.R404{}, nil
}

func (c *performerSiteMatchClient) GetPerformer(_ context.Context, params openapi.GetPerformerParams) (openapi.GetPerformerRes, error) {
	c.directCalls = append(c.directCalls, params.Identifier)

	return &openapi.R404{}, nil
}

func (c *performerSiteMatchClient) ListPerformers(_ context.Context, params openapi.ListPerformersParams) (*openapi.ListPerformersOK, error) {
	if query, ok := params.Q.Get(); ok {
		c.listQueries = append(c.listQueries, query)
	}
	if perPage, ok := params.PerPage.Get(); ok {
		c.listPerPage = append(c.listPerPage, perPage)
	}

	return &openapi.ListPerformersOK{Data: c.performers}, nil
}

func sitePerformerNamed(name string) openapi.PerformerSiteResource {
	var sitePerformer openapi.PerformerSiteResource
	sitePerformer.Name = openapi.NewOptString(name)

	return sitePerformer
}

func performerWithSitePerformers(name string, sitePerformers ...openapi.PerformerSiteResource) openapi.PerformerResource {
	var performer openapi.PerformerResource
	performer.Name = openapi.NewOptString(name)
	performer.Slug = openapi.NewOptString(name)
	performer.SitePerformers.SetTo(sitePerformers)

	return performer
}

var _ = Describe("PornDB per-site performer matching", func() {
	It("returns a performer when site_performers has a name matching the query case-insensitively", func() {
		matching := performerWithSitePerformers("adhara-skai", sitePerformerNamed("Thestartofus"))
		matching.ID = openapi.NewOptString("f0acd494-99bf-49ff-b95e-25ea0921e496")
		matching.Name = openapi.NewOptString("Adhara Skai")
		matching.FullName = openapi.NewOptString("Adhara Skai")
		matching.Image = openapi.NewOptNilString("https://cdn.example/adhara.jpg")
		matching.Thumbnail = openapi.NewOptNilString("https://cdn.example/adhara-thumbnail.jpg")
		matching.Face = openapi.NewOptNilString("https://cdn.example/adhara-face.jpg")

		unrelated := performerWithSitePerformers("somebody-else", sitePerformerNamed("Somebody Else"))
		client := &performerSiteMatchClient{performers: []openapi.PerformerResource{unrelated, matching}}
		lookup := NewOpenAPIPerformerLookup(client, testLogger())

		got, found, err := lookup.GetPerformer(context.Background(), "thestartofus")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(got.Name.Value).To(Equal("Adhara Skai"))
		Expect(got.Image.Value).To(Equal("https://cdn.example/adhara.jpg"))
		Expect(got.Thumbnail.Value).To(Equal("https://cdn.example/adhara-thumbnail.jpg"))
		Expect(got.Face.Value).To(Equal("https://cdn.example/adhara-face.jpg"))
		Expect(client.directCalls).To(ContainElement("thestartofus"))
		Expect(client.listQueries).To(ContainElement("thestartofus"))
		Expect(client.listPerPage).To(ContainElement(20))
	})

	It("trims surrounding whitespace and ignores name case", func() {
		client := &performerSiteMatchClient{
			performers: []openapi.PerformerResource{
				performerWithSitePerformers("adhara-skai", sitePerformerNamed("  tHeStArToFuS  ")),
			},
		}
		lookup := NewOpenAPIPerformerLookup(client, testLogger())

		_, found, err := lookup.GetPerformer(context.Background(), " thestartofus ")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
	})

	It("does not match canonical names or parent names without a matching site_performers name", func() {
		canonicalOnly := performerWithSitePerformers("thestartofus", sitePerformerNamed("Somebody Else"))

		var parentMatch openapi.PerformerSiteResource
		parentMatch.Name = openapi.NewOptString("Somebody Else")
		parentMatch.Parent.SetTo(openapi.PerformerResource{Name: openapi.NewOptString("Thestartofus")})
		parentOnly := performerWithSitePerformers("somebody-else", parentMatch)

		client := &performerSiteMatchClient{performers: []openapi.PerformerResource{canonicalOnly, parentOnly}}
		lookup := NewOpenAPIPerformerLookup(client, testLogger())

		_, found, err := lookup.GetPerformer(context.Background(), "thestartofus")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
	})

	It("does not return unrelated per-site results", func() {
		client := &performerSiteMatchClient{
			performers: []openapi.PerformerResource{
				performerWithSitePerformers("somebody-else", sitePerformerNamed("Somebody Else")),
			},
		}
		lookup := NewOpenAPIPerformerLookup(client, testLogger())

		_, found, err := lookup.GetPerformer(context.Background(), "thestartofus")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
	})

	It("does not guess when multiple performers share the same site performer name", func() {
		client := &performerSiteMatchClient{
			performers: []openapi.PerformerResource{
				performerWithSitePerformers("michelle-1", sitePerformerNamed("Michelle")),
				performerWithSitePerformers("red-fox", sitePerformerNamed("Michelle")),
			},
		}
		lookup := NewOpenAPIPerformerLookup(client, testLogger())

		_, found, err := lookup.GetPerformer(context.Background(), "Michelle")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeFalse())
	})
})

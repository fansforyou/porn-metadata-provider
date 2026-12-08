package porndb

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

var _ = Describe("performer names", func() {
	DescribeTable("trailing numeric disambiguation",
		func(in, want string) {
			Expect(trimTrailingNumericDisambiguation(in)).To(Equal(want))
		},
		Entry("removes a numeric suffix", "Sybil 57574", "Sybil"),
		Entry("removes a numeric suffix after a multi-part name", "Sybil Kailena 57574", "Sybil Kailena"),
		Entry("removes repeated whitespace before a numeric suffix", "Sybil  57574", "Sybil"),
		Entry("trims surrounding whitespace", "  Sybil 57574  ", "Sybil"),
		Entry("leaves an unsuffixed name unchanged", "Sybil", "Sybil"),
		Entry("leaves numeric characters inside the name unchanged", "Sybil 57574 Kailena", "Sybil 57574 Kailena"),
		Entry("leaves attached numeric characters unchanged", "Sybil57574", "Sybil57574"),
		Entry("leaves a non-numeric suffix unchanged", "Sybil 57574a", "Sybil 57574a"),
		Entry("leaves a numeric-only name unchanged", "57574", "57574"),
		Entry("leaves an empty name empty", "", ""),
	)

	It("returns the cleaned name from a scene-embedded performer", func() {
		resolver := NewPornDBPerformerResolver(testLogger(), nil)
		perf, ok, err := resolver.ResolvePerformer(context.Background(), openapi.PerformerResource{
			Name: openapi.NewOptString("Sybil 57574"),
			Face: openapi.NewOptNilString("https://img/face.jpg"),
		})

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("Sybil"))
	})

	It("cleans a full-name fallback when no per-site name is present", func() {
		resolver := NewPornDBPerformerResolver(testLogger(), nil)
		perf, ok, err := resolver.ResolvePerformer(context.Background(), openapi.PerformerResource{
			FullName: openapi.NewOptString("Sybil 57574"),
			Face:     openapi.NewOptNilString("https://img/face.jpg"),
		})

		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(perf.Name).To(Equal("Sybil"))
	})
})

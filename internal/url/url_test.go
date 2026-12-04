package url

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("URLPtr", func() {
	DescribeTable("returns a URL or nil",
		func(raw string, want string) {
			got := URLPtr(raw)
			if want == "" {
				Expect(got).To(BeNil())

				return
			}
			Expect(got).NotTo(BeNil())
			Expect(got.String()).To(Equal(want))
		},
		Entry("absolute URL", "https://cdn.example/image.jpg", "https://cdn.example/image.jpg"),
		Entry("trims surrounding whitespace", "  https://cdn.example/image.jpg  ", "https://cdn.example/image.jpg"),
		Entry("keeps query and fragment", "https://cdn.example/image.jpg?size=large#top", "https://cdn.example/image.jpg?size=large#top"),
		Entry("empty", "", ""),
		Entry("whitespace only", "   ", ""),
		Entry("relative path", "/images/poster.jpg", ""),
		Entry("scheme only", "https://", ""),
		Entry("unparseable", "https://cdn.example/%zz", ""),
	)
})

var _ = Describe("URLPtrChecked", func() {
	DescribeTable("reports a reason when no URL is returned",
		func(raw, wantURL, wantReason string) {
			got, reason := URLPtrChecked(raw)
			Expect(reason).To(Equal(wantReason))
			if wantReason != "" {
				Expect(got).To(BeNil())

				return
			}
			Expect(got).NotTo(BeNil())
			Expect(got.String()).To(Equal(wantURL))
		},
		Entry("absolute URL", "https://cdn.example/image.jpg", "https://cdn.example/image.jpg", ""),
		Entry("empty", "", "", "empty"),
		Entry("whitespace only", "  ", "", "empty"),
		Entry("relative path", "/images/poster.jpg", "", "not_absolute_url"),
		Entry("scheme only", "https://", "", "not_absolute_url"),
	)

	It("returns parse errors with a parse_error prefix", func() {
		got, reason := URLPtrChecked("https://cdn.example/%zz")
		Expect(got).To(BeNil())
		Expect(reason).To(HavePrefix("parse_error: "))
	})
})

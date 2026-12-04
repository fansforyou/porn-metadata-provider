package http

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

var _ = Describe("BearerSource", func() {
	It("implements the openapi security source", func() {
		var _ openapi.SecuritySource = BearerSource{}
		var _ openapi.SecuritySource = NewBearerSource("")
	})

	Describe("NewBearerSource", func() {
		It("stores the token", func() {
			src := NewBearerSource("secret")
			Expect(src.token).To(Equal("secret"))
		})
	})

	Describe("Sanctum", func() {
		type testCase struct {
			token string
			want  string
		}

		DescribeTable("returns the authorization header value",
			func(tc testCase) {
				src := NewBearerSource(tc.token)
				got, err := src.Sanctum(context.Background(), openapi.OperationName("GetScene"))
				Expect(err).NotTo(HaveOccurred())
				Expect(got.APIKey).To(Equal(tc.want))
				Expect(got.Roles).To(BeNil())
			},
			Entry("empty token", testCase{token: "", want: ""}),
			Entry("whitespace-only token", testCase{token: "   \t  ", want: ""}),
			Entry("plain token gets Bearer prefix", testCase{token: "secret", want: "Bearer secret"}),
			Entry("trims surrounding whitespace", testCase{token: "  secret  ", want: "Bearer secret"}),
			Entry("keeps existing Bearer prefix", testCase{token: "Bearer secret", want: "Bearer secret"}),
			Entry("keeps existing bearer prefix case-insensitively", testCase{token: "bearer secret", want: "bearer secret"}),
			Entry("keeps existing BEARER prefix case-insensitively", testCase{token: "BEARER secret", want: "BEARER secret"}),
			Entry("trims then preserves prefixed token", testCase{token: "  Bearer secret  ", want: "Bearer secret"}),
			Entry("does not prefix tokens that only start with Bearerish text", testCase{token: "Bearertoken", want: "Bearer Bearertoken"}),
		)

		It("ignores the operation name and context", func() {
			src := NewBearerSource("tok")
			got1, err := src.Sanctum(context.Background(), openapi.OperationName("A"))
			Expect(err).NotTo(HaveOccurred())
			got2, err := src.Sanctum(context.TODO(), openapi.OperationName("B"))
			Expect(err).NotTo(HaveOccurred())
			Expect(got1).To(Equal(got2))
		})
	})
})

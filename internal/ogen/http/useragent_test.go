package http

import (
	"context"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	pmpht "github.com/fansforyou/porn-metadata-provider/internal/http"
)

var _ = Describe("User-Agent", func() {
	It("is sent on requests through an *http.Client", func() {
		var gotUserAgent string
		srv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			gotUserAgent = r.Header.Get(pmpht.UserAgentHeader)
			w.WriteHeader(nethttp.StatusOK)
		}))
		DeferCleanup(srv.Close)

		client := GuardedHTTPClient(&nethttp.Client{}, 5*time.Second)

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, srv.URL, nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := client.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.Body.Close()).To(Succeed())

		Expect(gotUserAgent).To(Equal(pmpht.UserAgent))
		Expect(req.Header.Get(pmpht.UserAgentHeader)).To(BeEmpty(), "incoming request must not be mutated")
	})

	It("is sent on requests through a non-*http.Client Doer", func() {
		base := &fakeDoer{resp: &nethttp.Response{
			StatusCode: nethttp.StatusOK,
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(nethttp.Header),
		}}
		client := GuardedHTTPClient(base, 5*time.Second)

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, "https://example.test/x", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := client.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.Body.Close()).To(Succeed())

		Expect(base.lastReq.Header.Get(pmpht.UserAgentHeader)).To(Equal(pmpht.UserAgent))
		Expect(req.Header.Get(pmpht.UserAgentHeader)).To(BeEmpty(), "incoming request must not be mutated")
	})

	It("does not override an explicitly provided User-Agent", func() {
		var gotUserAgent string
		srv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			gotUserAgent = r.Header.Get(pmpht.UserAgentHeader)
			w.WriteHeader(nethttp.StatusOK)
		}))
		DeferCleanup(srv.Close)

		client := GuardedHTTPClient(nethttp.DefaultClient, 5*time.Second)

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, srv.URL, nil)
		Expect(err).NotTo(HaveOccurred())
		req.Header.Set(pmpht.UserAgentHeader, "custom-agent/1.0")

		resp, err := client.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.Body.Close()).To(Succeed())

		Expect(gotUserAgent).To(Equal("custom-agent/1.0"))
	})
})

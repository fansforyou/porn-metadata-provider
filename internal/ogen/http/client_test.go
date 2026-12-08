package http

import (
	"context"
	"errors"
	"io"
	nethttp "net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	pmphttp "github.com/fansforyou/porn-metadata-provider/internal/http"
)

type fakeDoer struct {
	resp    *nethttp.Response
	err     error
	lastReq *nethttp.Request
}

func (f *fakeDoer) Do(req *nethttp.Request) (*nethttp.Response, error) {
	f.lastReq = req
	return f.resp, f.err
}

type fakeRoundTripper struct {
	resp    *nethttp.Response
	err     error
	lastReq *nethttp.Request
}

func (f *fakeRoundTripper) RoundTrip(req *nethttp.Request) (*nethttp.Response, error) {
	f.lastReq = req
	return f.resp, f.err
}

type trackingReadCloser struct {
	reader io.Reader
	closed bool
}

func (b *trackingReadCloser) Read(p []byte) (int, error) {
	if b.reader == nil {
		return 0, io.EOF
	}
	return b.reader.Read(p)
}

func (b *trackingReadCloser) Close() error {
	b.closed = true
	return nil
}

var _ = Describe("GuardedHTTPClient", func() {
	It("clones an *http.Client and applies 404 transport", func() {
		upstream := &trackingReadCloser{reader: strings.NewReader("<html>not found</html>")}
		baseTransport := &fakeRoundTripper{resp: &nethttp.Response{
			StatusCode: nethttp.StatusNotFound,
			Body:       upstream,
			Header:     nethttp.Header{"Content-Type": []string{"text/html"}},
		}}
		original := &nethttp.Client{
			Timeout:   10 * time.Second,
			Transport: baseTransport,
		}

		got := GuardedHTTPClient(original, 3*time.Second)

		Expect(got).NotTo(BeIdenticalTo(original))
		_, ok := got.(pmphttp.UserAgentDoer)
		Expect(ok).To(BeTrue())

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, "https://example.test/missing", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := got.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.StatusCode).To(Equal(nethttp.StatusNotFound))
		Expect(resp.Header.Get("Content-Type")).To(Equal("application/json"))

		body, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(body)).To(Equal(`{"message":"not found"}`))
		Expect(resp.Body.Close()).To(Succeed())
		Expect(upstream.closed).To(BeTrue())

		// Original is not mutated.
		Expect(original.Timeout).To(Equal(10 * time.Second))
		Expect(original.Transport).To(BeIdenticalTo(baseTransport))
	})

	It("accepts a client with nil transport", func() {
		original := &nethttp.Client{}

		got := GuardedHTTPClient(original, 5*time.Second)

		_, ok := got.(pmphttp.UserAgentDoer)
		Expect(ok).To(BeTrue())
		Expect(original.Transport).To(BeNil())
	})

	It("clones the default client when given a nil *http.Client", func() {
		var nilClient *nethttp.Client

		got := GuardedHTTPClient(nilClient, 7*time.Second)

		_, ok := got.(pmphttp.UserAgentDoer)
		Expect(ok).To(BeTrue())
	})

	It("wraps a non-*http.Client Doer", func() {
		base := &fakeDoer{resp: &nethttp.Response{
			StatusCode: nethttp.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
			Header:     make(nethttp.Header),
		}}
		got := GuardedHTTPClient(base, 2*time.Second)

		_, ok := got.(pmphttp.UserAgentDoer)
		Expect(ok).To(BeTrue())

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, "https://example.test/x", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := got.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.Body.Close()).To(Succeed())

		Expect(base.lastReq.Header.Get(pmphttp.UserAgentHeader)).To(Equal(pmphttp.UserAgent))
	})
})

var _ = Describe("guardedClient", func() {
	It("applies a timeout and cancels it when the body is closed", func() {
		body := &trackingReadCloser{reader: strings.NewReader("ok")}
		base := &fakeDoer{resp: &nethttp.Response{
			StatusCode: nethttp.StatusOK,
			Body:       body,
			Header:     make(nethttp.Header),
		}}
		client := guardedClient{base: base, timeout: 5 * time.Second}

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, "https://example.test/x", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := client.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp).NotTo(BeNil())

		Expect(base.lastReq).NotTo(BeNil())
		deadline, ok := base.lastReq.Context().Deadline()
		Expect(ok).To(BeTrue())
		Expect(deadline).NotTo(BeZero())

		// Context is still active while body is open.
		Expect(base.lastReq.Context().Err()).NotTo(HaveOccurred())

		Expect(resp.Body.Close()).To(Succeed())
		Expect(body.closed).To(BeTrue())
		Expect(base.lastReq.Context().Err()).To(MatchError(context.Canceled))
	})

	It("cancels the timeout and returns the error when the base client fails", func() {
		baseErr := errors.New("boom")
		base := &fakeDoer{err: baseErr}
		client := guardedClient{base: base, timeout: 5 * time.Second}

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, "https://example.test/x", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := client.Do(req)
		Expect(err).To(MatchError(baseErr))
		Expect(resp).To(BeNil())
		Expect(base.lastReq).NotTo(BeNil())
		Expect(base.lastReq.Context().Err()).To(MatchError(context.Canceled))
	})

	It("normalizes 404 responses and keeps the body readable", func() {
		upstream := &trackingReadCloser{reader: strings.NewReader("<html>not found</html>")}
		base := &fakeDoer{resp: &nethttp.Response{
			StatusCode: nethttp.StatusNotFound,
			Body:       upstream,
			Header: nethttp.Header{
				"Content-Type":     []string{"text/html"},
				"Content-Encoding": []string{"gzip"},
			},
		}}
		client := guardedClient{base: base, timeout: 5 * time.Second}

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, "https://example.test/missing", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := client.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.StatusCode).To(Equal(nethttp.StatusNotFound))
		Expect(resp.Header.Get("Content-Type")).To(Equal("application/json"))
		Expect(resp.Header.Get("Content-Encoding")).To(BeEmpty())

		got, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(`{"message":"not found"}`))
		Expect(resp.Body.Close()).To(Succeed())
		Expect(upstream.closed).To(BeTrue())
		Expect(base.lastReq.Context().Err()).To(MatchError(context.Canceled))
	})

	It("cancels the timeout when the response has no body", func() {
		base := &fakeDoer{resp: &nethttp.Response{
			StatusCode: nethttp.StatusNoContent,
			Header:     make(nethttp.Header),
		}}
		client := guardedClient{base: base, timeout: 5 * time.Second}

		req, err := nethttp.NewRequestWithContext(context.Background(), nethttp.MethodGet, "https://example.test/x", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := client.Do(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp).NotTo(BeNil())
		Expect(resp.Body).To(BeNil())
		Expect(base.lastReq.Context().Err()).To(MatchError(context.Canceled))
	})
})

var _ = Describe("notFoundTransport", func() {
	It("normalizes 404 responses from the base transport", func() {
		upstream := &trackingReadCloser{reader: strings.NewReader("nope")}
		base := &fakeRoundTripper{resp: &nethttp.Response{
			StatusCode: nethttp.StatusNotFound,
			Body:       upstream,
			Header:     nethttp.Header{"Content-Type": []string{"text/plain"}},
		}}
		tr := notFoundTransport{base: base}

		req, err := nethttp.NewRequest(nethttp.MethodGet, "https://example.test/missing", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := tr.RoundTrip(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.StatusCode).To(Equal(nethttp.StatusNotFound))
		Expect(resp.Header.Get("Content-Type")).To(Equal("application/json"))

		got, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(`{"message":"not found"}`))
		Expect(upstream.closed).To(BeTrue())
	})

	It("passes through non-404 responses unchanged", func() {
		body := io.NopCloser(strings.NewReader("ok"))
		base := &fakeRoundTripper{resp: &nethttp.Response{
			StatusCode: nethttp.StatusOK,
			Body:       body,
			Header:     nethttp.Header{"Content-Type": []string{"text/plain"}},
		}}
		tr := notFoundTransport{base: base}

		req, err := nethttp.NewRequest(nethttp.MethodGet, "https://example.test/ok", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := tr.RoundTrip(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.StatusCode).To(Equal(nethttp.StatusOK))
		Expect(resp.Header.Get("Content-Type")).To(Equal("text/plain"))
		got, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal("ok"))
	})

	It("returns base transport errors", func() {
		baseErr := errors.New("dial failed")
		base := &fakeRoundTripper{err: baseErr}
		tr := notFoundTransport{base: base}

		req, err := nethttp.NewRequest(nethttp.MethodGet, "https://example.test/x", nil)
		Expect(err).NotTo(HaveOccurred())

		resp, err := tr.RoundTrip(req)
		Expect(err).To(MatchError(baseErr))
		Expect(resp).To(BeNil())
	})
})

var _ = Describe("normalizeNotFound", func() {
	It("does nothing for nil responses", func() {
		Expect(func() { normalizeNotFound(nil) }).NotTo(Panic())
	})

	It("does nothing for non-404 responses", func() {
		body := io.NopCloser(strings.NewReader("hello"))
		resp := &nethttp.Response{
			StatusCode: nethttp.StatusOK,
			Body:       body,
			Header:     nethttp.Header{"Content-Type": []string{"text/plain"}},
		}

		normalizeNotFound(resp)

		Expect(resp.StatusCode).To(Equal(nethttp.StatusOK))
		Expect(resp.Header.Get("Content-Type")).To(Equal("text/plain"))
		got, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal("hello"))
	})

	It("rewrites a 404 response to a JSON body", func() {
		upstream := &trackingReadCloser{reader: strings.NewReader("<html>missing</html>")}
		resp := &nethttp.Response{
			StatusCode:       nethttp.StatusNotFound,
			Body:             upstream,
			Header:           nethttp.Header{"Content-Type": []string{"text/html"}, "Content-Encoding": []string{"gzip"}, "Transfer-Encoding": []string{"chunked"}},
			TransferEncoding: []string{"chunked"},
			Uncompressed:     true,
		}

		normalizeNotFound(resp)

		Expect(upstream.closed).To(BeTrue())
		Expect(resp.StatusCode).To(Equal(nethttp.StatusNotFound))
		Expect(resp.Header.Get("Content-Type")).To(Equal("application/json"))
		Expect(resp.Header.Get("Content-Encoding")).To(BeEmpty())
		Expect(resp.Header.Get("Transfer-Encoding")).To(BeEmpty())
		Expect(resp.Header.Get("Content-Length")).To(Equal("23"))
		Expect(resp.ContentLength).To(Equal(int64(23)))
		Expect(resp.TransferEncoding).To(BeNil())
		Expect(resp.Uncompressed).To(BeFalse())

		got, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(`{"message":"not found"}`))
	})

	It("handles a 404 response with a nil body", func() {
		resp := &nethttp.Response{
			StatusCode: nethttp.StatusNotFound,
			Header:     make(nethttp.Header),
		}

		normalizeNotFound(resp)

		Expect(resp.Header.Get("Content-Type")).To(Equal("application/json"))
		got, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(`{"message":"not found"}`))
	})

	It("handles a 404 response with nil headers", func() {
		resp := &nethttp.Response{
			StatusCode: nethttp.StatusNotFound,
			Body:       io.NopCloser(strings.NewReader("x")),
		}

		Expect(func() { normalizeNotFound(resp) }).NotTo(Panic())
		got, err := io.ReadAll(resp.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal(`{"message":"not found"}`))
	})
})

var _ = Describe("cancelOnClose", func() {
	It("closes the underlying body and calls cancel", func() {
		body := &trackingReadCloser{reader: strings.NewReader("data")}
		canceled := false
		wrapped := &cancelOnClose{
			ReadCloser: body,
			cancel:     func() { canceled = true },
		}

		got, err := io.ReadAll(wrapped)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(got)).To(Equal("data"))

		Expect(wrapped.Close()).To(Succeed())
		Expect(body.closed).To(BeTrue())
		Expect(canceled).To(BeTrue())
	})
})

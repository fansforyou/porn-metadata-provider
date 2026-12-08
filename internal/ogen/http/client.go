package http

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"time"

	pmpht "github.com/fansforyou/porn-metadata-provider/internal/http"
)

// GuardedHTTPClient applies the source's timeout, 404 normalization, and a
// default User-Agent to client. An *http.Client is cloned so the caller's
// value is not mutated.
func GuardedHTTPClient(client pmpht.Doer, timeout time.Duration) pmpht.Doer {
	if hc, ok := client.(*http.Client); ok {
		if hc == nil {
			hc = http.DefaultClient
		}
		clone := *hc
		clone.Timeout = timeout
		base := clone.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		clone.Transport = notFoundTransport{base: base}

		return pmpht.NewUserAgentDoer(&clone)
	}

	return pmpht.NewUserAgentDoer(guardedClient{base: client, timeout: timeout})
}

// guardedClient adds a timeout and 404 normalization to an http client that is
// not an *http.Client.
type guardedClient struct {
	base    pmpht.Doer
	timeout time.Duration
}

func (c guardedClient) Do(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), c.timeout)
	resp, err := c.base.Do(req.WithContext(ctx))
	if err != nil {
		cancel()

		return nil, err
	}
	normalizeNotFound(resp)
	if resp.Body == nil {
		cancel()

		return resp, nil
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}

	return resp, nil
}

// cancelOnClose releases the request timeout once the response body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()

	return err
}

// notFoundTransport rewrites HTTP 404 responses to a JSON body that the
// generated client can decode into a not-found result.
type notFoundTransport struct{ base http.RoundTripper }

func (t notFoundTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	normalizeNotFound(resp)

	return resp, nil
}

// normalizeNotFound makes a 404 body decodable regardless of the upstream
// content type.
func normalizeNotFound(resp *http.Response) {
	if resp == nil || resp.StatusCode != http.StatusNotFound {
		return
	}
	body := []byte(`{"message":"not found"}`)
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.TransferEncoding = nil
	resp.Uncompressed = false
	if resp.Header != nil {
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Transfer-Encoding")
		resp.Header.Set("Content-Type", "application/json")
		resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
}

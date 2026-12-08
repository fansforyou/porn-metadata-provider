package http

import "net/http"

// UserAgentHeader is the header used to identify this client to servers.
const UserAgentHeader = "User-Agent"

// UserAgent is sent on all outbound HTTP communications.
const UserAgent = "fansforyou-porn-metadata-provider"

// UserAgentDoer decorates another Doer, adding a default User-Agent header to
// requests that do not already carry one. The incoming request is not mutated.
type UserAgentDoer struct {
	// Inner receives the request after User-Agent has been added.
	Inner Doer
}

// NewUserAgentDoer wraps inner so every outbound request carries a User-Agent.
func NewUserAgentDoer(inner Doer) Doer {
	return UserAgentDoer{Inner: inner}
}

// Do implements Doer.
func (d UserAgentDoer) Do(req *http.Request) (*http.Response, error) {
	return d.Inner.Do(withUserAgent(req))
}

// withUserAgent returns req unchanged when it already carries a User-Agent;
// otherwise it returns a copy with the default User-Agent set.
func withUserAgent(req *http.Request) *http.Request {
	if req == nil {
		return req
	}
	if req.Header.Get(UserAgentHeader) != "" {
		return req
	}

	cloned := req.Clone(req.Context())
	if cloned.Header == nil {
		cloned.Header = make(http.Header)
	}
	cloned.Header.Set(UserAgentHeader, UserAgent)

	return cloned
}

package http

import "net/http"

// Doer is an executor of an HTTP request.
type Doer interface {
	// Do executes the given HTTP request.
	Do(*http.Request) (*http.Response, error)
}

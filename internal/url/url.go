// Package url contains shared URL parsing helpers.
package url

import (
	"net/url"
	"strings"
)

// URLPtr parses raw into an absolute URL. Nil is returned when raw is empty,
// unparseable, or not absolute (scheme and host required).
func URLPtr(raw string) *url.URL {
	u, _ := URLPtrChecked(raw)

	return u
}

// URLPtrChecked parses raw into an absolute URL. A nil URL is returned with a
// reason when raw is empty, unparseable, or not an absolute URL.
func URLPtrChecked(raw string) (*url.URL, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "empty"
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, "parse_error: " + err.Error()
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, "not_absolute_url"
	}

	return u, ""
}

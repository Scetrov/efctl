// Package httpendpoint handles operator-configured HTTP endpoints.
package httpendpoint

import (
	"fmt"
	"net/http"
	"net/url"
)

// Parse accepts operator-selected HTTP(S) endpoints, including local services.
// It is not an SSRF allowlist and must not be used to authorize untrusted URLs.
func Parse(endpoint string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("invalid endpoint URL scheme: only http:// and https:// are allowed")
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("invalid endpoint URL: missing host")
	}
	if u.User != nil {
		return nil, fmt.Errorf("invalid endpoint URL: credentials are not allowed")
	}
	return u, nil
}

// WithoutRedirects returns a client copy that does not contact redirect targets.
func WithoutRedirects(client *http.Client) *http.Client {
	copy := *client
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}

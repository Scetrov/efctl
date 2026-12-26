package httpendpoint

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	for _, endpoint := range []string{"http://localhost:9000", "http://127.0.0.1", "http://[::1]", "https://example.com", "http://10.0.0.1"} {
		t.Run(endpoint, func(t *testing.T) {
			_, err := Parse(endpoint)
			require.NoError(t, err)
		})
	}
	for _, endpoint := range []string{"ftp://example.com", "http:///path", "http://user:secret@example.com", "http://user:secret@%zz"} {
		t.Run(endpoint, func(t *testing.T) {
			_, err := Parse(endpoint)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "secret")
		})
	}
}

func TestWithoutRedirects(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var reached bool
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
			defer target.Close()
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, code) }))
			defer source.Close()
			resp, err := WithoutRedirects(http.DefaultClient).Get(source.URL)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, code, resp.StatusCode)
			assert.False(t, reached)
		})
	}
}

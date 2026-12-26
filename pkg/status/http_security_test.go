package status

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRPCCall_RejectsURLCredentials(t *testing.T) {
	var reached bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer server.Close()
	endpoint := "http://user:secret@" + server.Listener.Addr().String()
	var result string
	err := rpcCall(http.DefaultClient, endpoint, "{}", &result)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
	assert.False(t, reached)
}

func TestRPCCall_DoesNotFollowRedirect(t *testing.T) {
	var reached bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	var result string
	err := rpcCall(http.DefaultClient, source.URL, "{}", &result)
	require.Error(t, err)
	assert.False(t, reached)
}

func TestRPCCall_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		_, _ = w.Write([]byte(`{"result":"42"}`))
	}))
	defer server.Close()
	var result string
	require.NoError(t, rpcCall(http.DefaultClient, server.URL, "{}", &result))
	assert.Equal(t, "42", result)
}

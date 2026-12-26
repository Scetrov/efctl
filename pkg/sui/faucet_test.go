package sui

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestFaucet_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/gas", r.URL.Path)
		assert.Equal(t, http.MethodPost, r.Method)
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	require.NoError(t, RequestFaucet(server.URL, "0x123"))
}

func TestRequestFaucet_AppendsGasToPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/faucet/gas", r.URL.Path)
		assert.Equal(t, "1", r.URL.Query().Get("version"))
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	require.NoError(t, RequestFaucet(server.URL+"/faucet/?version=1", "0x123"))
}

func TestRequestFaucet_RejectsURLCredentials(t *testing.T) {
	var reached bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer server.Close()
	endpoint := "http://user:secret@" + server.Listener.Addr().String()
	err := RequestFaucet(endpoint, "0x123")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
	assert.False(t, reached)
}

func TestRequestFaucet_DoesNotFollowRedirect(t *testing.T) {
	var reached bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true; w.WriteHeader(http.StatusCreated) }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	err := RequestFaucet(source.URL, "0x123")
	require.Error(t, err)
	assert.False(t, reached)
}

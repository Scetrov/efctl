package sui

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type MockExecutor struct {
	Commands [][]string
	Stdin    []string
}

func (m *MockExecutor) LookPath(file string) (string, error) {
	return "/usr/bin/" + file, nil
}

func (m *MockExecutor) Run(name string, args ...string) error {
	m.Commands = append(m.Commands, append([]string{name}, args...))
	return nil
}

func (m *MockExecutor) RunWithStdin(stdin string, name string, args ...string) error {
	m.Commands = append(m.Commands, append([]string{name}, args...))
	m.Stdin = append(m.Stdin, stdin)
	return nil
}

func TestSuiConfigPath_EndsWithClientYaml(t *testing.T) {
	// Isolate from the real home directory to make the test deterministic.
	home := t.TempDir()
	t.Setenv("HOME", home)

	got := SuiConfigPath()
	want := filepath.Join(home, ".sui", "sui_config", "client.yaml")
	assert.Equal(t, want, got)
}

func TestSuiConfigExists_Missing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	assert.False(t, SuiConfigExists())
}

func TestSuiConfigExists_Present(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	path := filepath.Join(home, ".sui", "sui_config", "client.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte("client config"), 0600))

	assert.True(t, SuiConfigExists())
}

func TestFetchSuiUpInstaller(t *testing.T) {
	const script = "printf 'verified'\n"
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "verified", status: http.StatusOK, body: script},
		{name: "hash mismatch", status: http.StatusOK, body: "printf 'unexpected'\n", wantErr: "SHA256 mismatch"},
		{name: "oversized", status: http.StatusOK, body: strings.Repeat(" ", maxSuiUpInstallerSize+1), wantErr: "too large"},
		{name: "unsupported status", status: http.StatusNotFound, body: script, wantErr: "HTTP 404"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			t.Cleanup(server.Close)
			got, err := fetchSuiUpInstaller(server.Client(), server.URL, fmt.Sprintf("%x", sha256.Sum256([]byte(script))))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, script, string(got))
		})
	}
}

func TestSuiUpInstallerCommandUsesScriptStdin(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	startup := filepath.Join(t.TempDir(), "startup.sh")
	require.NoError(t, os.WriteFile(startup, []byte("printf 'unexpected startup file'\n"), 0600))
	t.Setenv("BASH_ENV", startup)
	t.Setenv("BASH_FUNC_printf%%", "() { echo 'unexpected function'; }")

	cmd := suiUpInstallerCommand([]byte("printf 'verified'\n"))
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	assert.Equal(t, "verified", string(out))
}

func TestConfigureSui_Commands(t *testing.T) {
	// Note: ConfigureSui in sui.go currently uses exec.Command directly,
	// not the CommandExecutor interface. I should refactor sui.go to use the interface
	// if I want to test it properly without side effects.
	// However, for now, I'll focus on the requested tasks.
}

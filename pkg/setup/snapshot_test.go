package setup

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrepareSnapshotWorkflow(t *testing.T) {
	workspace := t.TempDir()
	source := filepath.Join(workspace, "builder-scaffold", "examples", "localnet")
	require.NoError(t, os.MkdirAll(source, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(source, "localnet.ts"), []byte("upstream script"), 0644))
	compose := "name: frontier-localnet\nservices:\n  postgres:\n    image: postgres:16\n  sui:\n    container_name: frontier-localnet\n    ports:\n      - 9000:9000 # RPC\n      - 9123:9123 # faucet\n      - 9125:9125 # GraphQL\n"
	require.NoError(t, os.WriteFile(filepath.Join(source, "compose.yaml"), []byte(compose), 0644))

	digests := testSnapshotDigests("upstream script", compose)
	root, err := prepareSnapshotWorkflow(workspace, "127.0.0.1", digests)
	require.NoError(t, err)
	actual, err := os.ReadFile(filepath.Join(root, "localnet", "compose.yaml"))
	require.NoError(t, err)
	for _, port := range []string{"9000", "9123", "9125"} {
		require.Contains(t, string(actual), `"127.0.0.1:`+port+`:`+port+`"`)
	}
	image, err := os.ReadFile(filepath.Join(root, "world.env"))
	require.NoError(t, err)
	require.Equal(t, "WORLD_IMAGE=ghcr.io/evefrontier/world-contracts@sha256:e754059f68cb2d0b0e96976667e8c1b26e6b8df13c04b598a4e42f3062df6152\n", string(image))
	require.Contains(t, string(actual), "name: "+snapshotProject(root))
	require.Contains(t, string(actual), "container_name: frontier-localnet")
	require.Contains(t, string(actual), "docker.io/library/postgres@sha256:")
	_, err = prepareSnapshotWorkflow(workspace, "127.0.0.1", upstreamSnapshot)
	require.ErrorContains(t, err, "unrecognized upstream snapshot launcher")
	original, err := os.ReadFile(filepath.Join(source, "compose.yaml"))
	require.NoError(t, err)
	require.Equal(t, compose, string(original))
}

func TestPrepareSnapshotWorkflowRejectsUnexpectedCompose(t *testing.T) {
	workspace := t.TempDir()
	source := filepath.Join(workspace, "builder-scaffold", "examples", "localnet")
	require.NoError(t, os.MkdirAll(source, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(source, "localnet.ts"), []byte("script"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(source, "compose.yaml"), []byte("ports: []"), 0644))
	_, err := prepareSnapshotWorkflow(workspace, "127.0.0.1", testSnapshotDigests("script", "ports: []"))
	require.ErrorContains(t, err, "unexpected upstream snapshot compose")
}

func TestSnapshotLifecycle(t *testing.T) {
	workspace := t.TempDir()
	source := filepath.Join(workspace, "builder-scaffold", "examples", "localnet")
	require.NoError(t, os.MkdirAll(source, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(source, "localnet.ts"), []byte("script"), 0644))
	compose := "name: frontier-localnet\nimage: postgres:16\nports:\n  - 9000:9000\n  - 9123:9123\n  - 9125:9125\n"
	require.NoError(t, os.WriteFile(filepath.Join(source, "compose.yaml"), []byte(compose), 0644))
	digests := testSnapshotDigests("script", compose)
	bin := filepath.Join(workspace, "bin")
	require.NoError(t, os.Mkdir(bin, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\ntest \"$COMPOSE_PROJECT_NAME\" = \"$TEST_SNAPSHOT_PROJECT\"\n"), 0755))
	base := `#!/bin/sh
case "$1 $2" in
  'container ls') printf '%s\n' "${TEST_SNAPSHOT_ID}";;
  'container inspect') printf '%s\n' "${TEST_SNAPSHOT_OWNER:-$TEST_SNAPSHOT_PROJECT}";;
  'compose -p') test "$3" = "${TEST_SNAPSHOT_PROJECT}" && test "$6 $7" = 'down --volumes';;
  *) exit 1;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(base), 0755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("COMPOSE_PROJECT_NAME", "unrelated")
	t.Setenv("TEST_SNAPSHOT_PROJECT", snapshotProject(SnapshotRoot(workspace)))
	t.Setenv("TEST_SNAPSHOT_ID", "owned-container")
	require.NoError(t, startSnapshot(workspace, "127.0.0.1", digests))
	require.True(t, SnapshotStarted(workspace))
	id, err := SnapshotContainerID(workspace)
	require.NoError(t, err)
	require.Equal(t, "owned-container", id)
	require.NoError(t, VerifySnapshotOwnership(workspace))
	t.Setenv("TEST_SNAPSHOT_OWNER", "another-project")
	require.ErrorContains(t, VerifySnapshotOwnership(workspace), "belongs to another workspace")
	require.ErrorContains(t, StopSnapshot(workspace), "refusing cleanup")
	t.Setenv("TEST_SNAPSHOT_OWNER", "")
	require.ErrorContains(t, startSnapshot(workspace, "127.0.0.1", digests), "already belongs")
	t.Setenv("TEST_SNAPSHOT_ID", "different-container")
	require.ErrorContains(t, StopSnapshot(workspace), "refusing cleanup")
	require.True(t, SnapshotStarted(workspace))
	t.Setenv("TEST_SNAPSHOT_ID", "owned-container")
	require.NoError(t, StopSnapshot(workspace))
	require.False(t, SnapshotStarted(workspace))

	// A failed launch can leave this workspace's PostgreSQL service/volume behind.
	require.NoError(t, os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\nexit 1\n"), 0755))
	t.Setenv("TEST_SNAPSHOT_ID", "")
	require.ErrorContains(t, startSnapshot(workspace, "127.0.0.1", digests), "upstream snapshot start failed")
	require.True(t, SnapshotStarted(workspace))
	require.Error(t, VerifySnapshotOwnership(workspace))
	require.NoError(t, StopSnapshot(workspace))
	require.False(t, SnapshotStarted(workspace))
}

func testSnapshotDigests(script, compose string) snapshotDigests {
	return snapshotDigests{fmt.Sprintf("%x", sha256.Sum256([]byte(script))), fmt.Sprintf("%x", sha256.Sum256([]byte(compose)))}
}

func TestSnapshotWorkflowSelection(t *testing.T) {
	require.True(t, IsSnapshotRef("v1.1.32"))
	require.False(t, IsSnapshotRef("v0.0.31"))
	require.False(t, IsSnapshotRef(strings.ToUpper("v1.1.32")))
}

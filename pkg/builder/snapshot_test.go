package builder

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"efctl/pkg/setup"

	"github.com/stretchr/testify/require"
)

func TestInitExtensionEnvRejectsSnapshotBeforeModifyingDeployments(t *testing.T) {
	workspace := t.TempDir()
	marker := setup.SnapshotRoot(workspace)
	require.NoError(t, os.MkdirAll(marker, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(marker, "container-id"), []byte("id"), 0600))
	deployment := filepath.Join(workspace, "builder-scaffold", "deployments", "localnet")
	require.NoError(t, os.MkdirAll(deployment, 0755))
	file := filepath.Join(deployment, "keep")
	require.NoError(t, os.WriteFile(file, []byte("keep"), 0644))
	require.ErrorContains(t, InitExtensionEnv(workspace, "localnet"), "snapshot")
	require.FileExists(t, file)
}

func TestInitSnapshotExtensionEnvRequiresOwnedLocalnet(t *testing.T) {
	workspace := t.TempDir()
	require.ErrorContains(t, InitSnapshotExtensionEnv(workspace, "testnet"), "only supports localnet")
	require.ErrorContains(t, InitSnapshotExtensionEnv(workspace, "localnet"), "run efctl env up first")
	require.NoDirExists(t, filepath.Join(workspace, "builder-scaffold"))
}

func TestInitSnapshotExtensionEnvKeepsOwnedSnapshotAndLegacyFiles(t *testing.T) {
	workspace, root, id := snapshotExtensionFixture(t)
	bin := filepath.Join(workspace, "bin")
	require.NoError(t, os.Mkdir(bin, 0700))
	const docker = `#!/bin/sh
case "$1 $2" in
  'container ls') printf '%s\n' "$SNAPSHOT_ID";;
  'container inspect') printf '%s\n' "$SNAPSHOT_PROJECT";;
  *) exit 1;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(docker), 0700))
	canonicalRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	digest := sha256.Sum256([]byte(canonicalRoot))
	t.Setenv("PATH", bin)
	t.Setenv("SNAPSHOT_PROJECT", fmt.Sprintf("efctl-snapshot-%x", digest[:12]))
	t.Setenv("SNAPSHOT_ID", id)

	legacyEnv := filepath.Join(workspace, "builder-scaffold", ".env")
	require.NoError(t, os.WriteFile(legacyEnv, []byte("KEEP=legacy\n"), 0600))
	require.NoError(t, InitSnapshotExtensionEnv(workspace, "localnet"))
	require.NoDirExists(t, filepath.Join(workspace, "builder-scaffold", "deployments"))
	data, err := os.ReadFile(legacyEnv)
	require.NoError(t, err)
	require.Equal(t, "KEEP=legacy\n", string(data))
	data, err = os.ReadFile(filepath.Join(root, "container-id"))
	require.NoError(t, err)
	require.Equal(t, id+"\n", string(data))
}

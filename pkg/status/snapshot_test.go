package status

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGatherSnapshotWorld(t *testing.T) {
	workspace := t.TempDir()
	dir := filepath.Join(workspace, ".efctl", "snapshot", "vendor", "localnet")
	require.NoError(t, os.MkdirAll(dir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "world.json"), []byte(`{"packages":{"core":{"publishedAt":"0x123"}},"sharedObjects":{"objectRegistry":{"id":"0x456"}}}`), 0644))
	world, err := GatherSnapshotWorld(workspace)
	require.NoError(t, err)
	require.Equal(t, "0x123", world.PackageID)
	require.Equal(t, "0x456", world.Objects["objectRegistry"])
}

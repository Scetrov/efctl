package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"efctl/pkg/setup"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/require"
)

func TestSnapshotDashboardUsesSnapshotServices(t *testing.T) {
	workspace := t.TempDir()
	root := setup.SnapshotRoot(workspace)
	require.NoError(t, os.MkdirAll(root, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "container-id"), []byte("snapshot-id"), 0600))

	m := initialModel("podman", workspace)
	require.Equal(t, "docker", m.engine)
	require.True(t, m.isGraphQLEnabled())
	require.Equal(t, 1, m.serviceRowCount())
	require.Contains(t, m.renderContainerContent(), "frontier-localnet")
	require.NotContains(t, m.renderContainerContent(), "database")
	_, command := m.handleMainKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	require.Nil(t, command, "must not start the legacy frontend")
}

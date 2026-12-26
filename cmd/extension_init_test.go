package cmd

import (
	"testing"

	"efctl/pkg/config"

	"github.com/stretchr/testify/require"
)

func TestExtensionInitCommandSnapshot(t *testing.T) {
	oldWS, oldNetwork, oldConfig := workspacePath, envNetwork, config.Loaded
	workspacePath, envNetwork = t.TempDir(), "localnet"
	config.Loaded = &config.Config{WorldContractsRef: "v1.1.32"}
	t.Cleanup(func() { workspacePath, envNetwork, config.Loaded = oldWS, oldNetwork, oldConfig })
	require.ErrorContains(t, extensionInitCmd.RunE(extensionInitCmd, nil), "run efctl env up first")
}

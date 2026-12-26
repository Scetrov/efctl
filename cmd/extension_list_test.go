package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"efctl/pkg/config"

	"github.com/pterm/pterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtensionListCommand(t *testing.T) {
	workspace := t.TempDir()

	// Set up a mock extension
	contractDir := filepath.Join(workspace, "builder-scaffold", "move-contracts", "test_ext")
	require.NoError(t, os.MkdirAll(contractDir, 0750))
	require.NoError(t, os.WriteFile(filepath.Join(contractDir, "Move.toml"), []byte("[package]\nname = \"test_ext\"\n\n[dependencies]\nworld = { local = \"../../../world-contracts/contracts/world\" }\n"), 0600))

	// Backup and set workspacePath
	oldWS := workspacePath
	workspacePath = workspace
	defer func() { workspacePath = oldWS }()

	// Capture stdout and pterm
	oldStdout := os.Stdout
	oldStderr := os.Stderr
	r, w, _ := os.Pipe()
	os.Stdout = w
	os.Stderr = w
	pterm.SetDefaultOutput(w)
	defer func() {
		os.Stdout = oldStdout
		os.Stderr = oldStderr
		pterm.SetDefaultOutput(oldStdout)
	}()

	rootCmd.SetArgs([]string{"env", "extension", "list"})
	err := rootCmd.Execute()
	require.NoError(t, err)

	w.Close()
	os.Stdout = oldStdout
	var buf bytes.Buffer
	buf.ReadFrom(r)
	output := buf.String()

	assert.Contains(t, output, "CONTAINER PATH")
	assert.Contains(t, output, "LOCAL PATH")
	assert.Contains(t, output, "builder-scaffold/move-contracts/test_ext")
}

func TestExtensionListCommandSnapshot(t *testing.T) {
	workspace := t.TempDir()
	oldWS, oldConfig := workspacePath, config.Loaded
	workspacePath, config.Loaded = workspace, &config.Config{WorldContractsRef: "v1.1.32"}
	t.Cleanup(func() { workspacePath, config.Loaded = oldWS, oldConfig })
	example := "builder-scaffold/examples/trading-post/move/trade"
	legacy := "builder-scaffold/move-contracts/legacy"
	for _, rel := range []string{example, legacy} {
		dir := filepath.Join(workspace, rel)
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Move.toml"), []byte(`world = { local = "../../../world-contracts/contracts/world" }`), 0600))
	}
	t.Setenv("PATH", "")
	var output bytes.Buffer
	extensionListCmd.SetOut(&output)
	t.Cleanup(func() { extensionListCmd.SetOut(nil) })
	require.NoError(t, extensionListCmd.RunE(extensionListCmd, nil))
	assert.Contains(t, output.String(), example)
	assert.Contains(t, output.String(), "/scaffold/trading-post/move/trade")
	assert.NotContains(t, output.String(), legacy)
}

func TestExtensionListCommand_Empty(t *testing.T) {
	workspace := t.TempDir()

	// Backup and set workspacePath
	oldWS := workspacePath
	workspacePath = workspace
	defer func() { workspacePath = oldWS }()

	// Capture stdout and pterm
	oldStdout := os.Stdout
	oldStderr := os.Stderr
	r, w, _ := os.Pipe()
	os.Stdout = w
	os.Stderr = w
	pterm.SetDefaultOutput(w)
	defer func() {
		os.Stdout = oldStdout
		os.Stderr = oldStderr
		pterm.SetDefaultOutput(oldStdout)
	}()

	rootCmd.SetArgs([]string{"env", "extension", "list"})
	err := rootCmd.Execute()
	require.NoError(t, err)

	w.Close()
	os.Stdout = oldStdout
	var buf bytes.Buffer
	buf.ReadFrom(r)
	output := buf.String()

	assert.Contains(t, output, "No extensions found in the current workspace.")
}

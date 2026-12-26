package setup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateLegacyWorkflow(t *testing.T) {
	t.Run("missing manifest", func(t *testing.T) {
		workspace := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(workspace, "world-contracts"), 0700))
		require.ErrorContains(t, ValidateLegacyWorkflow(workspace), "read world-contracts package.json")
	})

	for _, tt := range []struct {
		name      string
		manifest  string
		wantError bool
	}{
		{"legacy scripts", `{"scripts":{"deploy-world":"tsx deploy.ts"}}`, false},
		{"new snapshot workflow", `{"scripts":{"build":"sui move build"}}`, true},
		{"malformed manifest", `{`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			workspace := t.TempDir()
			world := filepath.Join(workspace, "world-contracts")
			require.NoError(t, os.MkdirAll(world, 0755))
			require.NoError(t, os.WriteFile(filepath.Join(world, "package.json"), []byte(tt.manifest), 0644))
			err := ValidateLegacyWorkflow(workspace)
			if tt.wantError {
				require.Error(t, err)
				if tt.name == "new snapshot workflow" {
					require.ErrorContains(t, err, "docs/world-contracts-v1.1.32.md")
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

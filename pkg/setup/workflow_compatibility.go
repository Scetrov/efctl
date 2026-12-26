package setup

import (
	"encoding/json"
	"fmt"
	"os"
)

// ValidateLegacyWorkflow checks the deployment entry point before starting containers.
func ValidateLegacyWorkflow(workspace string) error {
	world, err := resolveRepoPath(workspace, "world-contracts")
	if err != nil {
		return err
	}
	repo, err := os.OpenRoot(world)
	if err != nil {
		return fmt.Errorf("open world-contracts checkout: %w", err)
	}
	defer repo.Close()
	data, err := repo.ReadFile("package.json")
	if err != nil {
		return fmt.Errorf("read world-contracts package.json: %w", err)
	}
	var manifest struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("parse world-contracts package.json: %w", err)
	}
	if manifest.Scripts["deploy-world"] == "" {
		return fmt.Errorf("this world-contracts checkout does not support efctl's legacy deployment workflow (missing deploy-world script); for v1.1.32 use the upstream snapshot workflow described in docs/world-contracts-v1.1.32.md")
	}
	return nil
}

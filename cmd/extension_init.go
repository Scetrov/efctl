package cmd

import (
	"fmt"

	"efctl/pkg/builder"
	"efctl/pkg/ui"
	"efctl/pkg/validate"

	"github.com/spf13/cobra"
)

var extensionInitCmd = &cobra.Command{
	Use:        "init",
	Short:      "Initialize the builder-scaffold by copying world artifacts",
	Long:       `Runs Step 6 and 7 of the Builder flow. Copies world artifacts from world-contracts/deployments to builder-scaffold/deployments and configures the builder-scaffold .env file.`,
	Hidden:     true,
	Deprecated: "is redundant as it is now handled automatically by 'efctl env extension publish'",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validate.Network(envNetwork); err != nil {
			return err
		}
		if usesSnapshotExtensions() {
			if err := builder.InitSnapshotExtensionEnv(workspacePath, envNetwork); err != nil {
				return err
			}
			ui.Success.Println("Snapshot extensions are ready; no legacy initialization is needed.")
			return nil
		}

		ui.Info.Println("Initializing builder-scaffold extensions environment...")
		if err := builder.InitExtensionEnv(workspacePath, envNetwork); err != nil {
			return fmt.Errorf("initialization failed: %w", err)
		}
		ui.Success.Println("builder-scaffold successfully initialized.")
		return nil
	},
}

var envNetwork string

func init() {
	extensionInitCmd.Flags().StringVarP(&envNetwork, "network", "n", "localnet", "The network to copy artifacts from (localnet or testnet)")
	// Inherit workspacePath which is set in root.go or typically handled by persistent flags (Wait, is workspacePath global in cmd?)
	extensionInitCmd.Flags().StringVarP(&workspacePath, "workspace", "w", ".", "Path to the workspace directory")
	extensionCmd.AddCommand(extensionInitCmd)
}

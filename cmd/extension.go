package cmd

import (
	"efctl/pkg/builder"
	"efctl/pkg/ui"

	"github.com/spf13/cobra"
)

func usesSnapshotExtensions() bool {
	return builder.UsesSnapshotExtensions(workspacePath)
}

func runSnapshotExtension(cmd *cobra.Command, extensionPath, action string) error {
	result, err := builder.RunSnapshotExtension(cmd.Context(), workspacePath, envNetwork, extensionPath, action)
	if result.Output != "" {
		cmd.Print(result.Output)
	}
	if result.PackageID != "" {
		ui.Info.Printf("BUILDER_PACKAGE_ID = %s\n", result.PackageID)
	}
	if result.ExtensionConfigID != "" {
		ui.Info.Printf("EXTENSION_CONFIG_ID = %s\n", result.ExtensionConfigID)
	}
	return err
}

var extensionCmd = &cobra.Command{
	Use:   "extension",
	Short: "Manage the builder-scaffold extension flow",
	Long:  `The extension command groups operations defined in the EVE Frontier Builder Flow for Docker, such as init and publish.`,
}

func init() {
	// We will attach extension subcommands here
	envCmd.AddCommand(extensionCmd)
}

package cmd

import (
	"fmt"
	"path/filepath"
	"strings"

	"efctl/pkg/builder"
	"efctl/pkg/ui"

	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/spf13/cobra"
)

var extensionListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all available extensions in the workspace",
	Long:  `Scans the current configured workspace for extensions and displays them in a table format showing their container and local paths.`,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		candidates, err := listExtensionCandidates()
		if err != nil {
			return fmt.Errorf("failed to discover extensions: %w", err)
		}

		if len(candidates) == 0 {
			ui.Info.Println("No extensions found in the current workspace.")
			return nil
		}

		t := table.NewWriter()
		t.SetOutputMirror(cmd.OutOrStdout())
		t.AppendHeader(table.Row{"Container Path", "Local Path"})
		t.SetStyle(table.StyleRounded)

		for _, candidate := range candidates {
			// Preserve the legacy /workspace-relative display.
			displayContainer := strings.TrimPrefix(candidate.ContainerPath, "/workspace/")

			// Local path: relative to workspacePath
			relLocal, err := filepath.Rel(workspacePath, candidate.HostPath)
			if err != nil {
				relLocal = candidate.HostPath
			}

			t.AppendRow(table.Row{displayContainer, relLocal})
		}

		t.Render()
		return nil
	},
}

func listExtensionCandidates() ([]builder.PublishCandidate, error) {
	if usesSnapshotExtensions() {
		return builder.DiscoverSnapshotExtensions(workspacePath)
	}
	searchRoots, err := builder.GetPublishSearchRoots(workspacePath)
	if err != nil {
		return nil, fmt.Errorf("get search roots: %w", err)
	}
	return builder.DiscoverPublishCandidates(searchRoots)
}

func init() {
	extensionCmd.AddCommand(extensionListCmd)
}

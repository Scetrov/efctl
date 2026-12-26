package cmd

import (
	"fmt"
	"os"
	"os/exec"

	"efctl/pkg/container"
	"efctl/pkg/setup"
	"efctl/pkg/ui"
	"github.com/spf13/cobra"
)

var envShellCmd = &cobra.Command{
	Use:   "shell",
	Short: "Open a shell inside the running container",
	Long:  `Opens an interactive shell in the local playground or snapshot container.`,
	Run: func(cmd *cobra.Command, args []string) {
		ui.Info.Println("Opening shell in container...")

		if setup.SnapshotStarted(workspacePath) {
			if err := runSnapshotShell(cmd); err != nil {
				ui.Error.Println("Failed to open snapshot shell: " + err.Error())
				os.Exit(1)
			}
			return
		}

		c, err := container.NewClient()
		if err != nil {
			ui.Error.Println("Failed to initialize container client: " + err.Error())
			os.Exit(1)
		}

		if err := c.InteractiveShell(container.ContainerSuiPlayground); err != nil {
			ui.Error.Println(fmt.Sprintf("Failed to open shell: %v", err))
			os.Exit(1)
		}
	},
}

func runSnapshotShell(cmd *cobra.Command) error {
	id, err := setup.SnapshotContainerID(workspacePath)
	if err != nil {
		return err
	}
	shell := exec.CommandContext(cmd.Context(), "docker", "exec", "-it", "--", id, "sh") // #nosec G204 -- Docker supplies the verified container ID
	shell.Stdin, shell.Stdout, shell.Stderr = os.Stdin, os.Stdout, os.Stderr
	return shell.Run()
}

func init() {
	envCmd.AddCommand(envShellCmd)
}

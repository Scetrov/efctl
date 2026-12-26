package cmd

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"efctl/pkg/config"
	"efctl/pkg/container"
	"efctl/pkg/env"
	"efctl/pkg/git"
	"efctl/pkg/setup"
	"efctl/pkg/sui"
	"efctl/pkg/ui"

	"github.com/spf13/cobra"
)

var envUpCmd = &cobra.Command{
	Use:   "up",
	Short: "Bring up the local environment",
	Long:  `Runs check, setup, start, and deploy sequentially to bring up a fully working EVE Frontier Smart Assembly testing environment.`,
	Run: func(cmd *cobra.Command, args []string) {
		// Merge config file values: config provides defaults, CLI flags override
		cfg := config.Loaded
		snapshot := cfg != nil && setup.IsSnapshotRef(cfg.GetWorldContractsRef())
		if setup.SnapshotStarted(workspacePath) {
			ui.Error.Println("This workspace has a snapshot environment. Run efctl env down before starting again.")
			os.Exit(1)
		}
		if cfg != nil {
			if cfg.WithGraphql != nil && !cmd.Flags().Changed("with-graphql") {
				withGraphql = *cfg.WithGraphql
			}
			if cfg.WithFrontend != nil && !cmd.Flags().Changed("with-frontend") {
				withFrontend = *cfg.WithFrontend
			}
		}

		// Inform user if config file wasn't found; features are enabled by default.
		if cfg != nil && !cfg.WasLoaded() {
			ui.Debug.Println("No efctl.yaml config file found. GraphQL and Frontend are enabled by default.")
			ui.Debug.Println("Create efctl.yaml to customize defaults (for example, set with-graphql/with-frontend to false).")
		}

		ui.Info.Println("Checking prerequisites...")
		res := env.CheckPrerequisites()

		if !res.HasNode {
			ui.Error.Println("Node.js is not installed. Please install Node.js >= 20.0.0 to continue.")
			os.Exit(1)
		}
		if strings.HasPrefix(res.NodeVer, "v") {
			parts := strings.Split(res.NodeVer[1:], ".")
			if len(parts) >= 1 {
				major, err := strconv.Atoi(parts[0])
				if err == nil {
					if major < 20 {
						ui.Error.Println("Node.js version must be 20.0.0 or higher. Found: " + res.NodeVer)
						os.Exit(1)
					} else if major != 24 {
						ui.Warn.Println("Node.js version is within range but different from project standard (24.x.x). Found: " + res.NodeVer)
					}
				}
			}
		}

		if snapshot {
			var major, minor, patch int
			if _, err := fmt.Sscanf(res.NodeVer, "v%d.%d.%d", &major, &minor, &patch); err != nil || major < 26 || (major == 26 && (minor < 13 || (minor == 13 && patch < 1))) {
				ui.Error.Println("The upstream snapshot launcher requires Node.js >= 26.13.1. Found: " + res.NodeVer)
				os.Exit(1)
			}
			if err := exec.Command("docker", "compose", "version").Run(); err != nil {
				ui.Error.Println("The upstream snapshot launcher requires the docker command and Docker Compose.")
				os.Exit(1)
			}
		}

		if !res.HasDocker && !res.HasPodman {
			ui.Error.Println("Neither Docker nor Podman is installed. Please install one to continue.")
			os.Exit(1)
		}

		if !snapshot {
			if engine, _ := res.Engine(); engine == "podman" {
				container.CheckPodmanConfig()
			}
		}

		if !res.HasGit {
			ui.Error.Println("Git is not installed.")
			os.Exit(1)
		}
		if !env.IsPortAvailable(9000) {
			ui.Error.Println("Port 9000 is already in use by another process. Please free it up before initializing.")
			os.Exit(1)
		}
		if snapshot {
			for _, port := range []int{9123, 9125} {
				if !env.IsPortAvailable(port) {
					ui.Error.Printf("Snapshot port %d is already in use.\n", port)
					os.Exit(1)
				}
			}
		} else if withGraphql {
			if !env.IsPortAvailable(8000) {
				ui.Error.Println("Port 8000 (GraphQL) is already in use by another process. Please free it up.")
				os.Exit(1)
			}
			if !env.IsPortAvailable(5432) {
				ui.Error.Println("Port 5432 (PostgreSQL) is already in use by another process. Please free it up.")
				os.Exit(1)
			}
		}
		if snapshot && !withGraphql {
			ui.Error.Println("The upstream snapshot requires GraphQL; --with-graphql=false is not supported.")
			os.Exit(1)
		}
		if withFrontend && !snapshot {
			if !env.IsPortAvailable(5173) {
				ui.Error.Println("Port 5173 (Frontend) is already in use by another process. Please free it up.")
				os.Exit(1)
			}
		}

		ui.Info.Println("Setting up workspace...")
		if err := setup.CloneRepositories(git.NewClient(), workspacePath); err != nil {
			ui.Error.Println("Setup failed: " + err.Error())
			ui.Warn.Println("The environment may be partially initialized. It is recommended to run `efctl env down` before trying again.")
			os.Exit(1)
		}

		if snapshot {
			if withFrontend {
				ui.Warn.Println("The upstream snapshot does not start the legacy frontend.")
			}
			if err := setup.StartSnapshot(workspacePath, cfg.GetHost()); err != nil {
				ui.Error.Println("Snapshot start failed: " + err.Error())
				os.Exit(1)
			}
			host := cfg.GetHost()
			ui.Success.Printf("Upstream snapshot is running. RPC: %s; faucet: %s; GraphQL: %s.\n",
				net.JoinHostPort(host, "9000"), net.JoinHostPort(host, "9123"), net.JoinHostPort(host, "9125"))
			return
		}

		if err := setup.ValidateLegacyWorkflow(workspacePath); err != nil {
			ui.Error.Println("Unsupported world-contracts workflow: " + err.Error())
			os.Exit(1)
		}

		ui.Info.Println("Starting environment...")

		c, err := container.NewClientWithNetwork(workspacePath)
		if err != nil {
			ui.Error.Println("Failed to create container client: " + err.Error())
			os.Exit(1)
		}

		if err := setup.StartEnvironment(c, workspacePath, withGraphql, withFrontend); err != nil {
			ui.Error.Println("Start failed: " + err.Error())
			ui.Warn.Println("The environment may be partially initialized. It is recommended to run `efctl env down` before trying again.")
			os.Exit(1)
		}

		ui.Info.Println("Deploying world contracts...")
		if err := setup.DeployWorld(c, workspacePath); err != nil {
			ui.Error.Println("Deployment failed: " + err.Error())
			ui.Warn.Println("The environment may be partially initialized. It is recommended to run `efctl env down` before trying again.")
			os.Exit(1)
		}

		if sui.IsSuiInstalled() {
			if err := sui.ConfigureSui(workspacePath); err != nil {
				ui.Warn.Println("Sui client configuration failed: " + err.Error())
			} else {
				ui.Info.Println("Sui client has been configured for this environment.")
				fmt.Println("Try running these commands to test:")
				fmt.Println("  sui client active-env")
				fmt.Println("  sui client addresses")
				fmt.Println()
			}
		}

		setup.PrintDeploymentSummary(workspacePath)

		if withFrontend {
			fmt.Println("\n" + ui.GlobeEmoji + " Frontend dApp: http://localhost:5173")
		}

		ui.Success.Println(fmt.Sprintf("%s Environment is up! The Sui playground is running and gates are spawned.", ui.GlobeEmoji))
		ui.Info.Println("To get test tokens for an address, run: efctl env faucet --address <your-sui-account>")
		ui.Info.Println("if you experience ANY problems with efctl please run efctl doctor and create a GitHub issue at https://github.com/scetrov/efctl with as much information as possible to help us diagnose the issue")
	},
}

var withGraphql = true
var withFrontend = true

func init() {
	envUpCmd.Flags().BoolVar(&withGraphql, "with-graphql", true, "Enable the SQL Indexer and GraphQL API")
	envUpCmd.Flags().BoolVar(&withFrontend, "with-frontend", true, "Enable the builder-scaffold web frontend (Vite dev server on port 5173)")
	envCmd.AddCommand(envUpCmd)
}

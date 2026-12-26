package sui

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"efctl/pkg/ui"
)

const (
	suiUpInstallerURL     = "https://raw.githubusercontent.com/MystenLabs/suiup/240d46f58f8b109359c14e8b2cf437a2a6f0fd93/install.sh"
	suiUpInstallerHash    = "fa328e7ff0c7219e4fb046580bd5dd44125507480bbce45393a339d52e6b4aab"
	maxSuiUpInstallerSize = 1 << 20
)

// CommandExecutor defines the interface for running system commands.
// This enables testing without real executables on the system.
type CommandExecutor interface {
	LookPath(file string) (string, error)
	Run(name string, args ...string) error
	RunWithStdin(stdin string, name string, args ...string) error
	ExecCapture(name string, args ...string) (string, error)
}

// DefaultExecutor uses os/exec to run real system commands.
type DefaultExecutor struct{}

// Compile-time check that DefaultExecutor implements CommandExecutor.
var _ CommandExecutor = (*DefaultExecutor)(nil)

// LookPath resolves an executable name without starting a process or shell.
func (e *DefaultExecutor) LookPath(file string) (string, error) {
	return exec.LookPath(file)
}

func (e *DefaultExecutor) Run(name string, args ...string) error {
	cmd := exec.Command(name, args...) // #nosec G204
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (e *DefaultExecutor) RunWithStdin(stdin string, name string, args ...string) error {
	cmd := exec.Command(name, args...) // #nosec G204
	cmd.Stdin = strings.NewReader(stdin)
	return cmd.Run()
}

func (e *DefaultExecutor) ExecCapture(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...) // #nosec G204
	out, err := cmd.CombinedOutput()
	return string(out), err
}

var adminKeyRegex = regexp.MustCompile(`^ADMIN_PRIVATE_KEY=(suiprivkey[a-z0-9]+)`)
var playerAKeyRegex = regexp.MustCompile(`^PLAYER_A_PRIVATE_KEY=(suiprivkey[a-z0-9]+)`)
var playerBKeyRegex = regexp.MustCompile(`^PLAYER_B_PRIVATE_KEY=(suiprivkey[a-z0-9]+)`)

// SuiConfigPath returns the default sui client config path,
// resolved relative to the current user's home directory.
func SuiConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".sui", "sui_config", "client.yaml")
}

// SuiConfigExists reports whether the default sui client config file exists.
func SuiConfigExists() bool {
	_, err := os.Stat(SuiConfigPath())
	return err == nil
}

func IsSuiUpInstalled() bool {
	_, err := exec.LookPath("suiup")
	return err == nil
}

func InstallSuiUp() error {
	ui.Info.Println("Downloading and verifying suiup installer...")
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	script, err := fetchSuiUpInstaller(client, suiUpInstallerURL, suiUpInstallerHash)
	if err != nil {
		return err
	}

	ui.Info.Println("Executing verified installer...")
	cmd := suiUpInstallerCommand(script)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func fetchSuiUpInstaller(client *http.Client, source, expectedHash string) ([]byte, error) {
	resp, err := client.Get(source) // #nosec G107 -- production passes only the fixed, commit-pinned installer URL
	if err != nil {
		return nil, fmt.Errorf("download suiup installer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download suiup installer: HTTP %d", resp.StatusCode)
	}

	script, err := io.ReadAll(io.LimitReader(resp.Body, maxSuiUpInstallerSize+1))
	if err != nil {
		return nil, fmt.Errorf("read suiup installer: %w", err)
	}
	if len(script) > maxSuiUpInstallerSize {
		return nil, fmt.Errorf("suiup installer is too large")
	}
	if fmt.Sprintf("%x", sha256.Sum256(script)) != expectedHash {
		return nil, fmt.Errorf("suiup installer integrity check failed: SHA256 mismatch")
	}
	return script, nil
}

// suiUpInstallerCommand feeds the verified bytes directly to bash without a temporary script path.
func suiUpInstallerCommand(script []byte) *exec.Cmd {
	cmd := exec.Command("bash", "--noprofile", "--norc", "-s")
	cmd.Stdin = bytes.NewReader(script)
	// Non-interactive bash can still load startup code or exported shell functions.
	cmd.Env = []string{}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "BASH_ENV", "ENV", "SHELLOPTS", "BASHOPTS":
			continue
		}
		if !strings.HasPrefix(name, "BASH_FUNC_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	return cmd
}

func IsSuiInstalled() bool {
	_, err := exec.LookPath("sui")
	return err == nil
}

func InstallSui() error {
	ui.Info.Println("Installing sui via suiup...")
	cmd := exec.Command("suiup", "install", "sui", "-y")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func ConfigureSui(workspace string) error {
	if !IsSuiInstalled() {
		return nil
	}

	ui.Info.Println("Configuring Sui client...")

	// 1. Add/Update environment
	// We use ef-localhost to avoid overriding existing localnet if any
	// We try to remove it first to ensure the faucet URL is correctly applied if it already existed
	_ = exec.Command("sui", "client", "remove-env", "--alias", "ef-localhost").Run()
	_ = exec.Command("sui", "client", "new-env", "--alias", "ef-localhost", "--rpc", "http://localhost:9000").Run()

	// Switch to it
	if err := exec.Command("sui", "client", "switch", "--env", "ef-localhost").Run(); err != nil {
		return fmt.Errorf("failed to switch to ef-localhost: %w", err)
	}

	// 2. Import keys from .env
	envPath := filepath.Join(workspace, "world-contracts", ".env")
	configs, err := extractKeyConfigs(envPath)
	if err != nil {
		ui.Warn.Println("Could not extract keys from .env: " + err.Error())
		return nil
	}

	for _, cfg := range configs {
		// Import key via stdin to avoid exposing it in process arguments (ps aux / /proc/pid/cmdline)
		ui.Info.Println(fmt.Sprintf("Importing key for %s as alias: %s", cfg.Role, cfg.Alias))
		importCmd := exec.Command("sui", "keytool", "import", "--alias", cfg.Alias, "ed25519", "--json") // #nosec G204
		importCmd.Stdin = strings.NewReader(cfg.Key + "\n")
		if err := importCmd.Run(); err != nil {
			// If already exists, we might want to update or ignore. For now, ignore but log
			ui.Warn.Println(fmt.Sprintf("Failed to import key for %s (possibly already exists): %v", cfg.Role, err))
		}
	}

	ui.Success.Println("Sui client configured with ef-localhost environment and workspace keys.")
	return nil
}

func TeardownSui() error {
	if !IsSuiInstalled() {
		return nil
	}

	ui.Info.Println("Tearing down Sui client configuration...")

	// Remove aliases
	aliases := []string{"ef-admin", "ef-player-a", "ef-player-b"}
	for _, alias := range aliases {
		// #nosec G204 -- alias array contains safe hardcoded strings
		_ = exec.Command("sui", "client", "remove-address", alias).Run()
	}

	// Sui CLI doesn't have a direct 'remove-env' command easily accessible via simple 'sui client remove-env',
	// but we've switched to others if needed. For now, we mainly care about the aliases and the env being inactive.
	// Some versions might support removing from config file, but we'll stick to what's safe.

	ui.Success.Println("Sui client environment and aliases cleaned up.")
	return nil
}

type keyConfig struct {
	Role  string
	Key   string
	Alias string
}

func extractKeyConfigs(envPath string) ([]keyConfig, error) {
	// #nosec G304 -- envPath is constructed internally using filepath.Join with a known safe relative path
	file, err := os.Open(envPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var configs []keyConfig
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if match := adminKeyRegex.FindStringSubmatch(line); match != nil {
			configs = append(configs, keyConfig{Role: "Admin", Key: match[1], Alias: "ef-admin"})
		} else if match := playerAKeyRegex.FindStringSubmatch(line); match != nil {
			configs = append(configs, keyConfig{Role: "Player A", Key: match[1], Alias: "ef-player-a"})
		} else if match := playerBKeyRegex.FindStringSubmatch(line); match != nil {
			configs = append(configs, keyConfig{Role: "Player B", Key: match[1], Alias: "ef-player-b"})
		}
	}
	return configs, scanner.Err()
}

// CallMove executes a 'sui client call' and returns the output.
func CallMove(args []string, gasBuddy string) (string, error) {
	executor := &DefaultExecutor{}
	fullArgs := []string{"client", "call", "--json"}
	if gasBuddy != "" {
		fullArgs = append(fullArgs, "--gas-budget", gasBuddy)
	}
	fullArgs = append(fullArgs, args...)

	return executor.ExecCapture("sui", fullArgs...)
}

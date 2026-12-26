package builder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"efctl/pkg/config"
	"efctl/pkg/setup"
	"efctl/pkg/validate"
)

const snapshotExamples = "builder-scaffold/examples"

var snapshotContainerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

type SnapshotExtensionResult struct {
	Output            string
	PackageID         string
	ExtensionConfigID string
}

type snapshotDocker func(context.Context, ...string) ([]byte, error)

// UsesSnapshotExtensions reports whether the workspace selects the snapshot workflow.
func UsesSnapshotExtensions(workspace string) bool {
	return setup.SnapshotStarted(workspace) || (config.Loaded != nil && setup.IsSnapshotRef(config.Loaded.GetWorldContractsRef()))
}

// InitSnapshotExtensionEnv verifies the snapshot prepared by env up without copying legacy deployments.
func InitSnapshotExtensionEnv(workspace, network string) error {
	if network != "localnet" {
		return fmt.Errorf("the snapshot extension workflow only supports localnet")
	}
	return verifySnapshotExtensionOwnership(workspace)
}

func verifySnapshotExtensionOwnership(workspace string) error {
	if err := setup.VerifySnapshotOwnership(workspace); err != nil {
		return fmt.Errorf("verify local snapshot (run efctl env up first): %w", err)
	}
	return nil
}

// DiscoverSnapshotExtensions lists packages in the snapshot's examples without contacting Docker.
func DiscoverSnapshotExtensions(workspace string) ([]PublishCandidate, error) {
	ws, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer ws.Close()
	examples, err := ws.OpenRoot(filepath.FromSlash(snapshotExamples))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer examples.Close()

	var candidates []PublishCandidate
	err = fs.WalkDir(examples.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() != "Move.toml" || !entry.Type().IsRegular() {
			return nil
		}
		rel, err := snapshotExtensionPath(path.Join(snapshotExamples, path.Dir(name)))
		if err != nil {
			return nil
		}
		candidates = append(candidates, PublishCandidate{
			Name:          path.Base(rel),
			HostPath:      filepath.Join(workspace, filepath.FromSlash(snapshotExamples+"/"+rel)),
			ContainerPath: path.Join("/scaffold", rel),
		})
		return nil
	})
	return candidates, err
}

// RunSnapshotExtension uses the snapshot's Sui CLI and local genesis accounts, not the host wallet.
func RunSnapshotExtension(ctx context.Context, workspace, network, extensionPath, action string) (SnapshotExtensionResult, error) {
	if err := verifySnapshotExtensionOwnership(workspace); err != nil {
		return SnapshotExtensionResult{}, err
	}
	return runSnapshotExtension(ctx, workspace, network, extensionPath, action, func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "docker", args...) // #nosec G204 -- Docker subcommands, validated container ID, and separate arguments; no shell
		cmd.Stderr = os.Stderr
		return cmd.Output()
	})
}

func runSnapshotExtension(ctx context.Context, workspace, network, extensionPath, action string, docker snapshotDocker) (result SnapshotExtensionResult, err error) {
	if network != "localnet" {
		return result, fmt.Errorf("the snapshot extension workflow only supports localnet")
	}
	rel, err := snapshotExtensionPath(extensionPath)
	if err != nil {
		return result, err
	}
	ws, err := os.OpenRoot(workspace)
	if err != nil {
		return result, err
	}
	defer ws.Close()
	root, id, err := openExtensionSnapshot(ws)
	if err != nil {
		return result, err
	}
	defer root.Close()

	stage, cleanup, err := stageSnapshotExtension(ws, root, rel)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, cleanup()) }()
	args, err := snapshotSuiArgs(root, stage, action)
	if err != nil {
		return result, err
	}
	// The snapshot's Sui CLI runs as root and writes build artifacts. As in the
	// upstream launcher, restore host ownership before removing the staging area.
	defer func() {
		if uid, gid := os.Getuid(), os.Getgid(); uid >= 0 && gid >= 0 {
			owner := strconv.Itoa(uid) + ":" + strconv.Itoa(gid)
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if _, chownErr := docker(cleanupCtx, "exec", id, "chown", "-R", "--", owner, path.Join("/scaffold", stage)); chownErr != nil {
				err = errors.Join(err, fmt.Errorf("restore snapshot staging ownership: %w", chownErr))
			}
		}
	}()
	argv := []string{"exec", "--workdir", path.Join("/scaffold", rel), id, "sui"}
	output, err := docker(ctx, append(argv, args...)...)
	result.Output = string(output)
	if err != nil {
		return result, fmt.Errorf("snapshot extension %s failed: %w", action, err)
	}
	if action != "publish" {
		return result, nil
	}
	return snapshotPublishResult(result)
}

func snapshotExtensionPath(input string) (string, error) {
	input = strings.TrimPrefix(input, "/workspace/")
	rel, ok := strings.CutPrefix(input, snapshotExamples+"/")
	if !ok || rel == "." || strings.ContainsRune(rel, '\\') || !fs.ValidPath(rel) || validate.ContractPath(rel) != nil {
		return "", fmt.Errorf("snapshot extension path must be a package under %s", snapshotExamples)
	}
	if stage, _, _ := strings.Cut(rel, "/"); stage == "vendor" || stage == "localnet" {
		return "", fmt.Errorf("%s is reserved by the snapshot launcher", stage)
	}
	return rel, nil
}

func openExtensionSnapshot(workspace *os.Root) (*os.Root, string, error) {
	root, err := workspace.OpenRoot(setup.SnapshotRoot("."))
	if err != nil {
		return nil, "", fmt.Errorf("open local snapshot (run efctl env up first): %w", err)
	}
	data, err := root.ReadFile("container-id")
	id := strings.TrimSpace(string(data))
	if err != nil || !snapshotContainerID.MatchString(id) {
		root.Close()
		return nil, "", fmt.Errorf("no valid local snapshot container ID (run efctl env up first)")
	}
	return root, id, nil
}

func stageSnapshotExtension(workspace, root *os.Root, rel string) (string, func() error, error) {
	examples, err := workspace.OpenRoot(filepath.FromSlash(snapshotExamples))
	if err != nil {
		return "", nil, fmt.Errorf("open snapshot extension examples: %w", err)
	}
	defer examples.Close()
	source, err := examples.OpenRoot(filepath.FromSlash(rel))
	if err != nil {
		return "", nil, fmt.Errorf("open snapshot extension package: %w", err)
	}
	defer source.Close()
	manifest, err := source.Lstat("Move.toml")
	if err != nil || !manifest.Mode().IsRegular() {
		return "", nil, fmt.Errorf("snapshot extension requires a regular Move.toml")
	}
	// Preserve the example's position relative to /scaffold/vendor so the
	// package manager uses the same canonical dependency paths as the pubfile.
	stage, _, _ := strings.Cut(rel, "/")
	if err := root.Mkdir(stage, 0700); err != nil {
		return "", nil, fmt.Errorf("cannot stage snapshot extension in %s: %w", stage, err)
	}
	cleanup := func() error { return root.RemoveAll(stage) }
	// Hide ReadLinkFS deliberately: CopyFS then rejects symlinks instead of
	// creating links that could resolve outside the copied package in Docker.
	regularFiles := struct{ fs.FS }{source.FS()}
	if err := os.CopyFS(filepath.Join(root.Name(), filepath.FromSlash(rel)), regularFiles); err != nil {
		return "", nil, errors.Join(fmt.Errorf("copy snapshot extension package: %w", err), cleanup())
	}
	return stage, cleanup, nil
}

func snapshotSuiArgs(root *os.Root, stage, action string) ([]string, error) {
	switch action {
	case "build", "test":
		return []string{"move", action, "--build-env", "testnet"}, nil
	case "publish":
		return snapshotPublishArgs(root, stage)
	default:
		return nil, fmt.Errorf("unknown snapshot extension action %q", action)
	}
}

func snapshotPublishArgs(root *os.Root, stage string) ([]string, error) {
	data, err := root.ReadFile("vendor/localnet/accounts.json")
	if err != nil {
		return nil, fmt.Errorf("read snapshot accounts: %w", err)
	}
	var manifest struct {
		Accounts map[string]struct{ Address string } `json:"accounts"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("invalid snapshot accounts manifest")
	}
	sender := manifest.Accounts["ADMIN"].Address
	if validate.SuiAddress(sender) != nil {
		return nil, fmt.Errorf("snapshot accounts manifest lacks a valid ADMIN address")
	}
	pub, err := root.ReadFile("vendor/world-contracts/Pub.localnet.toml")
	if err != nil {
		return nil, fmt.Errorf("read snapshot pubfile: %w", err)
	}
	// test-publish modifies its pubfile. Give it a private copy outside the
	// staged package so it cannot change the shared deployment metadata.
	pubPath := path.Join(stage, ".efctl-publish.toml")
	f, err := root.OpenFile(filepath.FromSlash(pubPath), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("create isolated snapshot pubfile: %w", err)
	}
	_, writeErr := f.Write(pub)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return nil, fmt.Errorf("write isolated snapshot pubfile: %w", err)
	}
	return []string{"client", "test-publish", "--build-env", "testnet", "--sender", sender, "--pubfile-path", path.Join("/scaffold", pubPath), "--json"}, nil
}

func snapshotPublishResult(result SnapshotExtensionResult) (SnapshotExtensionResult, error) {
	id, config, err := extractPublishIDs(result.Output)
	if err != nil {
		return result, fmt.Errorf("read snapshot publish result: %w", err)
	}
	if id == "" || validate.SuiAddress(id) != nil || (config != "" && validate.SuiAddress(config) != nil) {
		return result, fmt.Errorf("snapshot publish result did not contain valid publication IDs")
	}
	result.PackageID, result.ExtensionConfigID = id, config
	return result, nil
}

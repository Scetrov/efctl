package setup

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	snapshotImage    = "ghcr.io/evefrontier/world-contracts@sha256:e754059f68cb2d0b0e96976667e8c1b26e6b8df13c04b598a4e42f3062df6152"
	snapshotDatabase = "docker.io/library/postgres@sha256:8c56a5f8982cf54400049fdfa1887ac6c3894f9a3c2e1c96646a69a7b9751084"
	snapshotName     = "frontier-localnet" // The upstream launcher uses this name for docker exec.
	snapshotScaffold = "a7414271460a656c4f1f1decde50546e7c6ec3c1"
)

// Check the exact launcher and Compose bytes from snapshotScaffold before running them.
type snapshotDigests struct{ launcher, compose string }

var upstreamSnapshot = snapshotDigests{
	launcher: "678a673a1d7b1d63e71253df9126fad2fae8020cbfe6601325805df4ae9191cc",
	compose:  "41ca6eaf664e504728167868f9c76fc7124502514926682922676217a47b260f",
}

// IsSnapshotRef identifies the upstream release whose local workflow uses a snapshot.
func IsSnapshotRef(ref string) bool { return ref == "v1.1.32" }

// SnapshotRoot is an efctl-owned copy of the upstream localnet launcher.
func SnapshotRoot(workspace string) string { return filepath.Join(workspace, ".efctl", "snapshot") }

func snapshotProject(root string) string {
	digest := sha256.Sum256([]byte(root))
	return fmt.Sprintf("efctl-snapshot-%x", digest[:12])
}

// prepareSnapshotWorkflow copies the verified upstream launcher, limiting its published ports to host.
func prepareSnapshotWorkflow(workspace, host string, digests snapshotDigests) (string, error) {
	if host == "localhost" {
		host = "127.0.0.1"
	}
	if net.ParseIP(host) == nil {
		return "", fmt.Errorf("snapshot bind host must be an IP address or localhost, got %q", host)
	}
	root := SnapshotRoot(workspace)
	source, err := resolveRepoPath(workspace, "builder-scaffold")
	if err != nil {
		return "", err
	}
	repo, err := os.OpenRoot(source)
	if err != nil {
		return "", err
	}
	defer repo.Close()
	script, err := readSnapshotFile(repo, filepath.Join("examples", "localnet", "localnet.ts"), "launcher", digests.launcher)
	if err != nil {
		return "", err
	}
	compose, err := readSnapshotFile(repo, filepath.Join("examples", "localnet", "compose.yaml"), "compose", digests.compose)
	if err != nil {
		return "", err
	}
	content, err := snapshotCompose(string(compose), root, host)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(filepath.Join(root, "world.local.env")); !os.IsNotExist(err) {
		return "", fmt.Errorf("cannot use snapshot with override file %s", filepath.Join(root, "world.local.env"))
	}
	if err := os.MkdirAll(filepath.Join(root, "localnet"), 0700); err != nil {
		return "", err
	}
	for name, data := range map[string][]byte{
		"localnet/localnet.ts":  script,
		"localnet/compose.yaml": []byte(content),
		"world.env":             []byte("WORLD_IMAGE=" + snapshotImage + "\n"),
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), data, 0600); err != nil {
			return "", err
		}
	}
	return root, nil
}

func readSnapshotFile(repo *os.Root, path, kind, expected string) ([]byte, error) {
	data, err := repo.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read upstream snapshot %s (use builder-scaffold %s): %w", kind, snapshotScaffold, err)
	}
	// Git may check text files out with CRLF on Windows; verify the canonical bytes.
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if fmt.Sprintf("%x", sha256.Sum256(data)) != expected {
		return nil, fmt.Errorf("unrecognized upstream snapshot %s (use builder-scaffold %s)", kind, snapshotScaffold)
	}
	return data, nil
}

func snapshotCompose(content, root, host string) (string, error) {
	// Match the project name at the start of a line, not the Sui container_name.
	content = "\n" + content
	replacements := [][2]string{
		{"\nname: " + snapshotName + "\n", "\nname: " + snapshotProject(root) + "\n"},
		{"image: postgres:16", "image: " + snapshotDatabase},
	}
	for _, port := range []string{"9000", "9123", "9125"} {
		replacements = append(replacements, [2]string{"- " + port + ":" + port, "- " + strconv.Quote(net.JoinHostPort(host, port)+":"+port)})
	}
	for _, pair := range replacements {
		if strings.Count(content, pair[0]) != 1 {
			return "", fmt.Errorf("unexpected upstream snapshot compose: expected %q exactly once", pair[0])
		}
		content = strings.Replace(content, pair[0], pair[1], 1)
	}
	return content[1:], nil
}

// SnapshotStarted reports that this workspace owns a snapshot start attempt.
func SnapshotStarted(workspace string) bool {
	_, err := os.Stat(filepath.Join(SnapshotRoot(workspace), "container-id"))
	return err == nil
}

// StartSnapshot runs the upstream launcher and records the created container identity.
func StartSnapshot(workspace, host string) error {
	return startSnapshot(workspace, host, upstreamSnapshot)
}

func startSnapshot(workspace, host string, digests snapshotDigests) error {
	workspace, err := resolveWorkspacePath(workspace)
	if err != nil {
		return err
	}
	if SnapshotStarted(workspace) {
		return fmt.Errorf("snapshot already belongs to this workspace; run efctl env down first")
	}
	root, err := prepareSnapshotWorkflow(workspace, host, digests)
	if err != nil {
		return err
	}
	// Keep an empty ownership marker on failure so env down can clean up partial
	// resources in this workspace's project, even if no Sui container was created.
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	marker, err := dir.OpenFile("container-id", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("reserve snapshot ownership: %w", err)
	}
	defer marker.Close()
	cmd := exec.Command("node", filepath.Join(root, "localnet", "localnet.ts"), "start") // #nosec G204 -- launcher is verified against its pinned upstream hash
	snapshotCommand(cmd, root)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("upstream snapshot start failed: %w; run efctl env down to clean up", err)
	}
	id, err := inspectSnapshot(root)
	if err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("snapshot launcher exited without creating a container")
	}
	_, err = fmt.Fprintln(marker, id)
	return err
}

func snapshotCommand(cmd *exec.Cmd, root string) {
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(), "COMPOSE_PROJECT_NAME="+snapshotProject(root), "COMPOSE_DISABLE_ENV_FILE=1", "COMPOSE_ENV_FILES=")
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
}

func inspectSnapshot(root string) (string, error) {
	out, err := exec.Command("docker", "container", "ls", "-aq", "--no-trunc", "--filter", "name=^/?"+snapshotName+"$").Output()
	if err != nil {
		return "", fmt.Errorf("list snapshot container: %w", err)
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return "", nil
	}
	const projectLabel = `{{index .Config.Labels "com.docker.compose.project"}}`
	out, err = exec.Command("docker", "container", "inspect", "--format", projectLabel, "--", id).Output() // #nosec G204 -- argument is a container ID returned by Docker
	if err != nil {
		return "", fmt.Errorf("inspect snapshot container: %w", err)
	}
	if strings.TrimSpace(string(out)) != snapshotProject(root) {
		return "", fmt.Errorf("snapshot container belongs to another workspace; refusing cleanup or use")
	}
	return id, nil
}

func snapshotOwnership(workspace string) (root, expected, actual string, err error) {
	workspace, err = resolveWorkspacePath(workspace)
	if err != nil {
		return "", "", "", err
	}
	root = SnapshotRoot(workspace)
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", "", "", fmt.Errorf("open snapshot directory: %w", err)
	}
	defer dir.Close()
	data, err := dir.ReadFile("container-id")
	if err != nil {
		return "", "", "", fmt.Errorf("read snapshot ownership: %w", err)
	}
	actual, err = inspectSnapshot(root)
	return root, strings.TrimSpace(string(data)), actual, err
}

// SnapshotContainerID returns the current container's ID only if this workspace owns it.
func SnapshotContainerID(workspace string) (string, error) {
	_, expected, actual, err := snapshotOwnership(workspace)
	if err != nil {
		return "", err
	}
	if expected == "" || expected != actual {
		return "", fmt.Errorf("snapshot container identity is missing or has changed")
	}
	return actual, nil
}

// VerifySnapshotOwnership checks that this workspace owns the current snapshot container.
func VerifySnapshotOwnership(workspace string) error {
	_, err := SnapshotContainerID(workspace)
	return err
}

// StopSnapshot removes only the Compose project belonging to this workspace.
func StopSnapshot(workspace string) error {
	root, expected, actual, err := snapshotOwnership(workspace)
	if err != nil {
		return err
	}
	if expected != "" && actual != "" && expected != actual {
		return fmt.Errorf("snapshot container identity has changed; refusing cleanup")
	}
	cmd := exec.Command("docker", "compose", "-p", snapshotProject(root), "-f", filepath.Join(root, "localnet", "compose.yaml"), "down", "--volumes") // #nosec G204 -- workdir and project identify this workspace only
	snapshotCommand(cmd, root)
	cmd.Env = append(cmd.Env, "WORLD_IMAGE="+snapshotImage)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("snapshot stop failed: %w", err)
	}
	return os.Remove(filepath.Join(root, "container-id"))
}

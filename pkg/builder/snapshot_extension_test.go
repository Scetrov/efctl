package builder

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"efctl/pkg/setup"

	"github.com/stretchr/testify/require"
)

const snapshotExample = "builder-scaffold/examples/trading-post/move/trade"

func TestDiscoverSnapshotExtensions(t *testing.T) {
	workspace, _, _ := snapshotExtensionFixture(t)
	for _, rel := range []string{"builder-scaffold/move-contracts/legacy", "builder-scaffold/examples/vendor/reserved", "builder-scaffold/examples/not-a-file/Move.toml"} {
		dir := filepath.Join(workspace, rel)
		require.NoError(t, os.MkdirAll(dir, 0700))
		if filepath.Base(dir) != "Move.toml" {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "Move.toml"), nil, 0600))
		}
	}
	examples := filepath.Join(workspace, snapshotExamples)
	linked := filepath.Join(examples, "linked")
	require.NoError(t, os.Mkdir(linked, 0700))
	require.NoError(t, os.Symlink(filepath.Join(workspace, snapshotExample, "Move.toml"), filepath.Join(linked, "Move.toml")))
	require.NoError(t, os.Symlink(filepath.Join(workspace, snapshotExample), filepath.Join(examples, "alias")))

	candidates, err := DiscoverSnapshotExtensions(workspace)
	require.NoError(t, err)
	require.Equal(t, []PublishCandidate{{
		Name: "trade", HostPath: filepath.Join(workspace, snapshotExample), ContainerPath: "/scaffold/trading-post/move/trade",
	}}, candidates)
	candidates, err = DiscoverSnapshotExtensions(t.TempDir())
	require.NoError(t, err)
	require.Empty(t, candidates)
}

func snapshotExtensionFixture(t *testing.T) (string, string, string) {
	t.Helper()
	workspace := t.TempDir()
	root := setup.SnapshotRoot(workspace)
	id := strings.Repeat("a", 64)
	for name, body := range map[string]string{
		filepath.Join(workspace, snapshotExample, "Move.toml"):          "[package]\nname = \"trade\"\n",
		filepath.Join(root, "container-id"):                             id + "\n",
		filepath.Join(root, "vendor/world-contracts/Pub.localnet.toml"): "# original publication\n",
		filepath.Join(root, "vendor/localnet/accounts.json"):            `{"accounts":{"ADMIN":{"address":"0x123"}}}`,
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0700))
		require.NoError(t, os.WriteFile(name, []byte(body), 0600))
	}
	return workspace, root, id
}

func TestSnapshotExtensionBuildAndTestArguments(t *testing.T) {
	for _, action := range []string{"build", "test"} {
		t.Run(action, func(t *testing.T) {
			workspace, root, id := snapshotExtensionFixture(t)
			var got []string
			var calls int
			exec := func(_ context.Context, args ...string) ([]byte, error) {
				calls++
				if calls == 1 {
					got = args
					require.FileExists(t, filepath.Join(root, "trading-post/move/trade/Move.toml"))
				}
				return nil, nil
			}
			_, err := runSnapshotExtension(t.Context(), workspace, "localnet", snapshotExample, action, exec)
			require.NoError(t, err)
			require.Equal(t, []string{"exec", "--workdir", "/scaffold/trading-post/move/trade", id, "sui", "move", action, "--build-env", "testnet"}, got)
			require.NoDirExists(t, filepath.Join(root, "trading-post"))
		})
	}
}

func TestSnapshotExtensionPublishUsesIsolatedPubfileAndSender(t *testing.T) {
	workspace, root, id := snapshotExtensionFixture(t)
	exec := func(_ context.Context, args ...string) ([]byte, error) {
		if args[1] != "--workdir" {
			return nil, nil
		}
		require.Equal(t, []string{"exec", "--workdir", "/scaffold/trading-post/move/trade", id, "sui", "client", "test-publish", "--build-env", "testnet", "--sender", "0x123", "--pubfile-path"}, args[:12])
		require.Equal(t, "--json", args[13])
		require.True(t, strings.HasPrefix(args[12], "/scaffold/trading-post/"))
		pub := filepath.Join(root, strings.TrimPrefix(args[12], "/scaffold/"))
		original, err := os.ReadFile(pub)
		require.NoError(t, err)
		require.Equal(t, "# original publication\n", string(original))
		require.NoError(t, os.WriteFile(pub, []byte("# updated publication"), 0600))
		return []byte("Build logs\n" + `{"objectChanges":[{"type":"published","packageId":"0x123"},{"type":"created","objectType":"trade::ExtensionConfig","objectId":"0x234"}]}`), nil
	}
	result, err := runSnapshotExtension(t.Context(), workspace, "localnet", snapshotExample, "publish", exec)
	require.NoError(t, err)
	require.Equal(t, "0x123", result.PackageID)
	require.Equal(t, "0x234", result.ExtensionConfigID)
	original, err := os.ReadFile(filepath.Join(root, "vendor/world-contracts/Pub.localnet.toml"))
	require.NoError(t, err)
	require.Equal(t, "# original publication\n", string(original))
}

func TestSnapshotExtensionRejectsUnsafeInputBeforeExecuting(t *testing.T) {
	workspace, root, _ := snapshotExtensionFixture(t)
	exec := func(context.Context, ...string) ([]byte, error) {
		t.Fatal("invalid input reached Docker")
		return nil, nil
	}
	for _, input := range []string{"/etc/", "other/move", "builder-scaffold/examples/../trading-post", "builder-scaffold/examples/trading-post/move/$(whoami)"} {
		_, err := runSnapshotExtension(t.Context(), workspace, "localnet", input, "build", exec)
		require.Error(t, err, "input: %s", input)
	}
	_, err := runSnapshotExtension(t.Context(), workspace, "testnet", snapshotExample, "publish", exec)
	require.ErrorContains(t, err, "only supports localnet")

	require.NoError(t, os.Mkdir(filepath.Join(root, "trading-post"), 0700))
	_, err = runSnapshotExtension(t.Context(), workspace, "localnet", snapshotExample, "build", exec)
	require.ErrorContains(t, err, "cannot stage")
	require.DirExists(t, filepath.Join(root, "trading-post"))
}

func TestSnapshotExtensionRejectsSymlinkOutsideScaffold(t *testing.T) {
	workspace, root, _ := snapshotExtensionFixture(t)
	target := filepath.Join(workspace, "outside-examples")
	require.NoError(t, os.Mkdir(target, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(target, "Move.toml"), nil, 0600))
	link := filepath.Join(workspace, "builder-scaffold/examples/outside")
	if err := os.Symlink("../../outside-examples", link); err != nil {
		t.Skipf("cannot create symbolic link: %v", err)
	}
	_, err := runSnapshotExtension(t.Context(), workspace, "localnet", "builder-scaffold/examples/outside", "build", nil)
	require.Error(t, err)

	if err := os.Symlink(target, filepath.Join(workspace, snapshotExample, "sources")); err != nil {
		t.Fatal(err)
	}
	_, err = runSnapshotExtension(t.Context(), workspace, "localnet", snapshotExample, "build", nil)
	require.Error(t, err)
	require.NoDirExists(t, filepath.Join(root, "trading-post"))
}

func TestSnapshotExtensionRejectsInvalidContainerID(t *testing.T) {
	workspace, root, _ := snapshotExtensionFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "container-id"), []byte("--unsafe\n"), 0600))
	_, err := runSnapshotExtension(t.Context(), workspace, "localnet", snapshotExample, "build", nil)
	require.ErrorContains(t, err, "no valid local snapshot container ID")
}

func TestSnapshotPublishResultRequiresPackageID(t *testing.T) {
	_, err := snapshotPublishResult(SnapshotExtensionResult{Output: `{"objectChanges":[]}`})
	require.ErrorContains(t, err, "valid publication IDs")
}

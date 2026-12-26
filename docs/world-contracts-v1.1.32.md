# World Contracts v1.1.32 local network

The v1.1.32 release uses a predeployed snapshot instead of the legacy `pnpm deploy-world` workflow. To select the snapshot in efctl, set both refs in `efctl.yaml`:

```yaml
world-contracts-ref: "v1.1.32"
builder-scaffold-ref: "a7414271460a656c4f1f1decde50546e7c6ec3c1"
```

This scaffold revision contains upstream's snapshot launcher. Its examples target world-contracts v1.1.31 and SDK v1.1.32; upstream cautions that a newer release may require changes. The existing efctl defaults remain on the legacy compatible pair.

`efctl env up` verifies and copies upstream's launcher and Compose file into `.efctl/snapshot`, binds its ports to the configured `host` (an IP address or `localhost`; defaults to 127.0.0.1), and runs the launcher with the digest-pinned `1.1.32-snapshot` and PostgreSQL 16 images. The snapshot is published for Linux amd64 and arm64; both platform manifests identify the World Contracts v1.1.32 commit. It requires Node.js >= 26.13.1, the `docker` command and Compose. The first start downloads an approximately 2 GB image. The snapshot always starts GraphQL: `--with-graphql=false` is unsupported. The legacy frontend is not started. RPC is on port 9000, faucet on 9123, and GraphQL on 9125.

`efctl env status` reports the owned snapshot container and its deployment manifest. `efctl env down` removes this workspace's Compose project and its PostgreSQL volume, but refuses to act on a similarly named container from another workspace or a replacement container. If a start only partially succeeds, run `efctl env down` to clean up before retrying. The snapshot resets to its predeployed state when recreated. The world manifest and public test accounts are under `.efctl/snapshot/vendor/localnet/`; never reuse those keys elsewhere.

Use `efctl env dash` to monitor the snapshot, `efctl env shell` to enter its container, and `efctl env faucet --address <address>` to request gas. The local GraphQL endpoint is `http://localhost:9125/graphql`.

## Extensions

Use the workspace-relative Move package path under `builder-scaffold/examples`:

```sh
efctl env extension init
efctl env extension list
package=builder-scaffold/examples/trading-post/move/trade
efctl env extension build "$package"
efctl env extension test "$package"
efctl env extension publish "$package"
```

Snapshot commands use the container's Sui CLI. Publishing signs with the snapshot's public ADMIN test account, uses a private copy of the snapshot publication file, and prints the new package ID. It does not update legacy deployment files or the host Sui wallet.

**Limitations:** The legacy frontend, assembly helpers, and legacy JSON-RPC chain metrics are not part of this workflow. Do not run another network using the same ports or the `frontier-localnet` container name. If automatic cleanup refuses to proceed, verify the project ownership in `.efctl/snapshot/localnet/compose.yaml` before removing any resources.

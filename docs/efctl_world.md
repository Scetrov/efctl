## efctl world

Interact with the EVE Frontier local world contracts

### Synopsis

Provides tools to query and interact with the localnet world contracts and smart assemblies.

### Options

```
  -e, --endpoint string     Sui GraphQL RPC endpoint (default "http://localhost:9125/graphql")
  -h, --help[=true|false]   help for world
  -n, --network string      The network to query (localnet, devnet, testnet, mainnet) (default "localnet")
```

### Options inherited from parent commands

```
      --config-file string         Path to the efctl.yaml or efctl.yml configuration file (default "efctl.yaml")
      --debug[=true|false]         Enable verbose debug logging
      --no-progress[=true|false]   Disable the progress spinner for cleaner CI output
```

### SEE ALSO

* [efctl](efctl.md)	 - efctl manages the local EVE Frontier Sui development environment
* [efctl world query](efctl_world_query.md)	 - Query an EVE Frontier Smart Assembly


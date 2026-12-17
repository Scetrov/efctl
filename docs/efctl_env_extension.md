## efctl env extension

Manage the builder-scaffold extension flow

### Synopsis

The extension command groups operations defined in the EVE Frontier Builder Flow for Docker, such as init and publish.

### Options

```
  -h, --help[=true|false]   help for extension
```

### Options inherited from parent commands

```
      --config-file string         Path to the efctl.yaml or efctl.yml configuration file (default "efctl.yaml")
      --debug[=true|false]         Enable verbose debug logging
      --no-progress[=true|false]   Disable the progress spinner for cleaner CI output
  -w, --workspace string           Path to the workspace directory (default ".")
```

### SEE ALSO

* [efctl env](efctl_env.md)	 - Manage the local Sui development environment
* [efctl env extension build](efctl_env_extension_build.md)	 - Compile a Move contract without publishing
* [efctl env extension list](efctl_env_extension_list.md)	 - List all available extensions in the workspace
* [efctl env extension publish](efctl_env_extension_publish.md)	 - Publish a custom extension contract
* [efctl env extension test](efctl_env_extension_test.md)	 - Run sui move test for a Move contract


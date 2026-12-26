# Security Policy

## Supported Versions

Currently, only the latest release of `efctl` is supported for security updates.

| Version | Supported          |
| ------- | ------------------ |
| Latest  | :white_check_mark: |
| Older   | :x:                |
| 0.0.1   | :x:                |

You can update with `efctl update` or re-install with the one-liner from the README.

## HTTP endpoint trust boundary

GraphQL, RPC, and faucet endpoint flags are trusted operator configuration. They can intentionally target private and loopback developer services. These clients reject URL userinfo and do not follow redirects; configure the final endpoint directly. Do not pass URLs supplied by untrusted users to these commands or their Go APIs. A service wrapping efctl must enforce its own destination allowlist and network egress policy.

## Reporting a Vulnerability

Please report any security vulnerabilities directly to the maintainers rather than creating a public issue.

Use GitHub's private vulnerability reporting for this repository:

- [Report a vulnerability privately](https://github.com/Scetrov/efctl/security/advisories/new)
- [Repository security overview](https://github.com/Scetrov/efctl/security)

Include the affected version or commit, reproduction steps, expected impact, and any suggested remediation. Maintainers will acknowledge reports within 7 days, provide status updates as the issue is investigated, and coordinate disclosure after a fix is available.

# 🔐 Security Policy

## 🛡️ Development Practices

Do not commit credentials, private data, or sensitive configuration. Redact
secrets and host-specific information, including the developer operating system
and architecture, from examples, logs, and reports. Review dependency changes
and use `go mod verify` to check downloaded modules against the recorded
checksums. The spelling tools use a pnpm lockfile and disabled install scripts;
review dependency changes and keep that protection enabled.

Jail management can require elevated privileges and can affect host files,
networking, firewall rules, and isolation boundaries. Treat inputs and image
contents as untrusted, avoid shell interpolation, and test host-changing
operations in an isolated FreeBSD environment. The current runtime does not yet
establish a hardened security boundary or guarantee jail isolation.

As the runtime expands, the security and isolation requirements in
[BRD.md](./BRD.md) apply: manage `pf` rules only inside the dedicated
`harry-potter` anchor, permit only `host-setup` to manage its delimited
`harry-potter` blocks in `/etc/pf.conf` and `/etc/devfs.rules` with backups,
validation, rollback and confirmation, and never let any other command edit
those files; keep state files under the data directory non-world-readable; and
verify the kernel-versus-userland version check before relying on it. Phase 1
jails share the host network stack, so they are not isolated at layer 3;
virtual network stacks arrive in Phase 4.

## 🔑 Privilege and Error Boundary

The root command checks privilege before running an implemented mutating
command: `host-setup`, `pull`, `run`, `exec`, `stop`, `rm` and `rmi`, including
their `image` and `jail` groups. A non-root invocation fails with an actionable
message naming the command. Read-only commands (`ps`, `images` and `version`)
remain usable without root.

Configuration and command errors pass through a redaction boundary before they
are printed. URL userinfo, secret query values and secret-like key/value pairs
are replaced with `***`, while the rest of the error stays actionable. The
event log records actions and resource identities, not configuration or
command-line secret values.

This is a safety boundary, not a hardened security boundary. The runtime still
does not drop privileges or guarantee jail isolation.

CI checks are not a security audit. Security properties and supported versions
have not yet been established and must be specified and verified as the
runtime is implemented.

## 📣 Reporting a Vulnerability

Do not disclose suspected vulnerabilities in a public issue. Use private
vulnerability reporting in the repository's hosting platform if enabled;
otherwise contact the maintainers through a private channel in the owner's
profile. Do not include real secrets in a report.

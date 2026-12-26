# 🛡️ Security Policy

## 🧭 Supported Versions

The v0.2.0 release targets and is verified on FreeBSD `14.5-RELEASE` and its
patch levels on `amd64` and `arm64`. Older releases, other operating systems and
the planned Phase 4 to Phase 6 surfaces are unsupported. Security reports are
reviewed against the latest v0.2.x release and the current `main` branch.

## 🧱 Security Model

The runtime is a root-privileged CLI with no daemon. It does not drop
privileges and must not be installed setuid or setgid. The root command checks
privilege before running an implemented mutating command: `host-setup`, `pull`,
`build`, `tag`, `run`, `exec`, `stop`, `rm` and `rmi`, the Phase 3 lifecycle,
volume, prune and jail-to-image mutating commands, including their `image`,
`jail`, `volume` and `system` groups. `init` writes only a local `Jailfile` and
does not require root; `ps`, `images`, `history`, read-only inspection and
`version` remain usable without root. A non-root invocation of a mutating
command fails with an actionable message.

Only `host-setup` manages delivered host configuration. It owns delimited
managed blocks in `/etc/pf.conf`, `/etc/devfs.rules` and
`/etc/rc.conf.d/netif` with retained backups, validation, rollback and
confirmation, and refuses conflicting or partial managed blocks. All other
commands never edit those files. Port redirects and filter rules are written
only inside the `harry` anchor tree (`harry/<jail-id>`), removed on
`stop` and `rm`, and disabled `pf` or a missing parent anchor is reported
clearly.

`Jailfile` input, build contexts, image content and command arguments are
treated as untrusted. Host commands pass arguments separately without shell
interpolation. The parser validates instructions and modifiers before mutation;
`COPY` and local `ADD` reject path traversal, escaping links, special files and
paths outside the image root; `ADD` validates archive entries and enforces
decompression bounds in BSD mode. Base image archives are verified by SHA256 and
architecture, and `host-setup` checks the FreeBSD kernel and userland versions
before changing the host.

Configuration and command errors pass through a redaction boundary before they
are printed: URL userinfo, secret query values and secret-like key/value pairs
are replaced with `***`. `history` prints `ENV <redacted>` rather than
environment values, and event records carry actions and resource identities
without ENV values, image contents or secrets. State documents are written with
mode `0600` under the data directory and serialised with an exclusive lock.

## ⚠️ Limitations and Safe Use

The runtime is not a hardened security boundary and does not guarantee jail
isolation. Jails and ephemeral build jails share the host network stack; VNET
isolation and `epair(4)`/`bridge(4)` networks arrive in Phase 4. Build `RUN`
steps execute `Jailfile` commands inside an ephemeral build jail with temporary
resolver handling and an address lease, so build only trusted `Jailfile`,
context and base-image input on a shared host. `HEALTHCHECK` metadata is
report-only and does not execute a probe daemon. Do not run privileged or
destructive tests on a developer's daily host or a production pool; use an
isolated FreeBSD guest or the dedicated test host with console access.

Phase 4 to Phase 6 commands, directives and advanced Dockerfile/BuildKit syntax
are not implemented, and their isolation, network and distribution semantics
will be specified and reviewed with each phase. CI checks and the E2E suite are
regression checks, not a security audit; report suspected vulnerabilities
privately as described below.

## 🤝 Development Practices

Do not commit credentials, private data, or sensitive configuration. Redact
secrets and host-specific information, including the developer operating system
and architecture, from examples, logs, and reports. Review dependency changes
and use `go mod verify` to check downloaded modules against the recorded
checksums. The spelling tools use a pnpm lockfile and disabled install scripts;
review dependency changes and keep that protection enabled. Treat inputs and
image contents as untrusted, avoid shell interpolation, and test host-changing
operations in an isolated FreeBSD environment.

## 📣 Reporting a Vulnerability

Do not disclose suspected vulnerabilities in a public issue. Use private
vulnerability reporting in the repository's hosting platform if enabled;
otherwise contact the maintainers through a private channel in the owner's
profile. Do not include real secrets in a report.

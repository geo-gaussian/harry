# 🛡️ Security Policy

<!-- cspell:ignore PostGIS -->

## 🧭 Supported Versions

The v0.3.0 release targets and is verified on FreeBSD `14.5-RELEASE` and its
patch levels on `amd64` and `arm64`. Older releases, other operating systems and
the planned Phase 5 and Phase 6 surfaces are unsupported. Security reports are
reviewed against the latest v0.3.x release and the current `main` branch.

## 🧱 Security Model

harry separates unprivileged normal operation from a narrow root-owned local
helper service. Normal commands run as an operator in group `harry` through the
`potter` helper over `/var/run/harry/potter.sock`; the CLI does not drop
privileges and must never be installed setuid or setgid. Only
`harry helper setup` and root-only `harry helper repair` require root and run
as explicit bootstrap or reconciliation modes. Normal commands fail closed when
the helper, socket or protocol is unavailable.

`potter` is the only persistent background process: a narrow foreground rc.d
service that authenticates local callers with kernel peer credentials, accepts
only closed typed operations scoped to configured managed roots, bounds frames
and connections and exposes no arbitrary host command execution, general
network access or HTTP API. The helper policy at
`/usr/local/etc/harry/potter.yaml` is root-owned mode `0600`; helper state lives
under `/var/db/potter` (`0700`), and mutations are journalled with rotated,
redacted audit records. Operator configuration stays in
`~/.harry/config.yaml`, and operator state and logs live under `~/.harry/state`
and `~/.harry/logs` (`0700` directories, `0600` files).

Only `host-setup` manages delivered host configuration. It runs through the
helper, owns delimited managed blocks in `/etc/pf.conf`, `/etc/devfs.rules` and
`/etc/rc.conf.d/netif` with retained backups, validation, rollback and
confirmation, and refuses conflicting or partial managed blocks. All other
commands never edit those files. Port redirects, network NAT/pass rules and
filter rules are written only inside the `harry` anchor tree (`harry/<jail-id>`
and `harry/net-<id>`), removed when the owning jail or network is removed, and
disabled `pf` or a missing parent anchor is reported clearly.

`Jailfile` input, build contexts, image content and command arguments are
treated as untrusted. Host commands pass arguments separately without shell
interpolation. The parser validates instructions and modifiers before mutation;
`COPY` and local `ADD` reject path traversal, escaping links, special files and
paths outside the image root; `ADD` validates archive entries and enforces
decompression bounds in BSD mode. Base image archives are verified by SHA256 and
architecture, and `host-setup` checks the FreeBSD kernel and userland versions
before changing the host. Helper requests validate typed operations, managed
roots, ownership and policy before mutation.

Configuration and command errors pass through a redaction boundary before they
are printed: URL userinfo, secret query values and secret-like key/value pairs
are replaced with `***`. `history` prints `ENV <redacted>` rather than
environment values, and event records carry actions and resource identities
without ENV values, image contents or secrets. State documents are written with
mode `0600` under the operator data directory and serialised with an exclusive
lock. Build `RUN` output is redacted across chunks, sanitised, bounded and never
persisted in state, events, image metadata, cache, logs or audit records.

## ⚠️ Limitations and Safe Use

The runtime is not a hardened security boundary and does not guarantee jail
isolation. Jails use VNET networking with managed `epair(4)`/`bridge(4)` pairs
and their own network stack, and build `RUN` steps execute `Jailfile` commands
inside helper-owned ephemeral VNET build jails with temporary resolver handling
and an address lease, so build only trusted `Jailfile`, context and base-image
input on a shared host. Typed System V IPC capabilities are limited to private
`new` namespaces explicitly allowed by root policy; administrators must still
monitor host kernel IPC resource use. `HEALTHCHECK` metadata is report-only and
does not execute a probe daemon. Do not run privileged or destructive tests on
a developer's daily host or a production pool; use an isolated FreeBSD guest or
the dedicated test host with console access.

The Phase 4 clean-host cycle did not rerun the full automated E2E suite or real
`pkg.FreeBSD.org`, PostgreSQL 16 and PostGIS package evidence, and represented
attached foreground `run -i` with detached and `exec` checks. Published-port
checks used the root CLI on root-owned explicit networks because unprivileged
CLI-side `pf` redirect application remains a gap.

Phase 5 registry distribution and Phase 6 advanced build syntax are not
implemented, and their distribution and advanced-build semantics will be
specified and reviewed with each phase. CI checks and the E2E suite are
regression checks, not a security audit; report suspected vulnerabilities
privately as described below.

## 🤝 Development Practices

Do not commit credentials, private data, or sensitive configuration. Redact
secrets and host-specific information, including the developer operating system
and architecture, from examples, logs, and reports. Review dependency changes
and use `go mod verify` to check downloaded modules against the recorded
checksums. Spelling checks use the pinned Panini module; review module pin
updates as dependency changes. Treat inputs and
image contents as untrusted, avoid shell interpolation, and test host-changing
operations in an isolated FreeBSD environment.

## 📣 Reporting a Vulnerability

Do not disclose suspected vulnerabilities in a public issue. Use private
vulnerability reporting in the repository's hosting platform if enabled;
otherwise contact the maintainers through a private channel in the owner's
profile. Do not include real secrets in a report.

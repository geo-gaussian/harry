# 📜 Changelog

<!-- cspell:ignore postgis -->

All notable changes to harry are recorded in this file. Product releases
use annotated `vMAJOR.MINOR.PATCH` Git tags; spike evidence uses the separate
protected `spike/HP-NNN` tags.

## 🚀 v0.3.0 - 2027-01-02

This release delivers Phase 4 rootless privilege separation and virtual
networking with identical clean-host FreeBSD `14.5-RELEASE` `amd64`/`arm64`
exit evidence. Follow the
[v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md) before
upgrading a Phase 3 host; there is no automatic migration, legacy fallback or
automatic deletion, and old root-oriented state, `loopback-alias` jails and
invalid configuration remain until they are removed or rebuilt explicitly.

### ⚠️ Breaking Changes

- **Privilege model:** normal operation now uses an unprivileged operator CLI
  in group `harry` backed by the narrow root-owned `potter` helper service over
  `/var/run/harry/potter.sock`. The root CLI mutating workflow is removed;
  root-only `harry helper setup` and `harry helper repair` provide explicit
  bootstrap and reconciliation. Normal commands fail closed when the helper or
  socket is unavailable, and the CLI must never be installed setuid or setgid.
- **Configuration and environment:** the nested kebab-case schema uses
  `paths.state`, `paths.log`, `zfs.dataset`, `network.jail.interface`,
  `network.jail.cidr`, `network.published-interface`, `stop.timeout` and
  `images.mirror`. Old v0.2.0 keys, `HARRY_*` names and root-owned
  `/var/db/harry` and `/var/log/harry` paths are rejected with replacement
  guidance. Operator state and logs live under `~/.harry/state` and
  `~/.harry/logs`; root policy and helper state live in
  `/usr/local/etc/harry/potter.yaml` and `/var/db/potter`.
- **Networking and jails:** the Phase 1 loopback alias is replaced by managed
  `epair(4)`/`bridge(4)` VNET networks and VNET jails, with a default `harry`
  network seeded from `network.jail.cidr`. Legacy `loopback-alias` records are
  retained for inspection and removal only; start, run and connect reject them
  with migration guidance. Jail state moves to `jails.json` v3 for typed
  capabilities.
- **Builds:** build steps execute in helper-owned ephemeral VNET build jails
  with temporary resolver injection and address leases. Package installs
  receive a transient `ASSUME_ALWAYS_YES=yes` default unless overridden by image
  `ENV` or the command, without persisting that value.

### ✨ Added

- **Rootless helper service:** `harry helper setup` and root-only
  `harry helper repair` create or reconcile the `harry` group, policy, managed
  roots, runtime directories and `potter` rc.d service. The Unix-socket helper
  authenticates kernel peer credentials, accepts only closed typed operations
  scoped to configured managed roots, bounds frames and connections, journals
  mutations, rotates redacted audit records and exposes no arbitrary host
  command execution or HTTP API.
- **Private operator state and migration diagnostics:** nested configuration
  validation, operator-private `0700`/`0600` state and logs, explicit legacy
  key, environment, path and loopback-jail findings, and a clean-break
  migration guide with backup, verification and rollback steps.
- **Managed virtual networks and VNET jails:** `network create`, `connect`,
  `disconnect`, `inspect`, `ls`, `rm` and `prune` manage deterministic IPv4
  IPAM, default-network protection, internal-network isolation, static
  addresses, aliases, in-use protection, `harry/net-<id>` NAT/pass anchors,
  preserved `pf` port publishing and rollback/residue cleanup.
- **Typed private-namespace capabilities:** `run` and `create` accept
  `--cap-add`/`--cap-drop` for canonical `sysvshm`, `sysvsem` and `sysvmsg`
  capabilities, with `sysvipc` expanding to all three. Capabilities are gated
  by root helper policy, rendered only as private `"new"` namespaces, persisted
  across start and restart and reported by structured inspection; deprecated
  `allow.sysvipc`, `inherit`, raw parameters, wildcards and unknown values fail
  before mutation.
- **Live build `RUN` output:** helper-streamed stdout and stderr render as a
  bounded rolling terminal tail, clear successful output, retain bounded
  redacted failure output, support scrollback-only `--keep-run-output` and
  follow the `plain`, `rawjson` and `--quiet` contracts. Output is redacted
  across chunks, sanitised, bounded to 4096-byte lines, never persisted in
  state, events, image metadata, cache, logs or audit, and cache hits emit no
  output; cancellation and disconnect clean up build resources.
- **Compatibility:** Docker compatibility coverage reached 57/76 features
  (75%) with Phase 4 rootless-helper, VNET, capability and live-output rows;
  remaining features are explicitly planned or deferred.

### 📚 Documentation

- Added the [v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md)
  and the Phase 4 exit report in the
  [Phase 4 quickstart](specs/004-rootless-virtual-networking/quickstart.md#-phase-4-exit-report).
- Updated the CLI and configuration reference, architecture diagrams and
  prose, compatibility matrix, test-host guide and active status documents for
  the Phase 1–4 v0.3.0 release; historical release notes, specifications and
  spike evidence remain as records.

### ✅ Verification

- 100% statement coverage in every included package with focused unit and
  adapter tests for the helper, configuration, state, VNET, capability,
  lifecycle, build and command packages.
- FreeBSD 14.5 E2E scenarios for rootless helper bootstrap and security, crash
  recovery and repair, VNET network and jail lifecycle, `pf` publishing, typed
  capabilities, package bootstrap and live `RUN` output.
- Identical clean-host `amd64` and `arm64` Phase 4 exit cycles (`prepare`,
  `run`, reboot, `resume`, `clean`) with host setup, builds, capabilities,
  live output, VNET networking, reboot reconciliation and clean-host residue
  verification recorded in the Phase 4 exit report.
- FreeBSD `amd64`/`arm64` and Windows cross-builds, formatting, documentation,
  spelling, file-length and inline-program checks.

### 🛡️ Security and Known Limitations

- Normal commands run unprivileged and fail closed when `potter` is
  unavailable; only explicit `helper setup` and `helper repair` require root.
  The helper policy is root-owned mode `0600`, helper state and runtime
  directories are mode `0700`, the socket is `root:harry` mode `0660` and
  operator state and logs are private `0700`/`0600` paths.
- The helper authenticates kernel peer credentials, validates typed operations
  against managed roots and policy, journals mutations, rotates redacted audit
  records and rejects arbitrary commands and path escapes. Errors, history,
  event records and build output apply the documented redaction and
  secret-exclusion rules.
- System V IPC capabilities are restricted to private `new` namespaces allowed
  by root policy; raw `allow.*` parameters, inherited namespaces, broad
  `--privileged` semantics and additional capabilities remain out of scope.
  Administrators must still monitor host kernel IPC resource use.
- The runtime is not a hardened security boundary and does not guarantee jail
  isolation. Jails and build steps use VNET networking, but build only trusted
  `Jailfile`, context and base-image input on a shared host.
- The Phase 4 clean-host cycle did not rerun the full automated E2E suite or
  real `pkg.FreeBSD.org`, PostgreSQL 16 and PostGIS package evidence, and
  represented attached foreground `run -i` with detached and `exec` checks.
  Published-port checks used the root CLI on root-owned explicit networks
  because unprivileged CLI-side `pf` redirect application remains a gap.
- `HEALTHCHECK` remains report-only metadata; `--rm`, raw terminal mode and
  window resizing remain deferred. Phase 5 registry and image save/load
  distribution and Phase 6 advanced Dockerfile and BuildKit syntax remain
  planned as recorded in [BRD.md](./BRD.md) and
  [docs/docker-compatibility.md](./docs/docker-compatibility.md).

## 🚀 v0.2.0 - 2026-12-26

This release combines the clean-break rename from `harry-potter` to `harry`
with Phase 3 operational parity and identical clean-host FreeBSD
`14.5-RELEASE` `amd64`/`arm64` exit evidence. Follow the
[v0.1.0 to v0.2.0 migration guide](docs/migration-v0.1-to-v0.2.md) before
upgrading an existing host; no legacy path, environment, host-block or dataset
fallback is provided, and no old files, blocks, anchors, rulesets or datasets
are deleted automatically.

### ⚠️ Breaking Changes

- **CLI and repository identity:** the canonical binary is `harry`; `hp` is the
  only installed shorthand alias. The `harry-potter` and `potter` binary names
  are removed, as are the documented `potions` and `rmp` synonyms. The
  repository and Go module move to `geo-gaussian/harry` and
  `github.com/geo-gaussian/harry`.
- **Configuration and environment:** configuration moves to
  `~/.harry/config.yaml`, state to `/var/db/harry`, logs to `/var/log/harry`
  and templates to `/var/db/harry/templates`. Environment overrides use the
  `HARRY_*` prefix; `HARRY_POTTER_*` variables are ignored.
- **Host contract:** the `pf` anchor and `devfs` ruleset are `harry`, managed
  blocks use `# BEGIN harry`/`# END harry`, backups use `.pre-harry`, temporary
  files use `.harry.tmp`, generated headers name `harry`, entry-point markers
  are `/.harry-start` and `/.harry-exit`, and ZFS properties use `harry:*`.
  v0.1.0 host blocks, anchors, rulesets and backups require manual removal with
  backups.
- **Storage and build identity:** the default dataset root moves from
  `zroot/azkaban` to `zroot/harry`, and image storage moves from `potions/` to
  `images/`. `harry-layer-v1`, `harry-context-v1` and the `harry:*` properties
  invalidate v0.1.0 layer hashes and cached records; images must be re-pulled
  and built again into `zroot/harry/images`. Old datasets are never deleted or
  renamed automatically.
- **Build files and tests:** `Potionfile`, `.potion` and `.potionfile` are
  retired in favour of `Jailfile`, `Potfile`, `.pot`, `.potfile` and
  `Dockerfile`. Test-host defaults, fixture names and E2E identifiers move to
  `harry`, `harry-test`, `harry-e2e`, `harry/test` and `hp-test/harry`.

### ✨ Added

- **Complete jail lifecycle:** `create`, `start`, `restart`, `rename`, `pause`,
  `unpause`, `kill`, `cp`, `attach`, `top`, `wait`, `jail prune` and
  `STOPSIGNAL`-aware `stop` with timeouts, requested and applied resource
  reporting, known-address cleanup and rollback on failure.
- **No-daemon observability:** persisted jail log capture and `logs` filtering,
  `stats`, `system events`, `system df`, `system info` and an append-only event
  log that report unavailable host queries explicitly without a background
  service.
- **Shared structured output:** table, JSON and Go-template formatting across
  jail, image, history, inspect, volume, port and observability output,
  including quiet image-identity output and explicit write errors.
- **Volumes and mounts:** ZFS-backed named and anonymous volumes,
  `volume create|ls|inspect|rm|prune`, `-v`/`--volume` bind and named mounts,
  read-only mount enforcement, `--volumes-from` inheritance and image `VOLUME`
  application with reference protection.
- **Resource limits:** CPU, CPU-set, memory, swap and process-count validation
  and enforcement through `rctl(8)`, `cpuset(1)` and jail parameters, with
  requested and applied reporting and atomic per-jail `update`.
- **Jail-to-image transfer:** `commit`, `diff`, `export` and `import` with
  deterministic layer identity, normalized safe archives, metadata subset
  validation and cleanup on failure.
- **Runtime directives:** `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` metadata
  inheritance, clearing, inspection and runtime behaviour; `HEALTHCHECK` is
  reported without a probe daemon.
- **Safe pruning:** `jail prune`, `image prune`, `volume prune` and combined
  `system prune` with filters, confirmation or `--force`, protected-reference
  checks, reclaimed-space reporting and per-item failure cleanup.
- **Live build progress:** plan, cache, step, warning and result events on
  stdout; `--quiet`, `--progress auto|plain|tty|rawjson` and terminal detection
  with redaction and explicit stream failure handling.
- **Compatibility:** Docker compatibility coverage reached 53/74 features
  (72%) across lifecycle, observability, structured output, volumes, runtime
  directives, pruning and build progress; remaining features are explicitly
  deferred or planned.

### 📚 Documentation

- Added the [v0.1.0 to v0.2.0 migration guide](docs/migration-v0.1-to-v0.2.md)
  with backup, verification and rollback steps.
- Updated active documentation, templates, compatibility references and
  project skills for the clean-break identifiers; historical v0.1.0 release
  notes, reviewed specifications and spike evidence remain as records.
- Added the Phase 3 validation flow, clean-host exit report and per-feature
  compatibility rows.

### ✅ Verification

- 100% statement coverage in every included package with focused unit and
  adapter tests for the command, state, lifecycle, limits, observe, volume,
  jail-to-image, build and format packages.
- The FreeBSD 14.5 E2E suite on `amd64` and `arm64`, including failure
  injection, residue checks and the complete Phase 1–3 surface.
- Identical clean-host `amd64` and `arm64` Phase 2 and Phase 3 exit evidence;
  `make audit-tickets` and `make audit-phase-exit PHASE=3` passed with zero
  open concrete tickets and zero approved carry-overs.
- FreeBSD `amd64`/`arm64` and Windows cross-builds, formatting, documentation,
  spelling, file-length and inline-program checks.

### 🛡️ Security and Known Limitations

- Implemented mutating commands require root; `init` writes only a local
  `Jailfile`, while `ps`, `images`, `history`, read-only inspection and
  `version` remain usable without root. The CLI does not drop privileges and
  must not be installed setuid or setgid.
- Errors, history output and event records apply the documented redaction and
  secret-exclusion rules; state documents are written with mode `0600`.
- `Jailfile` input, build contexts, local `ADD` archives and imported jail
  archives are treated as untrusted: traversal, escaping links, special files,
  corrupt or over-limit archives and unsupported syntax fail without residue.
- The runtime is not a hardened security boundary and does not guarantee jail
  isolation. Jails and build `RUN` steps share the host network stack until
  Phase 4; build only trusted `Jailfile` and context input on a shared host.
- `HEALTHCHECK` is report-only metadata with no background probe daemon.
  `--rm`, raw terminal mode and window resizing remain deferred. Phase 4
  virtual networks, Phase 5 distribution and Phase 6 advanced Dockerfile and
  BuildKit syntax remain planned or explicitly deferred as recorded in
  [BRD.md](./BRD.md) and
  [docs/docker-compatibility.md](./docs/docker-compatibility.md).

## 🚀 v0.1.0 - 2026-12-19

First MVP release. It combines Phase 1 (MVP core) and Phase 2 (declarative
builds, profiles and clean-host ownership).

### ✨ Added

- **Host preparation:** `hp host-setup` creates the configured datasets, data
  directory and loopback interface, owns delimited managed blocks in
  `/etc/pf.conf`, `/etc/devfs.rules` and `/etc/rc.conf.d/netif` with retained
  backups, validation, rollback, `--dry-run`, confirmation and `-y`/`--yes`,
  and validates the FreeBSD kernel and userland versions.
- **Base images and jail lifecycle:** `hp pull` verifies and extracts official
  FreeBSD 14.5 archives and registers canonical image identities and encoded
  datasets. `hp run` supports detached, interactive, entry-point and
  run-control jails; `hp ps`, `hp exec`, `hp stop`, `hp rm`, `hp images`,
  `hp rmi` and `run -p` cover listing, execution, teardown, cleanup and `pf`
  port redirects inside the `harry-potter` anchor tree.
- **Durable state:** JSON state documents with schema versions, atomic writes,
  an exclusive state lock, an append-only event log, reconciliation against
  `jls` and `zfs list`, crash recovery and encoding-version migration.
- **Declarative builds:** `hp init` scaffolds a commented `Jailfile`; build-file
  discovery is deterministic and case-insensitive; strict Docker and BSD
  profiles and explicit mode flags are enforced; `FROM`, `RUN`, `COPY`, `ADD`,
  `ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`,
  `ENTRYPOINT` and `CMD` are supported with `--chown`, octal/symbolic
  `--chmod`, repeatable `--exclude` and bounded local tar/gzip/bzip2 `ADD`.
- **Layer caching and image management:** canonical SHA256 layer hashing,
  immutable ZFS layer snapshots, cache hits and positional invalidation,
  `--no-cache`, ephemeral build jails with temporary resolver handling and
  address leases, failed-step cleanup, `hp tag`, redacted `hp history`, shared
  layer rules for `hp rmi` and built-image lifecycle and port publishing.
- **Deferred-syntax policy:** `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` warn and
  skip for Phase 3 with a summary; structural Phase 6 syntax, unknown
  instructions and malformed input fail with line and reason before mutation.
- **Documentation and tooling:** the Docker compatibility reference (33/70
  features, 47%), the Jailfile reference, the generated CLI reference and man
  pages via `make docs`, documentation-example validation in unit and FreeBSD
  E2E tests, and the documentation-only E2E skip that preserves the required
  status check.
- **Verification:** 100% statement coverage per included package, FreeBSD 14.5
  E2E on `amd64`, clean-host Phase 2 exit evidence on `amd64` and `arm64`, and
  Windows and `freebsd/amd64`/`freebsd/arm64` cross-builds.

### 🛡️ Security and Known Limitations

- Implemented mutating commands require root; `init` writes only a local
  `Jailfile`, while `ps`, `images`, `history` and `version` remain usable
  without root. The CLI does not drop privileges and must not be installed
  setuid or setgid.
- Errors, history output and event records apply the documented redaction and
  secret-exclusion rules; state documents are written with mode `0600`.
- `Jailfile` input, build contexts and local `ADD` archives are treated as
  untrusted: traversal, escaping links, special files, corrupt or over-limit
  archives and unsupported syntax fail without residue.
- The runtime is not a hardened security boundary and does not guarantee jail
  isolation. Jails and build `RUN` steps share the host network stack until
  Phase 4; build only trusted `Jailfile` and context input on a shared host.
- `--rm`, raw terminal mode and window resizing are deferred. Phase 3 to Phase 6
  commands, directives and advanced Dockerfile/BuildKit syntax remain planned or
  explicitly deferred as recorded in [BRD.md](./BRD.md) and
  [docs/docker-compatibility.md](./docs/docker-compatibility.md).

# 🔬 Phase 0 Research: Phase 4 — Rootless Privilege Separation and Virtual Networking

<!-- cspell:ignore Xucred PEERCRED TOCTOU doas euid rcvar -->

**Feature**: `004-rootless-virtual-networking` | **Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md)

**Recorded**: 27 December 2026, resolving implementation design for approved
OD-36 to OD-42 without changing product decisions; extended 28 December 2026
for OD-43 typed jail capabilities and OD-44 live build `RUN` output.

## 🧱 Helper Service, Policy and Protocol

### R-43 — Helper packaging, fixed paths and lifecycle

**Decision**: One `harry` binary provides hidden `harry helper serve --config /usr/local/etc/harry/potter.yaml`, a foreground root process launched and backgrounded by `/usr/local/etc/rc.d/potter` using base FreeBSD tooling, enabled by `potter_enable="YES"` in `/etc/rc.conf.d/potter`. Root-only `harry helper setup` installs group `harry`, the `potter` service, policy, state/runtime directories and host prerequisites with dry-run/confirmation; `harry helper repair` reconciles state, host resources and explicit owner transfers. The selected service name `potter` is documented only as the narrow privilege helper, without franchise branding or affiliation claims. Fixed paths: policy `/usr/local/etc/harry/potter.yaml` (`0600`), state `/var/db/potter/` (`0700`/`0600`), runtime jail config `/var/run/harry/jails/` (`0700`), socket `/var/run/harry/potter.sock` (`root:harry`, `0660`). rc.d/policy load embedded files. Graceful shutdown drains bounded work and unlinks its socket; startup refuses an active helper and removes only a verified stale Unix socket in the expected root directory. The helper is a narrow persistent daemon; no general-purpose daemon, background observability collector or third-party supervisor is introduced.

**Rationale**: Matches HP-531 and keeps one binary with explicit root entry points. **Alternatives**: separate helper binary (deployment/version skew); service framework (unneeded dependency); normal setup installing the service (violates explicit bootstrap).

### R-44 — Framing, strict decoding, streaming and errors

**Decision**: Frames are 4-byte big-endian length plus UTF-8 JSON bounded at 64 KiB per control frame and 32 KiB per decoded stream payload. Every frame has `kind` (`request`/`response`/`stream`/`cancel`), `protocol: 1` and opaque `id`; requests add closed `operation` and strict `params`; responses carry `ok` with `result` or `error {code, message, retryable}`; streams carry `stream`, `channel` (`stdin`/`stdout`/`stderr`/`data`), `seq`, base64 `data` and `eof`; cancel names the stream. Decoding uses `DisallowUnknownFields` and per-operation field allowlists. Defaults: 32 connections, 30s unary deadline, 5m stream idle timeout and client cancellation; one operation per connection in v1. Stable codes: `bad_version`, `bad_frame`, `bad_json`, `unknown_field`, `unknown_operation`, `invalid_argument`, `unauthorized`, `not_owner`, `not_found`, `conflict`, `busy`, `invalid_path`, `path_escape`, `too_large`, `timeout`, `cancelled`, `unavailable`, `internal`. At most one `SCM_RIGHTS` descriptor may accompany declared operations after regular-file/owner checks.

**Rationale**: Proven primitives, bounded memory and testable failures. **Alternatives**: newline JSON (unbounded); gRPC/HTTP (new dependency/API); raw binary host commands (FR-181 violation).

### R-45 — Peer authentication and root-owned allowlist

**Decision**: Each connection reads kernel credentials with `unix.GetsockoptXucred` (`SOL_LOCAL`/`LOCAL_PEERCRED`). Peer effective UID and supplementary groups must match root policy `allowed_users`/`allowed_groups` resolved to numeric IDs at startup; UID 0 is always administrator and default group is `harry`. Socket mode/group is an extra coarse gate; no client-supplied identity is accepted. Owner UID is the kernel peer UID. Missing/unsafe policy or unknown accounts fail startup closed.

**Rationale**: Kernel identity is unforgeable and default-deny policy is auditable. **Alternatives**: client-claimed UID (forged in HP-531); group-only authority (too broad); local tokens (unneeded secret handling).

### R-46 — Managed roots, confinement and source authorisation

**Decision**: Only root policy defines managed dataset roots, exact host files (`/etc/pf.conf`, `/etc/devfs.rules`, legacy loopback config), helper/runtime paths, allowed network CIDRs and published interfaces; user config selects only policy-permitted values. Tree operations use `os.Root`/`openat` relative validation, rejecting absolute paths, `..`, control characters, escaping symlinks and special files. Host binaries and argument vectors are fixed in helper handlers. Copy/archive/context data streams from CLI, so helper never opens caller sources as root. Bind-mount sources are checked by a credential-dropped subprocess running as peer UID/GIDs, which resolves/opens the directory, rejects symlinks/special files and confirms access before mount. Log sinks are opened by the client and passed as verified regular-file descriptors.

**Rationale**: Prevents root path escapes/TOCTOU while preserving bind mounts and logs. **Alternatives**: path-string checks only (symlink races); root opening caller paths (privilege bypass); managed-root-only bind mounts (breaks Phase 3 compatibility).

### R-47 — Authoritative helper state, user state and recovery

**Decision**: Helper state `/var/db/potter/` holds strict versioned `ownership.json`, `networks.json`, `leases.json`, `journals/<id>.json` and bounded `audit.jsonl`, written atomically with exclusive locks and validated on load. Mutations journal before host changes and reconcile incomplete work on startup/next mutation; unresolved residue is reported. Audit lines are ≤4 KiB, redacted and rotated. User state stays per-operator under `paths.state` (`jails.json` v3, `images.json` v3, `volumes.json` v1, `builds.json` v1, `ports.json` v1, `events.jsonl` v1) and never authorises ownership. Helper records owner UID, resource kind/ID/name, leases and host references; root `helper repair` reconciles/transfers ownership with audit.

**Rationale**: One authority prevents cross-user spoofing and silent orphans while preserving user-private files. **Alternatives**: trusting user state (forged ownership); helper-private-only state (breaks user-private requirement); no journals (residue).

### R-48 — Client seams and typed operation catalogue

**Decision**: Add `internal/helper/protocol`, `internal/helper` server/client and handlers under `internal/helper/ops`. Domain services remain; command factories replace root adapters with helper-backed existing seams plus typed stream/file operations. Closed operations: `helper.info`, `host.probe`, `host.setup.plan/apply`, `zfs.*`, `image.materialize/remove/commit/diff/export/import`, `build.prepare/apply/run/publish/cleanup`, `jail.list/start/stop/remove/exec/attach/copy/top/rename/pause/unpause/wait/prune`, `volume.create/remove/mount/unmount/prune`, `limits.apply/clear`, `network.create/connect/disconnect/inspect/list/remove/prune`, `observe.stats/df/system` and root-only `helper.repair`. Handlers validate ownership/params, map existing errors to stable codes and use short state locks plus ordered per-resource locks; no generic runner operation exists.

**Rationale**: Reuses tested services/fakes and splits into one-PR tasks. **Alternatives**: proxying `CommandRunner` (FR-181 violation); moving all services into helper (dual-state rewrite); one op per CLI command (poor composition/reconciliation).

## 🧾 Configuration and Virtual Networking

### R-49 — Clean-break configuration schema

**Decision**: Implement nested keys and defaults with `HARRY_*` underscore overrides. Parse YAML into a strict map before decode so removed keys (`zfs.enabled`, `zfs.pool`, `stop.signal`, `templates.dir`, `templates.mirror`) and unknown keys fail with named migration errors; scan `HARRY_*` for legacy names too. Validate absolute non-symlink paths, IPv4 CIDR `/8`–`/30`, positive duration strings, HTTPS mirror URLs and policy membership before mutation. Create user dirs `0700`/files `0600`; reject world-readable/symlinked paths. `network.jail.cidr` seeds the default VNET network; `network.jail.interface` identifies legacy loopback config; `network.published-interface` must be policy-allowed. Migration guide maps keys/env, legacy root state/log paths and loopback state.

**Rationale**: Viper's permissive decode hides typos/removals; strict raw validation is required by FR-189. **Alternatives**: silent legacy mapping or unknown-key tolerance (forbidden/unsafe); retaining `data_dir` (rejected).

### R-50 — Virtual network model, IPAM and host plumbing

**Decision**: Helper state is authoritative for networks and memberships. A network has 10-hex ID, safe unique name, driver `bridge`, IPv4 subnet/gateway/optional range, internal flag, labels and owner. Default network `harry` is auto-created on first VNET use from `network.jail.cidr` with full usable range and is protected from `rm`/`prune`. Bridge names are `harry` + first 8 ID chars; epair sides are `hv` + 8 membership chars + `a`/`b` (≤15 chars). Validate overlap against networks, host routes, loopback/link-local/multicast and policy CIDRs; automatic IPAM picks lowest free usable address after the gateway, static IPs must be in range/unused. External networks configure the bridge and `harry/net-<ID>` NAT/outbound-pass rules via the published interface; host-setup adds `nat-anchor "harry/*"` beside existing anchors and helper start enables IPv4 forwarding when external networks exist. Internal networks add no NAT and reject published ports on their primary endpoint.

**Rationale**: Deterministic, collision-checked and reconcilable without IPv6/overlay scope. **Alternatives**: bridge per jail (inefficient); host loopback (no isolation); user-chosen bridge names (collision risk).

### R-51 — VNET jail lifecycle and legacy migration

**Decision**: Add `NetworkModeVNET` and `jails.json` v3. New `run`/`create` support repeatable `--network` (default `harry`); `--ip` applies only when one network is selected. Memberships persist across stop with stable IP/lease; runtime epair/bridge membership is recreated on start and removed on stop, while connect/disconnect update running or stopped jails atomically with rollback. Published ports bind to the primary (first) membership and are rejected if internal; disconnecting the primary with published ports requires `--force`, removing redirects. Legacy v2 `loopback-alias` records are readable for inspect/removal only; start/restart/run/connect/disconnect fail with migration guidance and no silent conversion or parallel addressing. Build jails use an ephemeral membership on the default network and release it on success/failure.

**Rationale**: Stable IP identity, residue-free attach and honest migration. **Alternatives**: runtime-only membership identity (breaks inspect); automatic legacy conversion (forbidden); ambiguous multiple-primary pf targets.

### R-52 — Build-jail package bootstrap and helper build flow

**Decision**: For `RUN`, copy the image environment transiently and set `ASSUME_ALWAYS_YES=yes` only when the image did not set it. Never alter image `Env`, metadata, history, cache hash, state or logs; explicit image `ENV` or command-level `env ASSUME_ALWAYS_YES=no` overrides win in shell/exec forms. The build engine uses typed helper operations/streams for working clones, context apply, build-jail run, publish and cleanup; VNET membership, resolver injection and dataset cleanup are journaled. Cache hits create no build jail.

**Rationale**: Pristine-image `pkg` installs become non-interactive without changing image/cache identity. **Alternatives**: committed base-image ENV (metadata leak); command rewriting (breaks exec); global host env (unscoped).

### R-53 — Verification, documentation and exit strategy

**Decision**: Add unit/contract tests and FreeBSD fixtures beside new packages and E2E scenarios run with a root helper and unprivileged operators covering auth/denial, malformed/oversize frames, path escapes, unreadable bind/copy sources, stopped/stale/restarted helper, config/state migration, journal recovery, VNET connectivity/pf/cleanup and package bootstrap. Extend `scripts/phase-exit.sh` to bootstrap the helper and run rootless/VNET checks identically on `amd64` and `arm64`. Update README, CLI/configuration/network references, migration guide, compatibility status, test-host runbook and Mermaid architecture diagrams with verified behaviour, replacing blanket no-daemon claims with qualified narrow-helper/no-general-daemon wording. Amend `.specify/memory/constitution.md` Principle V through `/speckit-constitution` with maintainer review to permit only the narrow helper and retain the no-general-daemon/observability constraints.

**Rationale**: Phase evidence and docs must match verified host behaviour. **Alternatives**: unit-only privileged verification (insufficient); premature claims (forbidden); D2 by default (Mermaid is sufficient).

## 🧩 Typed Jail Capabilities

### R-54 — Closed private-namespace System V IPC capabilities

**Decision**: FreeBSD 14.5 `jail(8)` marks `allow.sysvipc` deprecated because
it is equivalent to `sysvmsg`, `sysvsem` and `sysvshm` all set to `inherit`,
which exposes all host System V IPC objects. Phase 4 exposes only the closed,
canonical granular capabilities `sysvshm`, `sysvsem` and `sysvmsg`, rendered by
the helper as `sysvshm = "new";`, `sysvsem = "new";` and `sysvmsg = "new";`.
`sysvipc` is a CLI aggregate alias expanded before validation and persistence;
`inherit`, `allow.sysvipc`, raw `allow.*` parameters, Linux capability names,
wildcards and undefined values are rejected before mutation. `--cap-add` and
`--cap-drop` are accepted only on `run`/`create` and shorthands, start from an
empty set, trim ASCII whitespace around repeatable/comma-separated tokens,
treat duplicates idempotently, let drop win over add and reject invalid input.
T040 extends T027's `jails.json` v3 schema additively with a sorted unique
`capabilities[]` field and validates/migrates it; `start`/`restart` reapply the
persisted set to helper-owned config and inspect output reports it. Root
policy adds `policy.allowed_capabilities` (default `[sysvshm, sysvsem,
sysvmsg]`, explicit empty denies all); typed `jail.start` fields validate the
closed enum and policy, map malformed input to `invalid_argument` and policy
denial to `unauthorized`, audit canonical capability names and never accept raw
parameter names or values. Internal allowances such as `reserved_ports` remain
separate. FreeBSD E2E uses a deterministic in-repo shared-memory/semaphore
fixture for CI, verifies private namespace isolation and lifecycle/residue, and
records PostgreSQL 16/PostGIS validation separately as clean-host or pinned
package evidence.

**Rationale**: PostgreSQL 16 needs System V shared memory and semaphores in a
default jail; private `new` namespaces satisfy that workload without host IPC
exposure or raw jail-parameter injection. **Alternatives**: `allow.sysvipc`
(coarse, deprecated and inherits host IPC); exposing `inherit` (cross-jail/host
leakage); rendering `disable` explicitly (unnecessary versus kernel default);
persisting the `sysvipc` alias (ambiguous state); letting the helper accept raw
jail parameters (violates FR-181/FR-204).

## 📣 Live Build RUN Output

### R-55 — Streaming build `RUN` output with ephemeral terminal retention

**Decision**: The helper `build.run` operation streams the build-jail command's
stdout and stderr to the owning client over typed `StreamFrame` `stdout`/
`stderr` channels with bounded decoded chunks (≤32768 bytes), per-channel
ordering, explicit EOF and cancellation that stops `jexec` and cleans up the
build jail, resolver, address lease and working dataset. The CLI assembles
chunks into lines, redacts every non-empty image `ENV` value to `***` across
chunk/line boundaries, strips ANSI/VT escapes and unsafe control characters,
bounds each line to 4096 bytes and the dynamic TTY tail to 8 lines, and never
persists payload in state, events, image history/metadata/cache, helper audit,
journals or log files. In terminal `auto`/`tty` mode successful `RUN` output
shows as a bounded dynamic tail and clears/collapses on completion; failed
output is always retained as a bounded tail regardless of flags. `harry build`
adds boolean `--keep-run-output` (default false) to commit streamed lines to
terminal scrollback only, including successful steps; `plain` streams
redacted lines progressively in arrival order, `rawjson` emits NDJSON `log`
records (`type`, `step`, `total`, `stream`, `data`, optional `truncated`), and
`--quiet` takes precedence over progress and retention. Cache hits emit no
`RUN` output. Closed stdout, write failures, helper disconnect and
cancellation report errors, cancel/clean the command and resources, and leave
no durable output or host residue.

**Rationale**: Gives Docker/BuildKit-like progressive diagnostics without
leaking secrets, flooding terminals, creating a log daemon/store or bypassing
the Phase 4 typed helper boundary. **Alternatives**: keeping 4 KiB captured
output only on failure (current Phase 3 gap); printing raw child bytes
(control/ANSI injection and secret leakage); persisting full build logs
(contradicts non-persistent goal and adds retention/security surface); writing
output after the step completes (not live); using a terminal UI library/new
dependency (unnecessary for bounded ANSI redraw and plain/rawjson fallbacks).

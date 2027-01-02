# 🔐 Contract: Helper Service, Protocol and Operations

<!-- cspell:ignore euid doas Xucred rcvar -->

**Feature**: `004-rootless-virtual-networking` |
**Spec**: [spec.md](../spec.md) |
**Plan**: [plan.md](../plan.md)

## 🏠 Service Paths and Administrator Commands

| Item | Contract |
| :--- | :--- |
| Binary/modes | One `harry` binary; normal CLI runs unprivileged; hidden `harry helper serve --config /usr/local/etc/harry/potter.yaml` runs as root only |
| Service | `/usr/local/etc/rc.d/potter`, enabled by `potter_enable="YES"` in `/etc/rc.conf.d/potter`; started/stopped with `service potter start|stop|status`. `potter` is the narrow privilege helper service name and must not imply franchise branding or affiliation. |
| Launcher | `harry helper serve` is a foreground root process; the rc.d script backgrounds it with base FreeBSD tooling. No third-party process supervisor or external daemon package is a dependency; the helper itself is the only persistent harry service. |
| Root policy | `/usr/local/etc/harry/potter.yaml`, root-owned regular file `0600`, strict schema; default socket `/var/run/harry/potter.sock` `root:harry` `0660`; group `harry` |
| Root state | `/var/db/potter/` `0700`; `ownership.json`, `networks.json`, `leases.json`, `journals/` and `audit.jsonl` (`0600`); runtime jail config `/var/run/harry/jails/` `0700` |
| `harry helper setup` | Root-only, `--dry-run`/`-y`; reports every change before applying; creates/repairs group, policy defaults, state/runtime dirs, rc.d script, enable flag, host prerequisites and managed roots; idempotent and backed out on failure |
| `harry helper repair` | Root-only, `--dry-run`/`-y`; reconciles helper ownership, leases, journals, networks, anchors, interfaces and datasets with host facts; explicit owner transfer is audited; never invoked by normal commands |

The helper starts only if euid is 0, policy/state paths are safe, root-owned
and validated. It is a narrow persistent daemon: after Phase 4, harry MUST NOT
claim to have no background processes, but it retains no general-purpose
daemon, background observability collector, scheduler, remote API or container
runtime. It removes a stale socket only after proving it is an AF_UNIX
socket in the expected root-owned directory and no helper is listening, binds
with restrictive umask, and on SIGTERM/SIGINT stops accepting, drains up to
30s, unlinks its own socket and exits. Every normal mutating CLI path fails
closed with an actionable error when the socket is absent/refused, the version
is incompatible or authorization is denied; there is no direct root fallback,
`sudo`/`doas`, setuid/setgid helper or automatic service start.

## 🪪 Peer Authentication and Policy

- Socket connection acceptance requires OS socket group/mode permission; the
  helper independently reads kernel effective UID, GID and supplementary
  groups via `unix.GetsockoptXucred` on every connection.
- Root policy `allowed_users` and `allowed_groups` are resolved to numeric IDs
  at startup; root UID 0 is always administrator; default group is `harry`.
  Default deny applies if identity does not match.
- Root policy `policy.allowed_capabilities` lists canonical granular jail
  capabilities (`sysvshm`, `sysvsem`, `sysvmsg`) allowed for requests,
  defaulting to all three private-namespace capabilities; an explicit empty
  list denies all. Aggregate aliases, duplicates or unknown values fail policy
  startup, and user configuration cannot extend the allowlist.
- Request identity is never taken from JSON or environment. Every request's
  owner UID is the kernel peer UID; ownership checks use helper-private state.
- Cross-owner read or mutation is rejected; root-only `helper.repair` may
  reconcile or transfer ownership with an audit record.
- `observe.stats` and `observe.df` filter their caller-supplied snapshots
  against helper ownership records for jails, images and volumes, omit foreign
  records, reject explicit foreign statistics references and return
  `unavailable` when ownership state cannot be read. Host facts keep explicit
  per-field unavailable markers, and outputs, events, logs and audit details
  redact credentials, URL userinfo, secret query values and environment
  values.

## 📨 Protocol Frames, Limits and Errors

All frames are `uint32` big-endian length (1..65536) followed by UTF-8 JSON
with strict field allowlisting; unknown fields are rejected. Every frame has
`kind` (`request`, `response`, `stream`, `cancel`), `protocol: 1` and `id`.

- **Request**: `operation` (closed allowlist below) plus strict `params`.
- **Response**: `ok` plus `result`, or `ok: false` plus `error {code, message,
  retryable}`. Codes: `bad_version`, `bad_frame`, `bad_json`, `unknown_field`,
  `unknown_operation`, `invalid_argument`, `unauthorized`, `not_owner`,
  `not_found`, `conflict`, `busy`, `invalid_path`, `path_escape`, `too_large`,
  `timeout`, `cancelled`, `unavailable`, `internal`.
- **Stream**: `stream`, `channel` (`stdin`/`stdout`/`stderr`/`data`), `seq`,
  base64 `data` (decoded ≤32768 bytes) and `eof`; one operation per connection
  in v1; per-stream sequence order, EOF and cancel acknowledgement are
  required. Client disconnect or timeout cancels and closes streams.
- **Defaults**: 32 concurrent connections; 30s unary deadline; 5m stream idle
  timeout; control frames ≤64 KiB. Large/bidirectional operations use stream
  frames, never unbounded buffers.
- At most one ancillary `SCM_RIGHTS` descriptor accompanies a declared
  operation (log sink/copy destination); helper verifies it is a regular file
  owned by the peer UID with compatible mode and rejects other types.

## 🗺️ Closed Typed Operation Catalogue

| Family | Operations |
| :--- | :--- |
| Helper/host | `helper.info`; `host.probe`, `host.setup.plan`, `host.setup.apply`; root-only `helper.repair` |
| Storage/images | `zfs.ensure_dataset`, `zfs.exists`, `zfs.list`, `zfs.snapshot`, `zfs.snapshot_exists`, `zfs.list_snapshots`, `zfs.clone`, `zfs.diff`, `zfs.mount`, `zfs.unmount`, `zfs.destroy`, `zfs.rename`, `zfs.get_property`, `zfs.set_property`; `image.materialize`, `image.remove`, `image.commit`, `image.diff`, `image.export`, `image.import` |
| Builds | `build.prepare`, `build.apply`, `build.run`, `build.publish`, `build.cleanup` |
| Jails/volumes/limits | `jail.list`, `jail.start`, `jail.stop`, `jail.remove`, `jail.exec`, `jail.attach`, `jail.copy`, `jail.top`, `jail.rename`, `jail.pause`, `jail.unpause`, `jail.wait`, `jail.prune`; `volume.create`, `volume.remove`, `volume.mount`, `volume.unmount`, `volume.prune`; `limits.apply`, `limits.clear` |
| Networks/observe | `network.create`, `network.connect`, `network.disconnect`, `network.inspect`, `network.list`, `network.remove`, `network.prune`; `observe.stats`, `observe.df`, `observe.system` |

No operation executes a generic command, shell, raw `zfs`/`jail`/`pfctl`/`devfs`
command or arbitrary path. Handler parameters use validated resource IDs/names
and policy-confined data; fixed binaries and argument vectors are compiled
into handlers and never interpolated into a shell.

The typed `jail.start` operation carries an optional sorted, unique
`capabilities[]` field using only canonical granular names (`sysvshm`,
`sysvsem`, `sysvmsg`). The helper validates the closed set and
`policy.allowed_capabilities`, returns `invalid_argument` for malformed or
non-canonical values and `unauthorized` for policy denial before host
mutation, then renders only private `new` namespace parameters in
helper-owned jail configuration. The aggregate `sysvipc` CLI alias is expanded
before the helper boundary and never sent, persisted or rendered. See
[capabilities.md](capabilities.md) for the full capability, CLI, state and
security contract.

The typed `build.run` operation streams the build-jail command's stdout and
stderr to the owning client through `StreamFrame` `stdout`/`stderr` channels
with per-channel ordering, bounded decoded chunks (≤32768 bytes), explicit EOF
and cancellation that stops `jexec` and cleans up the build jail, resolver,
address lease and working dataset. The helper never writes payload data to
`audit.jsonl`, journals, state or logs; the CLI assembles, redacts, sanitises
and bounds lines before rendering. See [build-output.md](build-output.md) for
the full live output, flag, raw JSON and failure-handling contract.

## 🌲 Managed Roots, Paths and Source Checks

- Root policy `managed.datasets` lists allowed dataset roots; all dataset
  names must equal or descend from one listed root. Host file mutations are
  limited to listed paths (`/etc/pf.conf`, `/etc/devfs.rules` and the managed
  loopback config); network subnets/interfaces must fall within listed ranges
  and interfaces.
- Tree operations beneath managed datasets use `os.Root`/`openat` relative
  paths; reject absolute paths, `..`, NUL/control characters, escaping
  symlinks and special files. Device, device-vs-file, ownership and mode
  invariants are checked before writing.
- Copy/archive/build-context content is streamed from CLI or generated by
  helper-confined extractors; helper never opens a caller's host source path as
  root. Bind-mount sources are verified by a credential-dropped subprocess
  running as the peer UID/GIDs, resolving the directory, rejecting symlinks
  and special files and proving caller read/execute access before mount.
- User logs use a peer-opened regular-file descriptor; user state/config paths
  are not accepted as proof of authority and are never opened by the helper.

## 🗃️ Ownership, Journals and Reconciliation

Each mutating operation resolves ownership/leases under helper state lock,
writes a journal with host-resource sentinels, releases the state lock, takes
ordered per-resource lock(s), applies host mutations, records completion and
removes the journal. On failure it rolls back in reverse dependency order and
removes partial resources. Startup and every mutation reconcile pending
journals, leases, interfaces/bridges, pf anchors, datasets/snapshots and
ownership; unresolved residue is returned explicitly. `ownership.json`,
`networks.json`, `leases.json` and journals are strict versioned JSON written
atomically (`0600`); audit lines are ≤4 KiB redacted and size-rotated.

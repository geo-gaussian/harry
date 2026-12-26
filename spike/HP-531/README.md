# 🧪 Spike HP-531: Designing the Phase 4 rootless privilege helper

<!-- cspell:ignore hp531probe harryop harryintruder Xucred PEERCRED openat rcvar doas -->

## ❓ Question

How should harry implement rootless privilege separation in Phase 4: what local
helper transport, caller authentication, typed host-operation protocol,
managed-root and path validation, state/config/log/credential ownership and
bootstrap or repair model should be adopted before virtual networking is built
on top of it?

## ✅ Verdict

Adopt a **single root-owned local helper service** reached over a filesystem
Unix-domain socket, with kernel-provided peer credentials, a bounded typed
request protocol, strict managed-root path confinement and explicit
owner/authority state separation.

Recommended shape:

- **Transport and launch:** Unix-domain stream socket at a fixed local path
  (for example `/var/run/harry/helper.sock`), owned `root:harry` with mode
  `0660`; helper installed as an rc.d service running as root from the same
  compiled binary through an internal helper entry point. No TCP listener and
  no network transport.
- **Authentication and authorisation:** use `LOCAL_PEERCRED` / `xucred` through
  `unix.GetsockoptXucred` to read the kernel-verified effective UID and group
  list of each connecting peer, then check that identity against a root-owned
  helper policy/allowlist. Never trust a UID, user name or path supplied by the
  client as identity. Socket group permissions restrict who can connect;
  helper-side UID policy remains the authorisation boundary.
- **Protocol:** versioned length-prefixed JSON control frames (bounded to a
  small maximum such as 64 KiB), strict JSON decoding, closed operation
  allowlist, stable error codes and bounded streams for large or bidirectional
  data. No generic host command or arbitrary path operation.
- **Managed roots and paths:** root-owned helper configuration defines managed
  dataset roots, host configuration files, runtime directories, interfaces,
  address ranges, `pf` anchor and `devfs` ruleset. Operations name resources by
  validated IDs/names or relative paths; file operations are confined with
  `os.Root` (`openat`-based) so `..`, absolute paths and escaping symlinks
  fail. Bind-mount source paths are a special authorisation case that the
  Phase 4 specification must resolve explicitly.
- **State ownership:** user-private client state/config/logs/credentials live
  under per-user paths (for example `paths.state` and `paths.log` defaults under
  `~/.harry/...`, mode `0700`/`0600`); the helper owns a separate root-private
  authoritative state directory for resource ownership, address/port leases,
  operation journals, managed-root configuration and audit records. Each
  managed resource records its owner UID; helper requests are authorised
  against the peer UID, with explicit root-only repair.
- **Bootstrap and failure model:** initial setup, service installation and
  repair are explicit root actions. The unprivileged CLI never invokes
  `sudo`/`doas`, never falls back to setuid and never auto-starts a privileged
  command. If the socket is missing, refuses connection or rejects the protocol
  version, the CLI fails closed with an actionable error naming the service.
  The helper removes its socket on graceful shutdown and safely removes a
  verified stale socket at startup.

The prototype experiments in [`logs/`](logs/) confirm the critical FreeBSD
primitives work as required: kernel peer credentials identify callers, socket
mode/group permissions block non-members, group members outside the helper
allowlist are denied, `os.Root` blocks absolute/relative escape symlinks,
strict frame bounds reject oversize/malformed requests, and a simple rc.d
service starts and serves a client. One issue found is that a naive rc.d stop
leaves a stale socket; clean shutdown and safe stale-socket cleanup are
required in the Phase 4 implementation.

## 🧾 Environment and provenance

- Base commit: `3a634566917e2d8d145609b8ed8df9d50c41c082`.
- Host: Apple Silicon arm64 development host, Go 1.27.4, QEMU 11.1.4 with HVF.
- Guest: fresh disposable FreeBSD `14.5-RELEASE` arm64 cloud guest;
  `freebsd-version -kru` and `uname -K -U -m` recorded in
  [`logs/environment.log`](logs/environment.log).
- Probe source: [`probe/main.go`](probe/main.go), [`probe/log.go`](probe/log.go),
  [`probe/run-probe.sh`](probe/run-probe.sh) and
  [`probe/hp531helper.rc`](probe/hp531helper.rc). The probe is a nested Go
  module using `golang.org/x/sys v0.51.0`, which the repository already
  requires; it adds no new project dependency.
- The probe binary was cross-compiled for `freebsd/arm64` with
  `CGO_ENABLED=0` and copied into the guest with the test script. Logs are
  sanitised excerpts from `/tmp/hp531/logs` and the rc.d lifecycle check.

## 🧪 Experiments and findings

### 🔐 Peer identity and socket permissions

The probe listened on a Unix socket with mode `0660`, owner `root`, group
`harry` (GID 4500), and an allowed-UID list containing only root and `harryop`
(UID 4501). Results in [`logs/client-transcript.log`](logs/client-transcript.log),
[`logs/server.log`](logs/server.log), [`logs/identities.log`](logs/identities.log)
and [`logs/socket-permissions.log`](logs/socket-permissions.log):

| Caller | Result |
| :--- | :--- |
| root (UID 0) | allowed; kernel peer UID/GID `0/0` observed |
| `harryop` (UID 4501, primary GID 4500) | allowed; kernel peer UID/GID `4501/4500`, groups `[4500]` |
| `harryintruder` (UID 4502, same `harry` group) | connected through socket permission but helper denied with `unauthorized`; peer UID `4502` observed |
| `nobody` (not in `harry` group) | connection failed with `permission denied` before helper code ran |
| `harryop` sending a forged `claimed_uid` field | rejected as unknown JSON field; kernel peer UID remained `4501` |

This confirms defence in depth: socket group permissions restrict local
connectivity, and the helper independently authorises the kernel-reported
peer UID. Caller-supplied identity fields cannot override kernel credentials.

### 🧱 Path confinement

Inside a managed root the probe placed `allowed.txt`, an absolute escape
symlink and a relative (`../`) escape symlink. Results:

- `allowed.txt` read succeeded with the expected content;
- `../secret.txt` and an absolute `/tmp/.../secret.txt` path were rejected as
  `invalid_path`;
- both escaping symlinks were rejected by `os.Root` as `path_escape`
  (`openat ...: path escapes from parent`);
- a missing relative path returned `not_found`.

`os.Root` gives the helper an `openat`-based confinement boundary without a new
dependency. The Phase 4 implementation should use it (or equivalent
`openat`-based helpers) for file operations under managed roots and must still
validate resource identifiers independently.

### 📦 Protocol bounds and typed operations

The probe used a 4-byte big-endian length prefix plus JSON and a 64 KiB frame
limit:

- `host.exec` was rejected as `unknown_operation` because only `whoami` and
  `read` were in the allowlist;
- malformed JSON returned `bad_json`;
- a 65 537-byte frame was rejected as `frame_too_large` before JSON decoding;
- unknown fields were rejected through `DisallowUnknownFields`.

The full helper protocol will need streaming frames for output, copy, attach
and archive transfer; the bounded control frame and closed operation allowlist
remain the foundation.

### 🚀 Service launch and helper-unavailable behaviour

A minimal `rc.subr` wrapper started the probe as a root daemon through
`daemon -f`; the socket became `srw-rw---- root harry`, a `harryop` client
connected and the wrapper stopped the process. The probe also removed an
existing stale socket on startup before listening.

The rc.d stop test left the socket file behind (`socket-still-present` in
[`logs/service-lifecycle.log`](logs/service-lifecycle.log)). A production
helper must unlink its socket on graceful shutdown, wait for in-flight
connections to drain, and on startup only unlink a stale path after verifying
it is a Unix socket in the expected directory (avoiding arbitrary path
removal). When the helper was stopped, an unprivileged client received
`connection refused`; the CLI must translate this into an explicit
"helper unavailable; start the helper service as root" failure and never fall
back to direct privileged execution.

## 🏗️ Recommended Phase 4 architecture

### 🧵 Transport and launch

- Fixed filesystem Unix-domain stream socket, local only, no TCP.
- Root-owned helper runs from the existing `harry` binary through an internal
  helper service entry point (keeping the single compiled binary constraint),
  installed with an rc.d script and started by the administrator.
- Run with a clean root environment, fixed working directory, restrictive
  umask, explicit socket path and config path; no shell interpolation.
- Boot/restart lifecycle: remove stale socket safely on startup, unlink on
  shutdown, expose a versioned handshake so mismatched CLI/helper versions fail
  explicitly.
- Keep helper logs out of user-controlled files; write root-owned audit/error
  logs (or syslog) with secret redaction.

### 🪪 Authentication and authorisation

- Use `unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)` (or
  equivalent `getpeereid`/`LOCAL_PEERCRED` path) on every accepted connection;
  derive effective UID and group list from the kernel.
- Root-owned helper policy lists allowed users/groups and admin identities;
  default deny. Socket mode `0660 root:harry` adds a coarse group gate; helper
  UID authorisation remains authoritative.
- Every managed resource records `owner_uid`; mutations require the owner or
  explicit root repair. Define read visibility/multi-user policy in the Phase 4
  spec rather than inferring it from client state.
- Do not expose token/password authentication for local Unix peers, environment
  variables, request-supplied UIDs or user names.

### 📨 Protocol and typed operations

Recommended protocol baseline for the Phase 4 spec:

- Versioned control frames: 4-byte big-endian length + UTF-8 JSON, maximum
  64 KiB; strict decoder; operation and field allowlists; stable error codes
  (`unauthorized`, `invalid_path`, `unknown_operation`, `frame_too_large`,
  `bad_version`, `helper_unavailable`, and domain errors).
- One request per connection for simple unary operations initially; explicit
  stream frames (bounded chunk sizes, cancellation and EOF) for large copy,
  archive transfer, logs follow, `exec`/`attach` stdio and signals.
- No generic `exec`, `shell`, raw `zfs`, raw `pfctl`, raw `jail` or arbitrary
  file read/write operation. Typed operations map to domain actions, for
  example:
  - host/layout: ensure managed datasets, loopback, managed `pf.conf` and
    `devfs.rules` blocks;
  - images/builds: materialise an image archive, clone/build layer, snapshot,
    copy/add validated context data, publish/cache image, remove image/layer;
  - jails: create/start/stop/restart/pause/unpause/kill/rename/cp/top/wait/
    remove/prune, with `exec`/`attach` scoped to an identified jail and
    validated argument vectors;
  - volumes/mounts: create/remove/prune volumes and attach validated mounts;
  - limits/network: validate and apply `rctl`/`cpuset` limits, manage loopback,
    bridge/`epair`, VNET attachment and `pf` anchors;
  - observability: read-only host/jail queries where direct unprivileged access
    is insufficient, returning explicit unavailable states.
- Each request carries only validated domain parameters; fixed host tools and
  fixed argument vectors live in helper code. Never interpolate into a shell;
  bound output, request size, concurrency, timeouts and audit log size.
- Bind-mount source paths, archive paths and user copy sources need explicit
  caller-permission checks (a helper running as root must not let an
  unprivileged caller read or mount files it could not already read). The
  Phase 4 spec must define the mechanism (for example an open-fd handoff or a
  kernel-backed permission check path) and test it.

### 🌲 Managed roots and path validation

- Root-owned helper configuration (for example
  `/usr/local/etc/harry/helper.conf`, mode `0600`) records the allowed dataset
  root, host configuration paths, helper state/runtime directories, socket
  path/group, allowed UIDs and any managed interface/address-range policy.
- User `~/.harry` configuration is not trusted by the helper and cannot
  redirect managed roots.
- Resolve resources by validated IDs/names; keep filesystem operations under a
  managed root using `os.Root`/`openat` semantics; reject absolute paths, `..`,
  null/control characters, escaping symlinks and unexpected device/special
  files. The probe logs demonstrate these failures.

### 🗃️ State, configuration, logs and credential ownership

Recommended split for the Phase 4 configuration refresh:

- **User-private (CLI):** `~/.harry/config.yaml`, plus `paths.state` and
  `paths.log` defaults under the user's home (for example `~/.harry/state` and
  `~/.harry/logs`, mode `0700` directories and `0600` files). User event/log
  data, local caches and future registry credentials stay here and are never
  sent to the helper. Credentials are user-only `0600` files.
- **Helper-private (root):** a root-owned state directory (for example
  `/var/db/harry-helper`, mode `0700`) holds the authoritative managed-resource
  registry, owner UIDs, address/port leases, active operation journal, managed
  root configuration and helper audit log. User processes cannot read or write
  it directly; typed helper queries expose only authorised views.
- The helper state is authoritative for host resources so two users cannot
  race leases or mutate each other's jails; user state is client metadata/cache
  and is never accepted as proof of ownership. The spec should define exact
  defaults, migration from v0.2.0 root-owned paths and multi-user visibility.

### 🛠️ Bootstrap, repair and failure handling

- Admin installation creates/updates the root-owned config, `harry` group,
  helper state directory and rc.d service; explicit documented root bootstrap
  or repair mode (`harry` run as root) is allowed only for that purpose.
- Normal CLI commands are unprivileged; they do not wrap themselves in
  `sudo`/`doas`, do not use setuid/setgid and do not start the service.
- Missing/stopped helper, stale socket, wrong protocol version, permission
  errors and helper startup failures are explicit non-zero errors; mutating
  commands fail closed before local mutation. Read-only commands that do not
  require privilege may continue direct and report missing capabilities
  explicitly.
- Graceful shutdown unlinks the socket and rejects new connections; startup
  validates and removes only a stale socket in its own runtime directory.
- Repair must reconcile helper state/leases with `jls`/`zfs` and never accept
  client-supplied state.

## ⚖️ Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| Setuid/setgid `harry` binary | Rejected: large privileged attack surface and forbidden by the security model. |
| `sudo`/`doas` per host command | Rejected for normal operation: broad sudoers grants, prompts, shell/tool parsing and no typed boundary; acceptable only as explicit administrator bootstrap. |
| General-purpose HTTP/gRPC/TCP daemon | Rejected: network surface and larger implementation; Unix socket + bounded frames is sufficient and local. |
| Per-command helper spawned on demand | Rejected: same privilege boundary with lifecycle/race complexity; persistent root helper with rc.d and peer auth is simpler to audit. |
| Per-user root helper processes | Not recommended: multiplies privileged processes and lease races; one os-level helper with per-UID ownership is easier to reason about. |
| Jailed/Capsicum helper | Consider later as defence in depth for parsing/worker phases; host ZFS/jail/pf operations still require root host capabilities, so it is not a substitute for the typed boundary. |

## 📌 Open questions for the Phase 4 specification

- Exact allowed-user/group configuration and admin/root repair semantics,
  including read visibility and whether resources are per-user or shared.
- Full typed operation catalogue and request/response schemas for every Phase
  1–3 command plus VNET and build package bootstrap.
- Streaming/PTY protocol details for `exec`, `attach`, `cp`, export/import and
  logs follow, including signal/resize forwarding and timeout cancellation.
- Bind-mount and user file-copy authorisation mechanism that prevents
  privilege-escalating reads from root-only host paths.
- User-private default paths and migration from v0.2.0 root-owned state/logs;
  helper state path and backup/restore procedure.
- Protocol version negotiation, client/helper upgrade policy and helper
  restart/recovery during active operations.
- Audit log format, rotation and retention, and whether helper events feed the
  existing user event log.

## 🔭 Follow-ups

- Feed this verdict into the Phase 4 specification, plan and architecture
  diagrams (helper boundary, state ownership and network migration).
- Implement the rc.d service, helper protocol, typed operations, peer
  authorisation, `os.Root` path confinement and user/helper state split as
  Phase 4 foundation tasks before VNET.
- Add unprivileged E2E cases for peer identity, group/UID denial, path escape,
  malformed/oversize frames, helper unavailable, stale sockets and service
  restart; extend clean-host evidence for the helper boundary.
- Record the final Pages summary and link it from the Phase 4 planning
  references; no product release is created for this spike.

## 🛠️ Reproduce

At base commit `3a634566917e2d8d145609b8ed8df9d50c41c082`:

```sh
git apply --check spike-HP-531.patch
git apply spike-HP-531.patch
cd spike/HP-531/probe
GOWORK=off GOOS=freebsd GOARCH=arm64 CGO_ENABLED=0 go build -o /tmp/hp531probe-arm64 .
```

In a disposable FreeBSD guest, install the probe and test script under
`/home/vagrant` as `hp531probe-arm64` and `run-probe.sh`, then run
`sh run-probe.sh` as root. The script creates `/tmp/hp531`, test users in the
`harry` group, fixture files and produces the logs in `/tmp/hp531/logs`. The
rc.d lifecycle check is reproduced by installing `probe/hp531helper.rc` as
`/usr/local/etc/rc.d/hp531helper`, then `onestart`, a `harryop` client call and
`onestop`.

## 📚 Evidence

- Protected tag: `spike/HP-531`
- Discussion: https://github.com/geo-gaussian/harry/discussions/530
- Issue: https://github.com/geo-gaussian/harry/issues/531
- Probe and logs: [`probe/`](probe/) and [`logs/`](logs/)

# 🗃️ Data Model: Phase 4 — Rootless Privilege Separation and Virtual Networking

**Feature**: `004-rootless-virtual-networking` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md)

## 🧾 Configuration and Helper Policy

### `UserConfig`

| Field | Default | Validation |
| :--- | :--- | :--- |
| `paths.state` | `~/.harry/state` | absolute, user-owned `0700` dir/no symlink escape; files `0600` |
| `paths.log` | `~/.harry/logs` | as `paths.state` |
| `zfs.dataset` | `zroot/harry` | valid dataset name, listed in root policy `managed.datasets` |
| `network.jail.interface` | `lo1` | safe interface name; legacy loopback identifier/migration detection |
| `network.jail.cidr` | `10.0.0.0/24` | IPv4 CIDR `/8`–`/30`; seeds default VNET network |
| `network.published-interface` | `em0` | safe interface listed in root policy `managed.published_interfaces` |
| `stop.timeout` | `10s` | Go duration string, strictly positive |
| `images.mirror` | `https://download.freebsd.org/releases` | absolute HTTPS URL with host |

Removed keys (`zfs.enabled`, `zfs.pool`, `stop.signal`, `templates.dir`,
`templates.mirror`), unknown keys and legacy `HARRY_*` names fail with named
migration errors before mutation. Nested keys map to uppercase underscore
environment names (`HARRY_PATHS_STATE`, etc.), taking precedence over file
values and defaults.

### `HelperPolicy` (`potter.yaml` v1)

Root-owned `0600` strict file: `version: 1`; `socket {path, group, mode}`
(defaults `/var/run/harry/potter.sock`, `harry`, `0660`); `state {dir,
audit_log, max_audit_bytes}` (defaults `/var/db/potter`, ...); `policy
{allowed_users[], allowed_groups[], allowed_capabilities[]}` (accounts
resolved at startup; root always admin; default group `harry`;
`allowed_capabilities` defaults to `[sysvshm, sysvsem, sysvmsg]` and accepts
only canonical granular names, with explicit empty denying all); `managed
{datasets[], host_files[], runtime_dirs[], network_cidrs[],
published_interfaces[]}`; `limits {max_connections, max_control_bytes,
max_stream_bytes, unary_timeout, stream_idle_timeout}`. Unknown fields,
symlinks, unsafe modes, empty managed roots, unknown accounts, duplicate or
unknown capability names or aggregate aliases in policy fail startup; user
config cannot extend policy.

## 🔐 Protocol and Operations

| Entity | Fields | Constraints |
| :--- | :--- | :--- |
| `Frame` | 4-byte big-endian length + JSON body | length 1..65536; UTF-8 object; strict unknown-field rejection |
| `Request` | `kind=request`, `protocol`, `id`, `operation`, `params` | protocol=1; bounded opaque id; closed operation allowlist; per-request params schema |
| `Response` | `kind=response`, `protocol`, `id`, `ok`, `result` or `error` | error `{code, message, retryable}`; stable codes; no secrets/host internals |
| `StreamFrame` | `kind=stream`, `protocol`, `id`, `stream`, `channel`, `seq`, `data`, `eof` | channel enum; increasing seq; decoded data ≤32768 bytes; ordered cancellation |
| `CancelFrame` | `kind=cancel`, `protocol`, `id`, `stream` | cancels one stream; no frames follow cancellation acknowledgement |
| `JailCapabilitySet` | `capabilities[]` on typed `jail.start` params | canonical lowercase granular names only (`sysvshm`, `sysvsem`, `sysvmsg`), sorted unique; aggregate `sysvipc` never crosses the helper boundary; validated against `policy.allowed_capabilities` before mutation |
| `BuildRunLogRecord` | `type=log`, `step`, `total`, `stream`, `data`, optional `truncated` | transient `rawjson` progress record for one redacted/sanitised `RUN` output line; `stream` is `stdout`/`stderr`, `data` ≤4096 UTF-8 bytes; no human text on stdout; never persisted |

`role`: `peer_uid` always from kernel credentials. Optional descriptors are
regular files owned by the peer UID for declared log/copy operations only.
Closed operations are listed in `contracts/helper.md`; no generic command,
shell, raw host tool or arbitrary path exists. Ownership authorization uses
helper state per resource ID; root `helper.repair` may transfer ownership with
audit. Capability authorisation uses the root policy allowlist; malformed
capability input returns `invalid_argument` and policy denial returns
`unauthorized` before mutation, with canonical capability names in audit
detail. See [contracts/capabilities.md](./contracts/capabilities.md).

## 🗂️ Authoritative Helper State

### `OwnershipRecord` (`ownership.json` v1)

`id` (10-hex host ID or canonical image identity), `kind` (`jail`, `image`,
`volume`, `network`, `build`, `membership`, `port`, `address`), `name`,
`owner_uid`, optional `parent_id`, `state`, `created_at`, `updated_at`.
Unique `(kind,id)` and globally unique `(kind,name)` for named kinds; owner
non-negative; names follow kind patterns without controls. Cross-owner
read/mutate returns `not_owner`/`not_found`, never leaks contents.

### `NetworkRecord` (`networks.json` v1)

`id` (10 hex), unique `name` (1–64 safe chars), `driver: bridge`, `subnet` and
`gateway` (IPv4, gateway usable in subnet), optional `ip_range` (subnet within
`subnet`), `internal`, `labels`, `owner_uid`, `bridge` (`harry` + first 8 id
chars), `memberships[]`, `created_at`; `ipv6` must be false. Reject duplicate
name, unsupported driver/options, overlapping routes/policy CIDRs and invalid
ranges. State moves `active` → `removing` → removed only with no memberships;
failed mutation rolls back unchanged.

### `NetworkMembership` (`NetworkRecord.memberships[]`)

`id` (10 hex), `network_id`, `jail_id`, `owner_uid`, `ip_address`,
`aliases[]`, `epair_host` (`hv` + 8 id chars + `a`), `epair_jail` (same + `b`),
`state` (`active`/`detached`), `created_at`. Unique `(network_id, jail_id)`,
unique IP per network; static IP in range and not network/gateway/broadcast or
foreign-owned; interface names ≤15 chars. Runtime epair/bridge membership is
recreated on start and removed on stop; record persists until disconnect/rm.

### `AddressLease` and `PortLease` (`leases.json` v1)

- **AddressLease**: `network_id`, `address`, `prefix_len`, `owner_uid`,
  `resource_kind`, `resource_id`, `allocated_at`. `(network_id,address)`
  unique; address inside network; release only matching owner/resource.
- **PortLease**: `host_ip`, `host_port` (1..65535), `protocol` (`tcp`/`udp`),
  `jail_ip`, `jail_port`, `owner_uid`, `jail_id`, `allocated_at`.
  `(host_ip,host_port,protocol)` unique globally; primary network must be
  non-internal.

### `OperationJournal` (`journals/<id>.json` v1)

`id`, `operation`, `owner_uid`, `resource_id`, `phase` (`pending`, `applying`,
`committed`, `rolled_back`), `sentinels {datasets[], snapshots[], paths[],
interfaces[], anchors[], leases[]}`, `started_at`, `updated_at`. Written
before host changes and removed after terminal commit/rollback; incomplete
journals are reconciled at start/next mutation and unresolved residue reported.

### `AuditRecord` (`audit.jsonl` v1)

`schema_version`, `timestamp`, `request_id`, `peer_uid`, `peer_gid`,
`operation`, `outcome`, `error_code`, optional `resource_id`, bounded
`detail`. Lines ≤4 KiB, redacted, one backup rotation at configured size;
environment values, credentials, contents and unbounded output excluded.

## 🧑‍💻 User-Private State and Domain Changes

- `jails.json` v3: existing fields plus VNET endpoint records (`network_id`,
  `network_name`, `epair_host`, `epair_jail`, `ip_address`, `aliases[]`) and
  `network_mode` accepting `vnet` (new) or legacy `loopback-alias` (read-only
  inspect/removal). T040 extends the same v3 schema additively with an optional
  `capabilities` field: a sorted unique array of canonical granular names
  (`sysvshm`, `sysvsem`, `sysvmsg`), omitted or empty when none; validation
  rejects aliases, duplicates, non-canonical ordering, unknown values, raw
  parameters and control input. v2 reads migrate in memory and default
  capabilities to empty; resulting records without the field are also valid.
  Writes emit v3 with `state.migrate`; legacy loopback records never start or
  convert silently. T040 owns this additive field after T027 establishes the
  baseline v3 schema.
- Existing `images.json` v3, `volumes.json` v1, `builds.json` v1, `ports.json`
  v1 and `events.jsonl` v1 stay compatible; optional network-aware lease fields
  only where needed. Helper state remains separate and authoritative; user
  records never prove ownership.
- User `paths.state` (`jails.json`, `images.json`, `volumes.json`,
  `builds.json`, `ports.json`, `events.jsonl`, `state.lock`) and `paths.log`
  are `0700` dirs and `0600` files; legacy `/var/db/harry` or `/var/log/harry`
  paths are rejected with migration guidance. Root repair reconciles user
  records against helper ownership/leases and reports mismatches/orphans.
- `BuildBootstrapContext`: transient `image_env`, `runtime_env` copy,
  `default_applied` flag, explicit override source and step outcome; never
  serialized into metadata/history/cache/state/logs. Cache hits avoid any
  build-jail lifecycle.
- **BuildRunOutput**: transient stdout/stderr stream frames from `build.run`
  with per-channel ordering/EOF and CLI line assembly; redacted/sanitised lines
  bounded to 4096 bytes, dynamic TTY tail bounded to 8 lines, successful TTY
  tail cleared by default while failed output is always retained bounded,
  `--keep-run-output` terminal scrollback retention only, and never written to
  state, events, image history/metadata/cache, helper audit or log files.
- **JailCapabilitySet**: closed canonical capabilities (`sysvshm`, `sysvsem`,
  `sysvmsg`) rendered only as `sysvshm = "new";`, `sysvsem = "new";` and
  `sysvmsg = "new";` in helper-owned jail configuration. The CLI aggregate
  `sysvipc` expands to all three before validation and persistence; no
  `allow.sysvipc`, `inherit`, raw `allow.*` or arbitrary jail parameter crosses
  the boundary. The default set is empty; results are sorted unique;
  `--cap-drop` wins over `--cap-add` for the same canonical capability.
- `MigrationStatus`: detected legacy keys/env, loopback jails, root-owned
  v0.2.0 paths, legacy anchors/interfaces and required manual steps; reports
  planned actions before mutation.

## 🔄 State Transitions

- **Helper operation**: `pending` → `applying` → `committed` (journal removed)
  or `rolled_back`; crash recovery resumes cleanup or reports residue.
- **Network/membership**: create active → removing → removed; connect adds an
  active membership; disconnect detaches/removes runtime epair/bridge/anchor
  and lease with rollback on failure; stop/start recreates runtime interfaces
  while preserving membership/lease.
- **Jail network mode**: legacy v2 loopback is inspect/remove only; the
  documented migration recreates the jail as VNET. VNET memberships persist
  across stop/start with stable addresses.
- **Jail capabilities**: validated on `create`/`run` before mutation, stored
  sorted unique in the user record, revalidated and reapplied on
  `start`/`restart`, and discarded when the jail is removed. Invalid or
  policy-denied capabilities fail before any host, dataset, lease or state
  mutation; changing a capability set requires remove/recreate.
- **Build `RUN` output**: streamed frames are assembled into redacted,
  sanitised lines while a step executes; success clears the dynamic TTY tail
  by default, failure always retains bounded output, cancellation/write
  failure stops the step and cleans build resources, and no output enters
  persisted state, events, image metadata/history/cache, audit or log files.

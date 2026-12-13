# 🗃️ Data Model: Phase 1 — MVP Core

**Feature**: `001-mvp-core` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md) |
**Contracts**: [contracts/state.md](./contracts/state.md)

## 🎯 Purpose

This document fixes the durable shape of Phase 1: the Go domain types, the
JSON state files, the state machine, validation rules and the reconciliation
rules. Host-side artefacts that are not JSON (the ZFS layout and the per-jail
`jail(8)` configuration file) are described where state refers to them.

The canonical format is JSON. YAML remains configuration-only. The record
shapes are versioned with `schema_version: 1`, and the dataset-name encoding is
versioned separately with `encoding_version: 1`.

## 📂 Storage Layout

Everything below `data_dir` (default `/var/db/harry-potter`, mode `0700`):

```text
/var/db/harry-potter/
├── jails.json          # Code 0600, rewritten atomically
├── images.json         # Code 0600, rewritten atomically
├── ports.json          # Code 0600, rewritten atomically
├── events.jsonl        # Code 0600, append-only and fsync'ed
├── state.lock          # Code 0600, flock target
└── jails/
    └── <jail-id>.conf  # Code 0600, jail(8) configuration
```

ZFS datasets use the same jail identifier:

```text
<zfs.dataset>/                    # zroot/azkaban
├── potions/<encoded-image>@base  # Read-only image snapshot
└── jails/<jail-id>               # Writable clone
```

The dataset name is derived, never canonical. The canonical image identity is
`repository:tag@sha256:<digest>` and is stored in state and in the
`harry-potter:identity` user property.

## 🧩 Go Domain Types

The long-term types in `internal/jail/types.go` are extended, not duplicated.
The additions are:

```go
type RuntimeMode string

const (
    RuntimeEntryPoint RuntimeMode = "entry-point"
    RuntimeRunControl RuntimeMode = "run-control"
)

type NetworkMode string

const NetworkLoopbackAlias NetworkMode = "loopback-alias"

// Added to jail.Jail
RuntimeMode RuntimeMode `json:"runtime_mode"`
NetworkMode NetworkMode `json:"network_mode"`
Address     string      `json:"address"`
// Image becomes a structured reference rather than a name.
//
// Existing fields kept: ID, Name, Hostname, State, ExitCode, Command,
// Dataset, CreatedAt, StartedAt, FinishedAt, JID, Ports.

type ImageRef struct {
    Identity   string `json:"identity"`    // repository:tag@sha256:<hex>
    Repository string `json:"repository"`
    Tag        string `json:"tag"`
    Digest     string `json:"digest"`
}

// Added to jail.Image
SourceURL       string `json:"source_url"`
Checksum        string `json:"checksum"`
Architecture    string `json:"architecture"`
Release         string `json:"release"`
Dataset         string `json:"dataset"`
Snapshot        string `json:"snapshot"`
EncodingVersion int    `json:"encoding_version"`
```

`jail.State` already defines `creating`, `running`, `stopped`, `removing`,
`paused`, `exited` and `error`. Phase 1 uses `creating`, `running`, `stopped`,
`exited` and `error`, and adds `partial` for a record left by a crashed `run`.

`jail.PortBinding` already models `host_ip`, `host_port`, `jail_port` and
`protocol`; Phase 1 adds the owning `jail_id` in `ports.json`, not inside the
jail record, so the allocation file stays the single index.

## 📄 State Files

### 🗂️ `jails.json`

```json
{
  "schema_version": 1,
  "jails": [
    {
      "id": "a1b2c3d4e5",
      "jid": 4,
      "name": "demo",
      "image": {
        "identity": "freebsd:14.5-RELEASE@sha256:0000",
        "repository": "freebsd",
        "tag": "14.5-RELEASE",
        "digest": "sha256:0000"
      },
      "hostname": "demo",
      "dataset": "zroot/azkaban/jails/a1b2c3d4e5",
      "address": "10.0.0.2",
      "ports": [
        {
          "host_ip": "0.0.0.0",
          "host_port": "8080",
          "jail_port": "80",
          "protocol": "tcp"
        }
      ],
      "runtime_mode": "entry-point",
      "network_mode": "loopback-alias",
      "command": ["/bin/sh", "-c", "sleep 60"],
      "state": "running",
      "exit_code": null,
      "created_at": "2026-12-08T03:00:00Z",
      "started_at": "2026-12-08T03:00:01Z",
      "finished_at": null
    }
  ]
}
```

`jid` and `exit_code` are omitted or `null` when unknown. `finished_at` is set
when the jail stops or fails.

### 🖼️ `images.json`

```json
{
  "schema_version": 1,
  "images": [
    {
      "identity": "freebsd:14.5-RELEASE@sha256:0000",
      "repository": "freebsd",
      "tag": "14.5-RELEASE",
      "digest": "sha256:0000",
      "source_url": "https://download.freebsd.org/.../base.txz",
      "checksum": "sha256:0000",
      "size_bytes": 123456789,
      "architecture": "amd64",
      "release": "14.5-RELEASE-p5",
      "dataset": "zroot/azkaban/potions/freebsd_3A14.5-RELEASE_40sha256_3A0000",
      "snapshot": "base",
      "encoding_version": 1,
      "created_at": "2026-12-08T03:00:00Z"
    }
  ]
}
```

### 🔌 `ports.json`

```json
{
  "schema_version": 1,
  "addresses": [
    {
      "address": "10.0.0.2",
      "jail_id": "a1b2c3d4e5",
      "allocated_at": "2026-12-08T03:00:01Z"
    }
  ],
  "ports": [
    {
      "host_ip": "0.0.0.0",
      "host_port": 8080,
      "jail_port": 80,
      "protocol": "tcp",
      "jail_id": "a1b2c3d4e5",
      "allocated_at": "2026-12-08T03:00:01Z"
    }
  ]
}
```

Addresses and ports are released only after the resource that held them is
gone (FR-059). The allocator reads both lists plus the live host before
choosing.

### 📝 `events.jsonl`

One JSON object per line, appended and `fsync`ed, never rewritten:

```json
{"schema_version":1,"timestamp":"2026-12-08T03:00:02Z","action":"jail.run","subject":"a1b2c3d4e5","outcome":"success","detail":{"address":"10.0.0.2"}}
```

`schema_version` is repeated per line because the file is a log rather than a
single document. `detail` is optional and must never contain environment
values, image contents or secrets (FR-062).

### 🧾 `<jail-id>.conf`

The `jail(8)` configuration is not JSON. It holds the parameters needed to
start the jail and is the durable source for reconciliation:

```text
demo {
    host.hostname = "demo";
    path = "/zroot/azkaban/jails/a1b2c3d4e5";
    ip4.addr = "10.0.0.2";
    devfs_ruleset = "4";
    mount.devfs;
    persist;
    exec.start = "/bin/sh /.harry-potter-start &";
    exec.stop = "/bin/sh /etc/rc.shutdown";
}
```

The file is created with mode `0600`, never sourced by a shell, and removed by
`rm`. The jail is started with `jail -f <file> -c` and stopped with
`jail -r <name>`; `jail -f <file> -r` is invalid without a name. `exec.stop`
must name a valid FreeBSD path. `run` writes `/.harry-potter-start`, which
records the command status in `/.harry-potter-exit`; reconciliation removes an
entry-point jail once the status file appears. Run-control jails boot
`/etc/rc`.

## 🔄 State Machine

| From | Event | To | Notes |
| :--- | :--- | :--- | :--- |
| — | `run` begins | `creating` | Record written before the clone. |
| `creating` | clone, address, ports and start succeed | `running` | `run -d` returns only here. |
| `creating` | any step fails | removed | Rollback; no record left running (FR-027). |
| `creating` | crash, then reconcile | `partial` | `rm` can clean it (US-8). |
| `running` | `stop` confirms the jail is gone | `stopped` | Address and ports already released. |
| `running` | `entry-point` process exits | `exited` | Exit code recorded from the jail file. |
| `running` | reconcile finds no process and no dataset | `error` | Never reported as running (FR-056). |
| `stopped` | `rm` succeeds | removed | Dataset, address, ports and rules gone. |
| `partial` | `rm` succeeds | removed | Removes whatever residue exists. |
| `error` | `rm` succeeds | removed | Same path as `partial`. |

`removing` is reserved for Phase 3 and is not produced in Phase 1.

## ✅ Validation Rules

- `schema_version` must equal `1`; a higher value refuses, a lower value is
  missing or corrupt and refuses as well.
- `id` matches `^[0-9a-f]{10}$` and is unique among jails.
- `name` is unique, matches the documented jail-name rule, and is not empty.
- `address` is inside the configured block, is not the network, broadcast or
  gateway address, and appears at most once in `ports.json`.
- `host_port` and `jail_port` are in `1..65535`; `protocol` is `tcp` or `udp`;
  a `(host_ip, host_port, protocol)` tuple appears at most once.
- `runtime_mode` is `entry-point` or `run-control`; the stored value is
  canonical even when the flag used a synonym.
- `network_mode` is `loopback-alias`.
- `encoding_version` is `1` for new records; a dataset with an older version is
  renamed by reconcile, never destroyed.
- Reject an encoded dataset component that is empty, `.`, `..` or longer than
  200 bytes before calling `zfs create` (FR-054).

## 🔐 Atomic Write Protocol

For `jails.json`, `images.json` and `ports.json`:

1. acquire the exclusive `flock` on `state.lock`;
2. write the complete document to `<file>.tmp` in the same directory;
3. `fsync` the temporary file;
4. `rename` it over the target;
5. `fsync` the containing directory;
6. release the lock.

For `events.jsonl`: open with `O_APPEND`, write one line, `fsync`, close.

A reader never takes the lock. It reads the whole file and validates
`schema_version` before use. A parse failure names the path and refuses; the
file is never overwritten.

## 🧭 Reconciliation Rules

Every command that reads state runs:

1. `jls --libxo json` for running jails;
2. `zfs list -H -p -o name` for datasets;
3. state load and `schema_version` validation;
4. per-record classification:

| State | Jail process | Dataset | Result |
| :--- | :--- | :--- | :--- |
| `running` | present | present | running |
| `running` | absent | present | stopped |
| `running` | absent | absent | error |
| `creating` / `partial` | any | any | partial |
| `stopped` / `exited` | present | present | running (corrected) |
| `stopped` / `exited` | absent | present | unchanged |

Corrections are appended to `events.jsonl`; records are never deleted
silently. The matching key is the stored name and JID, never the dataset path
(R-16).

## 🔁 Versioning and Migration

- `schema_version` covers the JSON record shape; a bump needs a documented
  migration and a refusal on unknown higher versions.
- `encoding_version` covers the dataset-name codec; a bump makes `reconcile`
  rename `potions/<old>` to `potions/<new>` idempotently, update the record and
  the `harry-potter:encoding` property, and append an event. A crash between
  the rename and the record update is recovered because the dataset property
  and the record both record the version (SC-010).
- A rename never destroys and recreates a dataset, so snapshots and clones
  survive.

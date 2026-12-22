# 🗃️ State Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md`

## 🎯 Scope and Guarantees

All durable state stays JSON under `<data_dir>` (mode `0700`, files `0600`)
with atomic temp-file write, fsync and rename, exclusive `state.lock` for
mutations, and append-only `events.jsonl`. No database, daemon, cgo or network
writer is introduced. Readers reject corrupt or newer schema versions without
mutating files; migration writes happen under the lock and record an event.

## 📂 Schema Versions and Migration

| File | Phase 3 version | Previous versions | Migration and compatibility |
| :--- | :--- | :--- | :--- |
| `jails.json` | `schema_version: 2` | v1 | v1 records gain zero-valued stop signal/timeout, extended mount metadata and limit state; fields are persisted together atomically on write. |
| `images.json` | `schema_version: 3` | v1, v2 | Preserve images, layers, tags, digests, config and encoding fields; add `stop_signal`, `healthcheck` and `volumes` to config. Layer arrays and Phase 2 metadata remain unchanged. |
| `volumes.json` | `schema_version: 1` | absent | Missing file loads as an empty v1 document; invalid JSON/version is corrupt, not silently replaced. |
| `builds.json` | `schema_version: 1` | v1 | Unchanged Phase 2 build transaction shape. |
| `ports.json` | `schema_version: 1` | v1 | Unchanged address/port allocation shape. |
| `events.jsonl` | `schema_version: 1` | v1 | Append-only; new event actions and bounded detail keys, existing readers remain compatible. |

### `jails.json` v2 record additions

```json
{
  "schema_version": 2,
  "jails": [
    {
      "id": "a1b2c3d4e5",
      "name": "demo",
      "image": {"identity": "demo:latest@sha256:...", "repository": "demo", "tag": "latest", "digest": "sha256:..."},
      "state": "running",
      "stop_signal": "SIGQUIT",
      "stop_timeout": 10,
      "mounts": [
        {"source": "dataset", "destination": "/data", "type": "volume", "volume_name": "data", "anonymous": false, "origin": "explicit", "read_only": false}
      ],
      "resources": {"cpus": "1", "memory": "256m", "pids_limit": 64},
      "applied_resources": {"cpus": "1", "memory": "256m", "pids_limit": 64}
    }
  ]
}
```

Required invariants: unique 10-hex IDs and names; valid state/runtime/network
enums; valid image reference; `stop_timeout >= 0`; valid POSIX signal or empty;
normalized absolute unique mount destinations; no mount destination escaping
the jail root; volume names resolve to a recorded named volume; `origin` is
`explicit`, `volumes-from` or `image-volume`; limits use canonical valid values;
applied values are only records confirmed on the host.

### `images.json` v3 record additions

```json
{
  "schema_version": 3,
  "images": [
    {
      "identity": "demo:latest@sha256:...",
      "kind": "built",
      "config": {
        "stop_signal": "SIGTERM",
        "volumes": ["/var/lib/app"],
        "healthcheck": {
          "command": ["CMD", "/usr/local/bin/check"],
          "form": "exec",
          "interval": "30s",
          "timeout": "5s",
          "start_period": "0s",
          "retries": 3
        }
      }
    }
  ],
  "layers": []
}
```

`healthcheck` is absent/null when unset or explicitly cleared by `NONE`;
`volumes` are normalized absolute paths, unique, preserving first-declaration
order; `stop_signal` is a validated signal or empty. Existing `env`, `expose`,
`workdir`, `user`, `shell`, `entrypoint`, `cmd`, `labels` and `maintainer`
fields retain their Phase 2 validation and redaction rules; secret values are
never written to event detail, history summary or error text.

### `volumes.json` v1

```json
{
  "schema_version": 1,
  "volumes": [
    {
      "id": "d1e2f3a4b5",
      "name": "data",
      "driver": "zfs",
      "dataset": "zroot/azkaban/volumes/data",
      "mountpoint": "/zroot/azkaban/volumes/data",
      "size_bytes": 1048576,
      "anonymous": false,
      "labels": {"env": "dev"},
      "scope": "local",
      "created_at": "2026-12-22T00:00:00Z"
    }
  ]
}
```

Required invariants: unique non-empty valid names and IDs; absolute normalized
managed mountpoint under the configured volume root; dataset/mountpoint belong
together; `anonymous` is a boolean; invalid/duplicate records reject the whole
document; no host bind path is represented as a managed volume.

## 🧾 Events and Logs

- New event actions cover create/start/restart/rename/pause/unpause/kill/stop/
  wait/prune, volume create/remove/prune, limit update, session attach/copy/top,
  commit/diff/export/import, build progress warnings and prune outcomes.
- Event `detail` stays bounded and redacted; unlimited command output, ENV
  values, secrets and host-specific sensitive data are excluded. Event order is
  file append order; malformed or truncated trailing lines are reported by
  readers rather than silently dropped.
- Per-jail logs live at `<log_dir>/logs/<jail-id>.log`; log metadata (path,
  created/updated time, byte size/truncation marker) is derived or recorded in
  the jail state; removal deletes the log file only with the jail record.

## 🔄 Mutation and Recovery Rules

1. Validate all inputs and target state before acquiring/mutating resources.
2. Acquire `state.lock`; reconcile host facts (`jls`, ZFS, rules) for targets.
3. Apply host changes in dependency order: create clone -> configure/mount/limits
   -> start/attach/snapshot; record intermediate transaction state.
4. On failure, roll back in reverse order, append a failure event, preserve
   earlier unrelated resources and return a non-zero explicit error.
5. Save JSON atomically before declaring success; if the final write fails,
   report failure and leave recovery visible to the next reconciliation.
6. Interrupted operations reconcile before the next mutation: remove stale
   clones/snapshots/locks, release addresses/ports/limits, restore modified
   mounts and report unavoidable cleanup failures explicitly.

## 🔒 Compatibility Boundaries

- Unknown fields from future schemas are rejected by version checks, not
  partially accepted; higher `schema_version` values return `ErrSchemaTooNew`.
- Migration from v1/v2 preserves all previous image/layer/jail fields and
  encoding version; historical state records are not rewritten beyond schema
  shape.
- No mutable state is written outside `data_dir`, configured log directory,
  managed dataset root, per-jail config files and documented host jail/limit
  resources.

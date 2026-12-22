# 🗃️ Data Model: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md) |
**State contract**: [contracts/state.md](./contracts/state.md)

## 🎯 Purpose

This document fixes Phase 3's durable and user-visible data shapes, schema
versions, validation rules and transitions. Existing JSON stays atomic and
versioned; no database or daemon is added.

## 📂 Storage Layout

```text
<data_dir>/ (0700)
├── jails.json       # schema_version 2: jails + mounts + limits + stop signal
├── images.json      # schema_version 3: images/layers + runtime metadata
├── volumes.json     # schema_version 1: named/anonymous volume records
├── builds.json      # schema_version 1 (unchanged)
├── ports.json       # schema_version 1 (unchanged)
├── events.jsonl     # schema_version 1 append-only events
├── state.lock
├── jails/<id>.conf  # per-jail rendered config (0600)
├── build/<id>.conf  # ephemeral build config
└── logs/<jail-id>.log  # captured combined stdout/stderr

<datasetRoot>/
├── potions/<encoded-image>@base
├── layers/<layer-id>@layer
├── build/<working-id>
├── jails/<jail-id>
└── volumes/<encoded-volume>  # managed volume dataset/mountpoint
```

`<encoded-volume>` uses the existing encoding contract or a validated generated
identifier for anonymous volumes; mounts use `<jail-id>` records and nullfs
mount targets under `<datasetRoot>/jails/<jail-id>/...` or managed volume
mountpoints. Host bind paths are never rewritten.

## 🧩 Entities and Fields

| Entity | Fields and constraints |
| :--- | :--- |
| `JailExtension` (embedded in `jail.Jail`) | `StopSignal string` (empty means `SIGTERM`, otherwise validated POSIX signal), `StopTimeout int` (seconds, ≥0; default configured), `Mounts []Mount` extended with `VolumeName string`, `Anonymous bool`, `Origin string` (`explicit`, `volumes-from`, `image-volume`), `ReadOnly bool`; existing fields retained. |
| `ImageConfigExtension` (embedded in `jail.ImageConfig`) | `StopSignal string` (validated signal), `Healthcheck *Healthcheck` (`nil` means none; `NONE` stores nil with explicit cleared state), `Volumes []string` (normalized absolute jail paths, unique, order preserved). Existing metadata fields retained. |
| `Healthcheck` | `Command []string` or `Command string` with `Form` (`exec`/`shell`), `Interval`, `Timeout`, `StartPeriod` durations (positive, bounded), `Retries int` (≥0). Secrets never stored beyond existing image config redaction rules. |
| `Volume` | Existing `Name`, `Driver`, `Mountpoint`, `Options`, `Labels`, `Scope`, `CreatedAt`, plus `ID string` (10-hex), `Dataset string` (ZFS dataset), `SizeBytes int64`, `Anonymous bool`, `Labels map[string]string`; name unique, valid non-empty; managed mountpoint absolute. |
| `VolumeMount` / `Mount` | `VolumeName` or bind `Source`, `Destination` absolute normalized jail path, `Type` (`named`, `anonymous`, `bind`, `image-volume`), `ReadOnly bool`, `Origin`, reference jail ID; no destination duplicates. |
| `LimitSet` | `CPUs string`, `CPUSetCPUs string`, `Memory string`, `MemorySwap string`, `PidsLimit int64`; canonical normalized values; requested/applied distinction recorded in jail records; unsupported values fail validation. |
| `LogRecord` | jail ID, combined log file path, created/updated timestamps, byte length/truncation marker; logs remain until jail removal; no secrets intentionally logged beyond workload output. |
| `EventRecord` | existing schema 1: timestamp, action, subject, outcome, bounded redacted detail; append-only `events.jsonl`; new actions for lifecycle, volume, limit, commit/diff/export/import, prune and build progress warnings/steps. |
| `ProgressRecord` | transient build event: `kind` (`plan`, `step`, `cache`, `warning`, `result`, `error`), step index/total, safe summary, cache decision, outcome, optional bounded detail; never persisted with secrets. |

Existing `Layer`, `BuildRecord`, `Image` and `Port` shapes remain compatible;
only the new runtime metadata and schema versions above are added. State
files remain `0600` inside a `0700` data directory and writes use temp file,
fsync and atomic rename.

## ✅ Validation Rules

- Jail names are unique, validated by the existing name pattern; stop timeout
  cannot be negative; signals must parse to supported host signals.
- Mount destinations are absolute, normalized, unique per jail and cannot
  escape the jail root; volume names resolve to live records; inherited mounts
  cannot collide with different explicit mounts; explicit mounts win.
- `VOLUME` paths are absolute, normalized and deduplicated; `HEALTHCHECK`
  durations/retries cannot be negative; `NONE` clears inherited healthcheck.
- Limits accept documented decimal/unit forms, normalize to canonical values,
  reject negative/overflow/malformed values before mutation and record only
  successfully applied values.
- Logs/events reject invalid jail IDs and malformed time bounds; `--since`,
  `--until`, `--tail` are validated before opening streams.
- Image commit/import paths reject traversal, escaping symlinks, special files,
  and malformed archives before any image/tag state write.
- Volume prune/remove respects live references from jails and `--volumes-from`;
  host bind paths retain ownership/permissions and propagation modes fail
  explicitly.

## 🔄 State Transitions

- **Jail**: `created → running → stopped/exited`; `running ↔ paused`; `running`
  can be restarted, killed or stopped; `created/stopped` can start/rename/remove;
  remove/prune only eligible non-running states; every transition records an
  event and reconciles host facts.
- **Volume**: `created → mounted/referenced → unmounted → removed/pruned`; in-use
  references block `rm`/prune; `rm -v` removes only unreferenced anonymous
  volumes; shared `--volumes-from` references remain protected.
- **Limits**: absent → validated → applied → updated/cleared; failed validation
  or host application preserves prior applied values and records failure.
- **Image transfer**: jail snapshot → diff/commit layer → image/tag; export
  stream; import validated tar → single layer → image/tag; failure cleans
  temporary snapshots and never overwrites existing tags.
- **Logs/events**: append-only; log files grow until jail removal; event stream
  is read-only; prune/removal removes jail log files with their record.

## 🤝 Relationships

A `Jail` references a top `Image`/layer, zero or more `Volume` or bind mounts,
zero or one `LimitSet`, one log file and a set of port allocations. An image
has ordered layers and one `ImageConfig`. A volume can be referenced by many
jails through explicit mounts and `--volumes-from`, and its reference set must
be empty before removal/prune. Events reference subjects by stable IDs and
never contain secrets or full environment values.

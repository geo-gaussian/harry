# 🗃️ State Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: [../spec.md](../spec.md) | **Plan**: [../plan.md](../plan.md)

## 📂 Files and Schema Versions
- `jails.json` moves to `schema_version: 2` adding stop signal/timeout, extended mounts/volume references and limit state; v1 records are read and migrated atomically on write.
- `images.json` moves to `schema_version: 3` extending `ImageConfig` with `stop_signal`, `healthcheck` and `volumes`; v1/v2 records migrate while preserving Phase 2 fields/layers.
- `volumes.json` starts at `schema_version: 1` with `{schema_version, volumes: []}`; `builds.json`/`ports.json`/`events.jsonl` remain `schema_version: 1`.
- Logs live under `<log_dir>/logs/<jail-id>.log`; metadata is in jail records; removing a jail removes its log file. ZFS volume datasets live under `<datasetRoot>/volumes/<encoded-volume>`.
- All JSON writes keep `0600` in `0700` data directory, use temp file + fsync + rename and update the existing append-only event log; readers reject corrupt/newer schemas without mutation.

## ✅ Validation Invariants
- Jail IDs are 10 lowercase hex, names unique/validated; stop signal is empty or a supported POSIX signal; stop timeout ≥0; states/modes use existing enums plus Phase 3 paused/reconciled states.
- Mount destinations are normalized absolute unique jail paths; volume references exist; duplicate inherited targets fail unless identical; explicit mounts override inherited/image `VOLUME`; privileged/special/escaping paths fail before mutation.
- Image metadata has normalized unique absolute `VOLUME` paths, valid `STOPSIGNAL`/`HEALTHCHECK` syntax and timings; `HEALTHCHECK NONE` stores cleared state; secrets remain redacted.
- Volume names are unique/valid; records have ID/dataset/mountpoint/owner/anonymous/labels/timestamps; in-use references block removal/prune; bind host paths are never chowned.
- Limit values are canonicalized and validated before mutation; only successfully applied values are recorded; failures preserve prior values and append failure events.
- Events retain schema 1, bounded/redacted detail and append-only ordering; no ENV values, secrets or unbounded command output enter state or logs metadata.

## 🔄 Transitions and Recovery
- Jail operations transition created/stopped/running/paused/exited/error states with lock-held reconciliation; interrupted operations reconcile ZFS clones, mounts, limits, jails, addresses and rules before the next mutation.
- Commit/diff/export/import use temporary snapshots/clones and remove them on success/failure; source jails and existing tags remain unchanged on failure; duplicate-tag replacement matches Phase 2 semantics.
- Volume mount/remove rollback on failure; prune removes only unused eligible resources and reports per-item failures without deleting in-use data.
- Existing `state.lock`, reconcile hooks and atomic error classes are reused; no daemon or background writer exists.

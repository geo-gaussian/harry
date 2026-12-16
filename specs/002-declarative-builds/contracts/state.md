# 🗃️ State Contract: Phase 2 — Builds, Layers and Migration

**Feature**: `002-declarative-builds` |
**Spec**: [../spec.md](../spec.md) |
**Plan**: [../plan.md](../plan.md) |
**Data model**: [../data-model.md](../data-model.md)

## 🎯 Scope

This contract fixes Phase 2 state files, schema versions, locking, atomic
replacement, migration, validation, events and reconciliation guarantees. Record
shapes live in [data-model.md](../data-model.md); interfaces live in
[internals.md](./internals.md).

## 📂 Files, Modes and Schema Versions

| Path | Mode | Schema | Written |
| :--- | :--- | :--- | :--- |
| `<data_dir>` | `0700` | — | Once by `host-setup` |
| `<data_dir>/jails.json` | `0600` | 1 | Atomic replacement |
| `<data_dir>/images.json` | `0600` | 2 | Atomic replacement (images + layers) |
| `<data_dir>/builds.json` | `0600` | 1 | Atomic replacement (active build transactions) |
| `<data_dir>/ports.json` | `0600` | 1 | Atomic replacement |
| `<data_dir>/events.jsonl` | `0600` | 1 per line | Append + `fsync` |
| `<data_dir>/state.lock` | `0600` | — | `flock` target |
| `<data_dir>/jails/<id>.conf` | `0600` | — | Created/removed with jail |
| `<data_dir>/build/<id>.conf` | `0600` | — | Created/removed with build step |

Existing Phase 1 JSON atomic write protocol (temp file in same directory, final
mode, `fsync`, rename, directory `fsync`; stale `.tmp` ignored/overwritten) is
unchanged. `events.jsonl` remains one newline-terminated write + `fsync`; a
partial trailing line is corruption and is never silently dropped.

## 🔒 Locking

- One exclusive non-blocking `flock(LOCK_EX|LOCK_NB)` on `state.lock`, held for
  the full mutating operation. `hp build` holds the lock from before parsing/
  planning through all layer/jail/image registration and cleanup; concurrent
  `build`/`tag`/`run`/mutating operations fail with `ErrLocked` naming the lock
  path and change nothing.
- Read-only commands (`history`, `images`) may read without mutating; any write
  path always acquires the lock first.
- Lock release happens on normal return, error, and process crash; no lock file
  content/pid is trusted for correctness.

## 🖼️ `images.json` v2 Rules

- `schema_version` 2 is required on write; readers accept v1 and v2. Unknown
  higher versions return `ErrSchemaTooNew` with path and version and are never
  rewritten. Corrupt/missing required fields return `ErrStateCorrupt` with path;
  readers never overwrite corrupt files.
- Each tag image record has unique `identity` (`repository:tag@sha256:<hex>`),
  canonical repository/tag/digest, valid `kind` (`pulled`/`built`) and Phase 1
  fields preserved. Built records have consistent `base_image`, ordered `layers`
  matching existing layer records and top layer dataset/snapshot; pulled records
  retain dataset/snapshot/encoding validation.
- Each layer record has unique `identity` (`sha256:<64hex>`), valid parent
  (base digest or existing layer), mode `docker`/`bsd`, dataset under
  `<root>/layers/`, snapshot `layer`, non-negative size, timestamp and safe
  instruction summary without ENV values/secrets. Layer records may be
  unreferenced (completed cache from failed/interrupted builds) and remain
  reusable until explicit unreachable cleanup.
- Tag moves update only the target tag record; multiple records may share digest/
  layers/metadata/dataset references. `rmi` checks references from jails and
  dependent built images before removing the final reference; unreachable layer
  datasets are destroyed in reverse dependency order with bounded busy retries.
- `ImageConfig`/`CommandSpec` validation: shell non-empty array; command form is
  `exec` or `shell` with args/command exclusivity; resolved IDs valid;
  `ENV`/secret values are stored only in config metadata, never printed.

## 🛠️ `builds.json` v1 Rules

- Active build records use 10 lowercase hex IDs; working dataset under
  `<root>/build/`, jail name `hp-build-<id>`, config under
  `<data_dir>/build/<id>.conf`, address inside configured subnet and not
  equal to any `ports.json` allocation; timestamps parse as UTC. IDs/datasets/
  jail names/addresses are unique among records.
- A build record is created/updated under the state lock before host resources
  are created and removed on success/failure. Completed layer records are
  separate from the build record and must survive its removal.
- Records never contain build-context contents, ENV values, output logs or
  secrets; only cleanup-relevant paths/identities.

## 🔁 Migration and Backwards Compatibility

| Condition | Behaviour |
| :--- | :--- |
| `images.json` missing | Empty v2 document; no migration event |
| `images.json` v1 | Load legacy records and convert in memory to v2 defaults (`kind: pulled`, empty layers/config, legacy labels copied); read succeeds without writing |
| First mutating operation after v1 | Atomically rewrite as v2 and append `state.migrate` with safe counts/versions; crash before rename leaves v1, after rename leaves v2 |
| `images.json` v2 | Normal load |
| `images.json` newer than 2 | Refuse with `ErrSchemaTooNew`; do not write |
| `builds.json` missing | Empty v1; first build creates file |
| `builds.json` corrupt/newer | Refuse with path/observed version; do not write |
| `jails.json`/`ports.json`/`events.jsonl` v1 | Unchanged Phase 1 handling; newer/corrupt refused |

Phase 2 migration never deletes pulls, jails, snapshots, clones or datasets; all
old identities/datasets remain valid. `MigrateImages` encoding migration remains
authoritative for pulled image dataset names.

## 🔁 Reconciliation Contract

Reconciliation runs under the lock before mutating/reporting image/build state
and appends one event per correction:

1. Load/migrate/validate images/builds/jails/ports state; unknown newer/corrupt
   versions stop cleanly without writing.
2. For every stale `builds.json` record: stop/remove `hp-build-<id>` jail,
   remove `build/<id>.conf`, unmount/destroy `<root>/build/<id>` with bounded
   retries, release its loopback address/alias, remove the record; emit
   `build.reconcile`. A live build cannot share the lock, so any record found
   while locked is stale. Published `layers/` datasets are preserved.
3. Scan build config/dataset prefixes for orphan working clones/configs with no
   record and clean/report through the same bounded paths; never destroy
   `layers/` datasets by prefix scan without explicit reference analysis.
4. Validate layer/image records against ZFS; missing referenced dataset/snapshot
   is reported as error/corruption for the command, unknown unreferenced layer
   datasets are reported rather than silently deleted while reusable.
5. Apply Phase 1 jail/port reconciliation rules unchanged; build address leases
   are handled only from `builds.json`.

## ⚠️ Error Taxonomy

| Error | Meaning | Result |
| :--- | :--- | :--- |
| `ErrLocked` | Another process holds `state.lock` | Exit 1, names lock path, no change |
| `ErrStateCorrupt` | Parse/required field/invariant failure | Exit 1, names path/reason, never overwrites |
| `ErrSchemaTooNew` | Unknown higher schema version | Exit 1, names path/version, upgrade required |
| `ErrImageNotFound` / `ErrAmbiguousImage` | Missing/ambiguous image reference | Exit 1, names reference, no change |
| `ErrImageReferenced` | Last reference still used by jail/dependent image | Exit 1, names referencing items, no removal |
| `ErrLayerConflict` | `--no-cache` rebuilt content differs from existing immutable layer | Exit 1, names layer identity, leaves immutable/image state unchanged |
| `ErrBuildCleanup` | Cleanup/rollback could not release a worked resource | Exit 1, joins cleanup details, reports residue for reconcile |

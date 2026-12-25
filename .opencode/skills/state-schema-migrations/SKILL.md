---
name: state-schema-migrations
description: Use when changing persisted state schemas, validators, migrations, atomic state file writes, locking, event logs or compatibility and corruption tests.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout with Go and repository checks; tests must not require host privileges or mutate developer state directories.
---

# 🗃️ State Schema and Migration Workflow

Use this skill for persisted state work in `internal/state/` and callers that
read or write versioned state. Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md), the
[state contract](../../../specs/003-operational-parity/contracts/state.md)
and the
[data model](../../../specs/003-operational-parity/data-model.md) first; they
remain canonical.

## 📐 Schema Versions and Validation

- Keep the documented versions and formats: `jails.json` v2, `images.json`
  v3, `volumes.json` v1, `builds.json` v1, `ports.json` v1 and append-only
  `events.jsonl` v1. Never silently rewrite older documents on read.
- Reject corrupt JSON, unknown fields that violate the schema, missing
  required fields and newer schema versions with typed errors such as
  `ErrStateCorrupt` and `ErrSchemaTooNew`. Reject the whole document when a
  record is invalid; never silently repair or partially accept it.
- Validate identifiers, unique names and IDs, enum values, normalised paths,
  datasets and mountpoints, resource limits, mounts, labels, options and
  metadata invariants in the owning `validate` methods. Keep redaction and
  secret-handling rules consistent with image and event contracts.
- When a schema changes, update the validator, migration helpers, JSON tags,
  model documentation and tests together. Ensure newer binaries refuse old
  shapes through explicit validation rather than accidental zero values.

## 💾 Persistence and Concurrency

- Use the existing `state.Store` interface and `FileStore`: lock with
  `Lock`, load and validate, mutate in memory, then atomically replace through
  temporary file, fsync and rename. Files are `0600` inside a `0700` data
  directory; writes stay inside the configured data directory.
- Preserve the exclusive `state.lock` for mutations, release it on every
  path and surface lock, write, sync, rename and close errors distinctly.
- Keep event writes append-only: validate actions and outcomes, require a
  trailing newline before appending, fsync and use `SafeDetail` for bounded,
  non-sensitive detail. Never log environment values or secrets.
- Legacy reads convert v1/v2 documents in memory. Writes rewrite them in the
  current version and append `state.migrate` with safe detail only when the
  previous on-disk document was legacy. Keep migrations deterministic and
  preserve unrelated records and fields.

## 🧪 Testing and Verification

- Add validator table cases for each invariant, missing, corrupt and newer
  schema errors, round-trip save/load and migration idempotence. Use the
  existing `fakeFileSystem` and `fakeFile` seams to exercise every write,
  sync, rename and close failure path.
- Store fixtures under the package `testdata/` when they test legacy shapes;
  keep single-line inputs inline only. Never read real host state directories
  in tests. Maintain 100% statement coverage and run `make coverage-gate`.
- Follow the `pull-request-lifecycle` skill for ticket, branch, checks, pull
  request and maintainer merge.

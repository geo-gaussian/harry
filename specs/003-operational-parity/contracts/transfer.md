# 🖼️ Jail-to-Image Transfer Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md`

## 🎯 Identity and Layer Model

Jail-to-image operations reuse the Phase 2 layer, parent, digest, image and
history identity model: a committed jail produces a new immutable layer whose
identity is derived deterministically from its parent image layer and the
normalized filesystem change set (with metadata identity), and image digest
derives from the top layer chain. Import creates a single-layer image with
deterministic identity from the validated archive content/metadata. Existing
immutable layers, tags and images are never mutated or overwritten on failure;
duplicate tag replacement follows Phase 2 tag semantics only after successful
publication.

## 🛠️ Command Contracts

### `harry commit [OPTIONS] JAIL [REPOSITORY[:TAG]]`

- Accepts `-a/--author`, repeatable `-c/--change`, `-m/--message` and
  `-p/--pause`. `REPOSITORY[:TAG]` defaults as documented for image naming.
- The source jail's root filesystem changes relative to its image snapshot
  become a new layer; the jail record/state is not removed or modified.
- `--pause` pauses a running jail for a consistent snapshot and resumes it
  afterwards; pause/snapshot/resume failures preserve source state where
  possible and never publish partial image/tag records. Temporary clones and
  snapshots are cleaned on every exit path.
- `--change` accepts only validated metadata/config instructions compatible
  with Phase 2/3 metadata (`ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`,
  `MAINTAINER`, `ENTRYPOINT`, `CMD`, `VOLUME`, `STOPSIGNAL`, `HEALTHCHECK`);
  file-mutating (`RUN`, `COPY`, `ADD`, `FROM`) or malformed instructions fail
  before publication. History records the message/author with secrets
  redacted.

### `harry diff JAIL`

Compares the jail root filesystem against its image snapshot and reports
`added`, `changed` and `deleted` entries with paths and kinds in table or
structured output. It is read-only, handles concurrent changes through a
consistent snapshot or explicit error, and fails explicitly when the parent
snapshot/layer is unavailable.

### `harry export [-o|--output FILE] JAIL`

Writes a normalized safe tar stream (stdout by default, atomic `-o` file path)
of the jail root filesystem. Regular files, directories, permitted symlinks,
modes and ownership metadata follow the archive safety rules; traversal,
escaping links, special files and unsupported entries fail before output
publication where possible. Mounted named/anonymous/bind volumes and runtime
virtual filesystems (`devfs`/`proc`-like mount points) are excluded from tar
content. Read/write failures exit non-zero and `-o` leaves no claimed-complete
partial artefact.

### `harry import [OPTIONS] FILE|- [REPOSITORY[:TAG]]`

Accepts local uncompressed, gzip or bzip2 tar files or stdin only, detected by
content; remote URLs are explicitly rejected until Phase 5 and other
containers/compressions fail explicitly. Accepts `-c/--change` (same metadata
subset as `commit`) and `-m/--message`. Before publication it validates archive
container/compression, size/bounds, traversal paths, escaping/symlink policy,
special files and truncation; invalid archives fail with no image/tag record or
dataset residue. The imported image is a single immutable layer with
deterministic digest, metadata configuration and history entry; duplicate tags
follow Phase 2 rules.

## 🧯 Failure and Cleanup Rules

| Situation | Required handling |
| :--- | :--- |
| Pause/snapshot failure during commit | Resume when possible; source jail remains, no partial image/tag/layer. |
| Commit/import publication failure | Remove temporary snapshot/clone/dataset; leave previous image/tag state unchanged; append failure event. |
| Export read/stdout/file error | Exit non-zero, remove/unlink partial `-o` file, do not report success. |
| Import unsafe/truncated archive | Reject before publication; no temporary dataset/image/tag residue. |
| Concurrent write during diff/commit/export | Use snapshot isolation or return an explicit stable error; never silently produce inconsistent content. |
| Metadata change contains secret | Redact from history and error output; never expose ENV values/secrets. |

## 🧪 Test Obligations

Fixture trees cover added/changed/deleted diff kinds, modes, symlinks and
excluded mounts/virtual filesystems. Commit tests cover
parent/digest/history, metadata `--change` subset, pause/snapshot failures,
duplicate tag semantics, cleanup and event logging. Export/import tests cover
uncompressed/gzip/bzip2 tar round trips, stdin, `-o`, unsupported containers,
traversal/escaping/special/truncated archives and no residue. E2E modifies a
real jail, commits/runs, diffs, exports/imports and verifies failure injection
and residue cleanup.

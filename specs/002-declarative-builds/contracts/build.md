# 🏗️ Build Engine Contract: Phase 2 — Layers, Cache, Cleanup and Build Jails

**Feature**: `002-declarative-builds` |
**Spec**: [../spec.md](../spec.md) |
**Plan**: [../plan.md](../plan.md) |
**Data model**: [../data-model.md](../data-model.md) |
**CLI**: [cli.md](./cli.md)

## 🎯 Scope

This contract fixes build execution, canonical hashing, ZFS layer publication,
cache lookup, `--no-cache` collision handling, working-clone/build-jail
lifecycle, failure cleanup, ephemeral build networking/resolver handling and the
events/warnings produced by `hp build`. Parser/profile rules live in
[jailfile.md](./jailfile.md); state shapes live in
[data-model.md](../data-model.md).

## 🔁 Build Pipeline

1. Validate CLI mode flags/flags and root requirement.
2. Acquire the exclusive state lock; fail with `ErrLocked` before mutation when
   held. Run reconciliation of stale builds/state, then discover/parse/validate
   the build file/context and plan every instruction before changing host state.
3. Resolve the `FROM` parent image; compute the instruction plan, effective
   metadata and deterministic layer identities (base-to-top).
4. Execute instructions in order, using a cache hit or a cache miss path per
   step:
   - **hit**: reuse the immutable `layers/<id>@layer` snapshot, report reuse and
     create no working clone or build jail; update metadata from the plan.
   - **miss**: create working clone `<root>/build/<build-id>` from the parent
     snapshot, apply the instruction, publish `@layer` as `<root>/layers/<id>`
     and record the layer; destroy the working clone on failure.
5. Register the image/tag records with final metadata/layer chain only after all
   instructions succeed; append `build.complete`; release the lock.
6. On any failure/interruption, clean the active BuildRecord resources (working
   clone/staging snapshot, ephemeral jail/config, ephemeral address), record a
   failure event and register no image/tag; completed cached layers remain
   reusable.

Cache hits skip instruction execution; the resulting image metadata outside the
filesystem (ENV/LABEL/WORKDIR/USER/SHELL/ENTRYPOINT/CMD/MAINTAINER) is
deterministically recomputed from the parsed plan and cached layer metadata.

## 🔢 Canonical Layer Hash and Digest

Layer identity is `sha256:<64 lowercase hex>` computed with SHA256 over a
domain-separated, length-prefixed canonical byte stream `harry-potter-layer-v1`.
Every byte sequence field is written as an 8-byte big-endian unsigned length
followed by the exact bytes; list/map fields write an 8-byte count first (maps
at each instruction are sorted by key; modifier names/repeated values sorted; list
order-sensitive arguments keep their parsed order). The ordered fields are:

1. domain literal `harry-potter-layer-v1`;
2. parent identity: base image digest (`sha256:<checksum>`) for the first
   instruction, or the previous layer identity;
3. resolved profile: `docker` or `bsd`;
4. instruction kind (normalised uppercase);
5. instruction form (for example `exec`/`shell` for `RUN`/`ENTRYPOINT`/`CMD`,
   or empty for single-form instructions);
6. normalised arguments and metadata values, with maps sorted and collection
   fields represented canonically; `ENV` values are included in the hash input
   but never in history/log/event summaries;
7. sorted modifiers (`--chown`, `--chmod`, `--exclude` values/patterns as
   applicable), including modifier values;
8. skipped-directive classification (`false`, or `skipped:<phase>` for a known
   deferred standalone directive);
9. for `COPY`/`ADD`, the canonical content digest:
   - local files/directories: SHA256 over sorted selected entries (relative
     path, entry type, ordinary permission bits, ownership modifiers, symlink
     target and file content SHA256/length); symlink targets are hashed as
     targets, never followed; special files are rejected;
   - extracts of content-detected local tar archives: SHA256 of the raw archive
     bytes and length plus the selected archive content metadata needed for
     deterministic extraction; plain copied files use the tree digest above.

Timestamps, host paths, excluded paths/files, build-host UID/GID, unrelated
environment variables and secrets do not enter the hash. A layer's `Identity` is
the digest string; its dataset component is the 64 hex digits without `sha256:`.

A built image's canonical digest is its top layer identity; ordered `Layers`
are base-to-top. Identical inputs, context contents, profile and base image are
therefore deterministic across hosts and architectures for identical
architecture base archives; architecture-specific base digests/checksums are
recorded as expected differences at the arm64 parity exit.

## 🗂️ ZFS Layer and Working Clone Operations

- `host-setup` prepares `<root>/layers` and `<root>/build` alongside
  `<root>/potions` and `<root>/jails`.
- A cache-miss step creates `<root>/build/<build-id>` by cloning the parent
  snapshot (`potions/<encoded>@base` or `layers/<parent-id>@layer`), mounts it
  for filesystem work (`COPY`/`ADD`/modifiers/user resolution/`RUN`), applies
  the instruction, snapshots the working dataset as `@layer`, renames the
  working dataset to `<root>/layers/<layer-id>`, and sets layer user
  properties. The working path no longer exists on success; failure destroys it
  recursively with bounded retries, including any staging snapshot.
- `host-setup`/reconcile create missing `layers`/`build` parents idempotently;
  dataset paths are derived, never identity keys. Layer datasets/snapshots are
  immutable to builds; cleanup unmounts before destroy and tolerates busy
  datasets with bounded retries.
- Built image records reference the top layer dataset/`layer` snapshot so
  `hp run` clones the top layer exactly as it clones a pulled base snapshot.

## ♻️ Cache Lookup and `--no-cache`

- A cache hit requires a matching `layers[]` record and the ZFS snapshot
  `layers/<id>@layer` with matching user properties; a missing record/snapshot
  is a miss (and a dangling record is reported/refused per state contract rather
  than silently reused).
- A cache hit performs zero instruction execution and zero working-clone/jail
  creation; output identifies the step as reused as specified in the CLI
  contract.
- `--no-cache` bypasses lookup and executes every instruction in fresh working
  clones. If a resulting deterministic layer identity already exists, the engine
  compares the rebuilt filesystem tree/attributes with the immutable layer; if
  identical, it removes the new working clone and reuses the immutable snapshot;
  if different, it removes the working clone, fails with an explicit
  immutable-layer conflict naming the identity, leaves images/tags/state
  unchanged and records a failure event. Immutable layers are never overwritten.
- Changing instruction/modifier/selected content/profile/skipped classification
  at position N invalidates N and descendants while earlier layers remain
  cache hits; changes to excluded files do not invalidate.

## 🚀 Build Jails and `RUN`

- `RUN` executes inside an ephemeral build jail named `hp-build-<build-id>` with
  config at `<data_dir>/build/<build-id>.conf` (0600), created/removed by a
  build-jail seam over the Phase 1 jail adapter. It is not in `jails.json`,
  never appears in `hp ps`, publishes no ports and has no user-visible state.
- Shell-form `RUN` executes through the image `SHELL` (default `/bin/sh -c`);
  JSON exec form passes arguments separately. No host shell interpolation is
  used. Environment, working directory and user metadata apply; stdout/stderr
  are captured with bounded buffers and a non-zero exit/timeout fails at the
  instruction with the instruction and bounded stderr, cleaning the working
  clone/jail/resources and registering nothing.
- Build jails use the Phase 1 shared host network stack. Each active build takes
  an ephemeral address lease recorded in `builds.json` (excluding configured
  user allocations/host aliases), applied/released through the loopback seam.
  Network-dependent commands (for example FreeBSD package installation) must
  work on cache miss; cache hits do not execute/download. Host resolver data is
  injected temporarily for the build jail from a testable host-file seam,
  excluded/removed before layer snapshot, and never appears in layers, state,
  events or logs; original image resolver files are preserved. Failures leave no
  lease, alias, resolver or jail residue; reconcile cleans stale BuildRecords.
- `RUN --network`, isolated network modes and VNET remain Phase 6/Phase 4;
  shared-stack reachability limits are documented.

## 🛡️ Copy, `ADD` Archives and Modifiers

- Context resolution validates relative paths/sources, symlinks escaping the
  context and special files; strict Docker mode matches Docker source
  normalisation; BSD mode rejects absolute/`..` sources and escaping path
  expressions as defined in the profile contract.
- `ADD` content-detects local tar archives by magic/content: uncompressed tar,
  gzip and bzip2 are extracted into the destination, merging with existing
  directories and resolving file conflicts per-file as Docker specifies; plain or
  unrecognised files copy normally; detected unsupported compression (`xz`,
  `zstd`), remote/Git URLs, stdin and `--unpack` fail naming Phase 6. Extraction
  validates every entry before writing (reject absolute paths, `..`, escaping
  links, device/FIFO/socket/other special files, corrupt archives and
  over-limit size/count/depth) and cleans the working clone on failure.
- Ownership defaults to `root:root`; tar implicit UID/GID are ignored in BSD
  mode (and Docker mode follows verified Docker defaults); `--chown` resolves
  image users/groups/numeric IDs per Docker rules. Ordinary permissions are
  preserved; BSD mode strips implicit setuid/setgid with a warning and allows
  explicit `--chmod` special bits with a warning; strict Docker mode follows
  Docker permission behaviour. `--chmod` supports octal and symbolic forms in
  both profiles; `--exclude` uses repeated `filepath.Match` patterns where
  excluded matches are omitted even if matched by a source.
- Destination paths stay inside the image root; symlinks are not followed
  outside it; copy/extract/modifier failures clean the working clone and leave
  no partial snapshot or image/tag.

## 🧾 Warnings, Events and Error Safety

- Output lines and warning/summary format follow [cli.md](./cli.md); parser
  errors include source line and reason; structural Phase 6 errors include the
  owning phase. `ENV` values, secrets, context contents and host-specific
  resolver data never appear in stdout/stderr/events/state.
- Build events (`build.start`, `build.step`, `build.cache.hit`,
  `build.cache.skip`, `build.warn`, `build.fail`, `build.complete`,
  `build.reconcile`) record safe action/subject/outcome/detail only; event
  failures surface explicitly and fail the command as in Phase 1 patterns.
- The entire build runs under the state lock; one host build at a time. Crash
  recovery uses `builds.json` plus dataset/jail name prefixes and preserves all
  completed cached layers.

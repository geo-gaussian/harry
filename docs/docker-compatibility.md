# 🧭 Docker Compatibility

<!-- cspell:ignore sysvshm sysvsem sysvmsg sysvipc -->

This reference tracks the Docker-compatible surface of harry. It is the
source of truth for the README compatibility badge and is updated in the same
change as every verified feature. Planned rows describe intent and are not
evidence that a feature exists.

**Last reviewed:** 2 January 2027.

Phase 3 rows below carry verified unit, adapter and FreeBSD 14.5 E2E evidence,
with identical clean-host `amd64`/`arm64` exit results recorded in the
[Phase 3 exit report](../specs/003-operational-parity/quickstart.md#-phase-3-exit-report).
Phase 4 rows carry unit, adapter and FreeBSD 14.5 E2E evidence for the
unprivileged helper workflow, VNET networks, typed private-namespace
capabilities, live build `RUN` output, configuration migration and package
bootstrap; clean-host `amd64`/`arm64` Phase 4 exit evidence is recorded in the
[Phase 4 exit report](../specs/004-rootless-virtual-networking/quickstart.md#-phase-4-exit-report).
`Supported` and `Partial` rows describe implemented
behaviour, while `Planned` rows describe intent and are not evidence that a
feature exists.

## 📐 Status and Percentage

- **Supported** — implemented and verified by unit tests, plus E2E or hardware
  phase-exit evidence where host operations are involved.
- **Partial** — implemented with a documented limitation.
- **Planned** — scheduled for the stated phase; not yet implemented or verified.
- **Out of scope** — not planned unless [BRD.md](../BRD.md) is amended.

The badge counts
`Supported / (Supported + Partial + Planned)` across the tables below, rounded
to the nearest whole percent. Out-of-scope items are excluded from the
denominator, and partial items do not count as complete.
`make check-docker-compat` verifies that the README badge matches these counts.

The Phase 2 rows below are verified by unit tests, the FreeBSD 14.5 `amd64`
E2E job and the clean-host `amd64`/`arm64` Phase 2 exit run recorded in the
[Phase 2 exit report](../specs/002-declarative-builds/quickstart.md#-phase-2-exit-report).

## 🛠️ Build Files, Profiles and Warnings

- Build-file precedence is `-f/--file`, then `Jailfile`, `Potfile` and
  `Dockerfile`. Discovery is case-insensitive ASCII and deterministic:
  logical-name order first, then exact canonical spelling, then byte-wise
  lexicographic order; it never relies on filesystem directory order, warns on
  multiple case variants and reports the selected path and mode.
- Strict Docker mode applies to `Dockerfile`, `*.docker`, `*.dockerfiles` and
  `*.dockerfile` (case-insensitive). BSD mode applies to `Jailfile`, `Potfile`,
  `*.jail`, `*.pot`, `*.jailfile`, `*.potfile` and every unknown name or
  extension. `--strict-docker-mode` and `--strict-bsd-mode` override filename
  classification and cannot be used together.
- BSD mode shares the Dockerfile grammar and runtime composition rules for
  supported syntax while applying stricter safety where it differs: rejecting
  absolute and `..` source paths, rejecting escapes above the image root,
  defaulting ownership to `root:root`, ignoring implicit tar UID/GID, stripping
  implicit setuid/setgid bits with a warning, allowing explicit special bits
  through `--chmod`, and applying stricter archive validation. BSD mode is the
  only surface for future FreeBSD-specific extensions.
- Unknown or malformed syntax always fails. Phase 3 supports `VOLUME`,
  `STOPSIGNAL` and `HEALTHCHECK` with validation, metadata inheritance and
  cache identity instead of warning and skipping; structural or modifier
  Phase 6 syntax fails naming its owning phase.
- The discovery, mode-classification, profile-policy and deferred-classifier
  packages are implemented and unit-tested, and `harry build`/`harry image build`
  reject unsupported flags, require one tag, render the selected path, mode,
  deferred warnings and final identity, and enforce the root check. The build
  engine plans every instruction before host mutation, dispatches instructions
  through injectable copy/ADD/RUN seams under the state lock, records active
  build transactions, and registers the image tag only after all steps succeed;
  the concrete ephemeral build-jail adapter, temporary resolver handling and
  ephemeral address leases are wired into `harry build` and unit-tested; discovery,
  profile selection, warnings and build execution are E2E-verified on FreeBSD
  14.5 `amd64` and `arm64`.
- The Phase 2 state store accepts `images.json` schema 1 and 2, converts v1
  records in memory and writes v2 with a `state.migrate` event on the first
  mutation, validates layer and built-image consistency, and persists active
  build transactions in `builds.json` schema 1. Reconciliation cleans stale
  build jails, configs, working clones and address leases, reports orphan layer
  datasets without deleting completed layers, and preserves Phase 1 state. The
  build engine initialises the `layers` and `build` datasets idempotently and
  records each step's parent, staging snapshot and cleanup resources in
  `builds.json` before creating host work.
- Canonical `harry-layer-v1` length-prefixed hashing contains the
  parent identity, profile, instruction kind/form, canonical arguments and
  sorted modifiers, skipped classification and COPY/ADD content digest; fixed
  vectors cover copy, env, shell, skipped and exec forms, and excluded paths
  keep digest stability. Chained planning changes the affected layer and its
  descendants while preserving earlier layers, built-image digests resolve to
  the top layer identity, and cache lookup/decision requires matching layer
  records, immutable ZFS snapshots and layer/parent/mode properties without
  creating clones. The engine reuses cache hits without creating working
  clones or build jails, creates cache-miss working clones under `<build-id>`,
  snapshots `@layer` and publishes immutable layer datasets with
  `harry:layer`/`parent`/`mode` properties. `--no-cache` executes every
  step and compares only `zfs diff` paths against the shared parent snapshot,
  with an exact paired byte-for-byte fallback for content, modes, ownership,
  directories, symlinks and special entries. Equal rebuilt trees reuse the
  immutable snapshot; divergent trees remove the working clone and fail with
  `ErrLayerConflict` without changing image/tag state. Cache, invalidation,
  `--no-cache` reuse and cleanup remain E2E-verified on FreeBSD 14.5 `amd64`
  and `arm64`; the `--no-cache` conflict path is unit-tested.
- Build-context reading, safe copy and bounded local `ADD` handling are
  implemented and unit-tested: relative sources are validated, escaping
  symlinks and special files are rejected, Docker source normalisation and BSD
  rejection apply by profile, excluded paths do not affect canonical content
  digests, and `ADD` detects and extracts uncompressed, gzip and bzip2 tar
  archives within compressed, decompressed, file-count and depth bounds while
  rejecting xz/zstd as Phase 6. `COPY`/`ADD` modifiers resolve `--chown`
  against image databases, apply octal or symbolic `--chmod`, omit
  `filepath.Match` `--exclude` matches, preserve ordinary modes, default
  ownership to `root:root`, ignore implicit tar UID/GID in BSD mode, strip
  implicit setuid/setgid with a warning, and honour explicit special bits with
  a warning; strict Docker mode preserves archive ownership and special bits.
  Failures clean partial destination writes, and the build engine wires these
  operations into `harry build` layer steps with warnings and failure cleanup;
  modifiers, archive extraction, ownership, modes and excludes are
  E2E-verified on FreeBSD 14.5 `amd64` and `arm64`.
- Image metadata composition is implemented and unit-tested: `ENV`, `EXPOSE`,
  `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`, `ENTRYPOINT` and `CMD`
  inherit in order, `USER` resolves names and numeric IDs against image
  databases, and the full Docker `ENTRYPOINT`/`CMD` matrix (including child
  `ENTRYPOINT` resetting inherited `CMD`) produces the effective command. The
  jail start helper and attached exec wrapper apply resolved environment,
  working directory and numeric user/group without host shell interpolation.
  The build engine composes each step's metadata and final image config,
  creates `WORKDIR` directories, validates `USER` against image databases and
  resolves named users on cache hits, and records redacted instruction
  summaries and warnings in events; metadata composition, the full
  `ENTRYPOINT`/`CMD` matrix and built-image runtime application are E2E-verified
  on FreeBSD 14.5 `amd64` and `arm64`.

## 🚀 CLI and Jail Lifecycle

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Run a detached named jail (`run -d`, `--name`) | Supported | 1 | Unit-tested and E2E-verified on FreeBSD 14.5. |
| Interactive run (`run -i`, `-t`) | Partial | 1 | Inherited standard streams; raw mode and window resizing remain deferred (R-8). |
| List jails (`ps`, `ps -a`) | Supported | 1 | Unit-tested and E2E-verified, with host reconciliation. |
| Execute in a running jail (`exec`) | Supported | 1 | Unit-tested and E2E-verified; exit status is propagated. |
| Interactive exec (`exec -i`, `-t`) | Partial | 1 | Inherited standard streams; raw mode and window resizing remain deferred (R-8). |
| Stop a jail (`stop`) | Supported | 1 | Unit-tested and E2E-verified; idempotent for stopped jails. |
| Remove a jail (`rm`) | Supported | 1 | Unit-tested and E2E-verified; refuses a running jail and tears down resources. |
| Auto-remove on exit (`run --rm`) | Planned | — | Outside the approved Phase 3 scope; remains a follow-up requiring reviewed scope. |
| Environment variables at run time (`run -e`, `--env-file`) | Planned | — | Outside the approved Phase 3 scope; image `ENV` metadata is inherited at runtime and inspection redacts values. |
| Resource limits (`--cpus`, `--cpuset-cpus`, `--memory`, `--memory-swap`, `--pids-limit`) | Supported | 3 | Validated CPU, CPU-set, memory, swap and process-count limits are applied through `rctl(8)`, `cpuset(1)` or jail parameters, reported as requested and applied configuration, updated atomically per jail and cleared on removal; unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| Update limits (`update`) | Supported | 3 | Atomic validation and per-jail rollback of limits and restart policy with explicit failures; unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| Remaining lifecycle commands (`create`, `start`, `restart`, `rename`, `pause`, `unpause`, `kill`, `cp`, `wait`, `attach`, `top`, `prune`) | Supported | 3 | Shared create/run provisioning and `create`, `start`, `restart`, `rename`, `pause`, `unpause`, `kill`, `wait`, `cp`, `attach`, `top`, `stop` and `prune` support state transitions, events, `STOPSIGNAL` defaults and overrides, rollback, failure injection and zero-residue cleanup; unit-tested and E2E-verified on FreeBSD 14.5. |
| Rootless operator CLI and narrow helper (`potter`) | Supported | 4 | Normal commands run unprivileged in group `harry` against the root-owned Unix socket `/var/run/harry/potter.sock` (`root:harry`, `0660`); kernel peer authentication, strict typed operations, managed-root confinement, journals, ownership/leases, audit redaction, idempotent root `helper setup` and explicit root `helper repair` are unit/adapter-tested and E2E-verified on FreeBSD 14.5; no general-purpose daemon or setuid/setgid path is used. |
| Typed private-namespace capabilities (`--cap-add`, `--cap-drop`) | Supported | 4 | Canonical `sysvshm`, `sysvsem` and `sysvmsg` render only `"new"` private namespaces, with `sysvipc` expanding before persistence; drop wins, capabilities persist in `jails.json` v3 and appear in `inspect`, root `policy.allowed_capabilities` gates use, and `allow.sysvipc`, `inherit`, `ALL`, mixed case, blank values and raw parameters fail before mutation; default-jail ENOSYS failure, capability success, host/peer isolation, policy denial, restart persistence and residue cleanup are E2E-verified; `update` rejects mutation. |

## 🖼️ Images and Distribution

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Base image pull (`pull freebsd:<release>`) | Supported | 1 | Official FreeBSD `base.txz` archives only; registry pull is Phase 5. |
| List images (`images`) | Supported | 1 | Unit-tested and E2E-verified. |
| Remove an image (`rmi`) | Supported | 1 | Unit-tested and E2E-verified for Phase 1; extended with Phase 2 shared tag/layer rules. |
| Build an image (`build`) | Supported | 2 | Discovery, parsing, metadata composition, copy/ADD, layer hashing, cache and working-clone lifecycle, failure cleanup, live progress and quiet/`--progress` output modes are unit-tested and E2E-verified on FreeBSD 14.5 `amd64` and `arm64`; Phase 6 syntax remains planned. |
| Tag an image (`tag`) | Supported | 2 | Unit-tested and E2E-verified alias creation/move/idempotence, tag/digest source resolution and omitted-tag normalisation; tags share layers without copying. |
| Show layer history (`history`) | Supported | 2 | Unit-tested and E2E-verified ordered base-to-top chain with safe instruction summaries, redacted `ENV` values, read-only operation and omitted-tag normalisation. |
| Shared tag and layer removal | Supported | 2 | Unit-tested and E2E-verified tag alias removal without destroying shared layers/datasets; last-reference removal refuses referencing jails and dependent built images and destroys unreachable layers top-to-bottom when safe. |
| Jail-to-image operations (`commit`, `diff`, `export`, `import`) | Supported | 3 | Unit-tested and E2E-verified mutation, diff, commit and run, normalized export/import metadata and history, mount and virtual-filesystem exclusion, duplicate tags, unsafe archive rejection and cleanup. |
| Registry operations (`pull`, `push`, `login`, `logout`, `search`) | Planned | 5 | Registry distribution through the Phase 5 model. |
| Image archive transfer (`save`, `load`) | Planned | 5 | Moves images between hosts through archives. |

## 📄 Jailfile Directives and Modifiers

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| `FROM` | Supported | 2 | Single local base resolution and layer chain registration are unit-tested and E2E-verified; multi-stage builds are Phase 6. |
| `RUN` | Supported | 2, 4 | Shell and JSON forms, env/workdir/user handoff, bounded redacted/sanitised live output, ephemeral VNET build jails, temporary resolver injection and address leases are unit-tested and E2E-verified on FreeBSD 14.5; `RUN` receives a transient `ASSUME_ALWAYS_YES=yes` default for non-interactive package installs unless image `ENV` or command overrides it, without persisting it in metadata, history, cache, state or logs; `RUN --network` remains Phase 6. |
| `COPY` | Supported | 2 | Safe context resolution, copy digests, modifier application, profile semantics and cleanup are unit-tested and E2E-verified on FreeBSD 14.5 `amd64` and `arm64`. |
| `ADD` | Supported | 2 | Local plain-file copy and bounded content-detected tar/gzip/bzip2 extraction are unit-tested and E2E-verified; remote/Git sources, `--unpack` and xz/zstd remain Phase 6. |
| `ENV` | Supported | 2 | Parser, cumulative metadata composition, safe launch rendering, redacted layer/event summaries, build-step wiring, history redaction and redacted structured inspection are unit-tested and E2E-verified. |
| `EXPOSE` | Supported | 2 | Parser, cumulative metadata composition, build config registration and structured inspection are unit-tested and E2E-verified; it remains informational and never publishes ports. |
| `WORKDIR` | Supported | 2 | Parser resolution, metadata composition, build-step directory creation and runtime start helper are wired, unit-tested and E2E-verified. |
| `USER` | Supported | 2 | Parser, image database resolution, build-step validation, cache-hit final config resolution, metadata composition and numeric identity launch rendering are wired, unit-tested and E2E-verified. |
| `SHELL` | Supported | 2 | Parser, metadata composition, shell-form build `RUN` command construction and effective command resolution are wired, unit-tested and E2E-verified on FreeBSD 14.5 `amd64` and `arm64`. |
| `ENTRYPOINT` | Supported | 2 | Exec/shell forms, inheritance, child reset, the full composition matrix, top-layer clone and built-image lifecycle services are unit-tested and E2E-verified, registered by the build engine and applied by `harry run`. |
| `CMD` | Supported | 2 | Exec/shell forms and the full matrix including shell-form `ENTRYPOINT` ignoring `CMD` and runtime arguments are unit-tested and E2E-verified, registered by the build engine and applied by `harry run` for built images. |
| `COPY`/`ADD` `--chown` | Supported | 2 | Named and numeric user/group resolution against image databases and profile ownership policy are wired into build steps, unit-tested and E2E-verified. |
| `COPY`/`ADD` `--chmod` | Supported | 2 | Octal and symbolic chmod parsing/application, BSD implicit special-bit stripping with warnings and explicit special-bit warnings are wired into build steps, unit-tested and E2E-verified. |
| `COPY`/`ADD` `--exclude` | Supported | 2 | Repeated `filepath.Match` exclusion, deterministic content digest stability for omitted paths and build-engine cache integration are unit-tested and E2E-verified. |
| `LABEL` | Supported | 2 | Key/value composition, inheritance, validation, build config registration and structured inspection are unit-tested and E2E-verified without runtime side effects. |
| `MAINTAINER` | Supported | 2 | Deprecated author metadata composition, inheritance, validation, build config registration and structured inspection are unit-tested and E2E-verified. |
| `VOLUME` | Supported | 3 | Parser, cumulative metadata inheritance, layer/cache identity, managed anonymous volume application, cleanup, redacted inspection metadata and directive E2E round-trip/error coverage are unit-tested and E2E-verified on FreeBSD 14.5. |
| `STOPSIGNAL` | Supported | 3 | Parser normalisation, last-wins metadata inheritance, layer/cache identity, lifecycle stop/restart signal precedence, inspection metadata and directive E2E round-trip/error coverage are unit-tested and E2E-verified on FreeBSD 14.5. |
| `HEALTHCHECK` | Supported | 3 | Parser defaults/options/bounds, `NONE` clearing, metadata inheritance, layer/cache identity, report-only table/JSON/template inspection, history redaction, no-probe runtime checks and invalid-input no-residue E2E coverage are unit-tested and E2E-verified on FreeBSD 14.5. |

## 🏗️ Build Engine and Advanced Build Features

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Scaffold a starter `Jailfile` (`init`) | Supported | 2 | Unit-tested and E2E-verified CLI scaffolder with all Phase 2 directive and modifier examples; refuses case-insensitive variants without `--force`. |
| Layer caching and `--no-cache` | Supported | 2 | Canonical layer hashing, positional invalidation planning, ZFS snapshot/record lookup, cache-hit reuse, working-clone publication/cleanup and `--no-cache` equal-snapshot/conflict semantics are unit-tested; cache hit, invalidation, excluded-file stability, `--no-cache` reuse and failure cleanup are E2E-verified on FreeBSD 14.5 `amd64` and `arm64`. |
| Live build progress and `RUN` output (`--keep-run-output`, `--quiet`, `--progress auto, plain, tty, rawjson`) | Supported | 3, 4 | Helper-streamed stdout/stderr, line-order assembly, terminal rolling tail of at most 8 lines with success clearing and unconditional bounded failure retention, terminal-scrollback-only `--keep-run-output`, ordered `plain` lines, NDJSON `rawjson` log records with `step`/`total`/`stream`/`data`/`truncated`, and `--quiet` precedence are unit/adapter-tested and E2E-verified on FreeBSD 14.5; ENV secrets split across chunks/lines are redacted, ANSI/control/CR/binary output sanitised, lines bounded to 4096 bytes, cache hits silent, cancellation/closed stdout/helper-disconnect cleanup verified, and output never persisted. |
| `ARG` and `--build-arg` | Planned | 6 | Build-time variables and cache-key semantics. |
| `ONBUILD` | Planned | 6 | Triggers instructions when used as a base image. |
| `RUN` heredocs | Planned | 6 | Multi-line shell and copy syntax. |
| `RUN --mount` | Planned | 6 | BuildKit mount types and cache semantics. |
| `RUN --network` and similar BuildKit build modifiers | Planned | 6 | Build-time network and build modifier controls. |
| `COPY --link` | Planned | 6 | Requires defined ZFS layer semantics. |
| `ADD` `xz`/`zstd` tar extraction | Planned | 6 | Additional Docker local archive compression formats. |
| `ADD --unpack` | Planned | 6 | Controls automatic extraction of local and remote archives. |
| `COPY`/`ADD` wildcard and JSON source forms | Planned | 6 | Docker pattern matching and JSON argument form. |
| Instruction environment substitution (`$VAR`, `${VAR}`) | Planned | 6 | Docker variable expansion in supported instructions. |
| Remote/Git `ADD` sources | Planned | 6 | Remote URL/Git sources, checksums and cache semantics. |
| Multi-stage builds (`FROM … AS`, `--target`, `COPY --from`, stage cache and cleanup) | Planned | 6 | Advanced build graph and stage lifecycle. |

## 🌐 Networking

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Publish ports (`run -p`, `--publish`) | Supported | 1, 4 | Host-local, LAN and VNET NAT/pass paths verified; redirects live only in `harry/<jailID>` and network NAT rules only in `harry/net-<networkID>`; internal primary networks reject publishing before mutation; stop/rm/forced disconnect remove redirects. |
| Static jail address (`run --ip`) | Supported | 1, 4 | Selects a validated static IPv4 membership address for a single named VNET network; the loopback-alias path is legacy migration diagnostics and refuses new jails. |
| Virtual network commands (`network create`, `connect`, `disconnect`, `inspect`, `ls`, `rm`, `prune`) | Supported | 4 | Helper-owned bridge networks with deterministic IPAM, labels, internal/external mode, gateway/IP-range validation, ownership and in-use protection, `--force` prune/confirmation, per-item failures and zero interface/bridge/anchor/lease residue; unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| VNET attachment and isolation | Supported | 4 | Helper-created `epair(4)`/`bridge(4)` attachments give jails their own VNET stack with a default `harry` network, stable membership across stop/start, runtime connect/disconnect, outbound NAT/pass rules and rollback/cleanup; legacy `loopback-alias` records remain inspect/remove-only and fail migration diagnostics; unit/adapter-tested and E2E-verified on FreeBSD 14.5. |

## 💾 Volumes and Storage

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Volume commands (`volume create`, `inspect`, `ls`, `rm`, `prune`) | Supported | 3 | Named ZFS-backed create, inspect, list filtering, protected removal, prune confirmation/filters and reference protection are unit-tested and E2E-verified on FreeBSD 14.5. |
| Bind and named volume mounts (`run -v`, `--volume`) | Supported | 3 | Validation, explicit/inherited/image precedence, `ro`/`rw` modes, nullfs mount/unmount, rollback and cleanup are unit-tested and E2E-verified on FreeBSD 14.5; propagation and host-ownership options are rejected explicitly. |
| Inherited mounts (`--volumes-from`) | Supported | 3 | Copies mount references from existing jails, enforces explicit > inherited > image precedence and conflict checks, protects shared volume references and is unit-tested and E2E-verified on FreeBSD 14.5. |
| Volume mount flag (`run --mount`) | Planned | — | Outside the approved Phase 3 scope; Phase 3 uses `-v/--volume`. |
| Nullfs and ZFS volume backends | Supported | 3 | ZFS-backed named and anonymous volume datasets and metadata, nullfs mounting, unmount ordering and cleanup are unit-tested and E2E-verified on FreeBSD 14.5. |

## 🧰 System, Observability and Output

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Show version information (`version`) | Supported | 1 | Unit-tested CLI command. |
| Jail logs (`logs`) | Supported | 3 | Per-jail capture under the configured log directory, follow/tail/time/detail filters, stop/removal retention, secret redaction, explicit missing/truncated handling and synchronous reads with no background collector are unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| Resource statistics (`stats`) | Supported | 3 | Synchronous host sampling with running/all target selection, owner filtering, streamed snapshots, interruption, unavailable markers and shared formatting is unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| Events stream (`events`, `system events`) | Supported | 3 | Append-only event log reading with filters, time bounds, secret redaction, malformed/truncated reporting and shared formatting is unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| Host and storage overview (`system df`, `system info`) | Supported | 3 | Synchronous host and dataset inspection with typed usage sections, owner filtering, unavailable markers, host-query failure handling and shared formatting is unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| Prune unused resources (`system prune`, `image prune`) | Supported | 3 | Combined image, stopped-jail and optional anonymous-volume pruning plus image pruning with filters, confirmation/force, protected references and dependents, reclaimed totals, per-item failures and E2E protection/busy-failure cleanup are unit-tested and E2E-verified on FreeBSD 14.5. |
| Inspect objects (`inspect`) | Supported | 3 | Structured jail, image and volume inspection with ordered targets, redacted metadata, `--size` support and shared formats is unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| List jail ports (`port`) | Supported | 3 | Persisted per-jail port mappings with private-port/protocol filtering and shared formatting are unit/adapter-tested and E2E-verified on FreeBSD 14.5. |
| Structured output (table, JSON, Go template) | Supported | 3 | Shared table, JSON and Go-template formatting across jail, image, history, inspect, volume, port and observability surfaces with quiet mode, stable field names, template validation, metadata redaction and explicit write failures is unit/adapter-tested and E2E-verified on FreeBSD 14.5. |

## 🚫 Out of Scope

The following are not counted in the compatibility percentage and are not
planned unless [BRD.md](../BRD.md) is amended:

- OCI/Docker Hub image compatibility and Linuxulator integration;
- Docker daemon, REST or gRPC API, and remote BuildKit builders;
- Docker Compose and Swarm orchestration;
- build secrets and remote cache import/export;
- cross-architecture emulation through `--platform`;
- a graphical interface;
- BastilleBSD and AppJail compatibility, which needs separate discovery before
  scheduling.

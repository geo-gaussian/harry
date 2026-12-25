# 📋 Feature Specification: Phase 3 — Operational Parity
**Feature Branch:** `hp-336/phase-3-specification`

**Created:** 22 December 2026

**Status:** Approved — decisions OD-26 to OD-35 resolved

**Input:** HP-336 (#336); Phase 3 — Product epic (#335); Phase 3 of
[BRD.md](../../BRD.md)

## 🎯 Overview
Phase 3 completes the operational surface of harry so the CLI behaves
like a dependable local jail runtime rather than only a container creation and
build tool. Operators can create, start, inspect, pause, copy into, wait for,
rename, prune and remove jails; read logs, statistics, events and host usage;
request consistent table, JSON and Go-template output; use named and anonymous
volumes, resource limits, healthcheck metadata and image-declared volumes; and
convert jail state to and from images without a background daemon.

The Phase 1 lifecycle and Phase 2 build engine established state, ZFS snapshots,
jails, images, events and the base adapter contracts. This specification defines
the required Phase 3 user-visible behaviour and acceptance criteria. Package
layout, state schema extensions and command-to-package structure are settled in
the Phase 3 plan and interface contracts, and all Phase 3 product decisions are
recorded as resolved under **❓ Decisions**.

### 📐 Scope Boundary
**In scope — BRD FR-14 to FR-19 and the Phase 3 carried items:**

- full jail lifecycle commands: `create`, `start`, `restart`, `rename`,
  `pause`, `unpause`, `kill`, `cp`, `wait`, `attach`, `top`, `prune` and
  `stop` with image `STOPSIGNAL` support;
- observability without a daemon: `logs`, `stats`, `system events`,
  `system df` and `system info`, using an append-only event log and host
  queries;
- shared structured output for every listing and inspection surface, including
  table, JSON and Go-template forms and image metadata (`LABEL`, `MAINTAINER`
  and the other recorded Phase 2 metadata);
- named and anonymous volumes, bind mounts, `--volumes-from` inheritance,
  `run`/`create` volume mounts and image `VOLUME` declarations;
- CPU, memory, swap and process-count resource limits through `rctl(8)` or jail
  parameters where applicable, including `update` for running jails;
- jail-to-image operations: `commit`, `diff`, `export` and `import`, using the
  Phase 2 layer and image identity model;
- runtime image directives `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK`, including
  an explicit no-daemon `HEALTHCHECK` reporting model;
- system pruning and resource cleanup, including stopped jails, unused images
  and unused volumes;
- Docker-style live build progress on stdout, live cache and skipped-directive
  feedback, and `--quiet`/`-q` and `--progress` (`auto`, `plain`, `tty`,
  `rawjson`) controls;
- Phase 3 documentation, compatibility matrix, coverage, failure handling and
  clean-host amd64/arm64 exit evidence.

**Out of scope for Phase 3 or the current product horizon:**

- virtual networks, VNET jails, `epair(4)`/`bridge(4)` networks and `network` commands — Phase 4.
- registry operations (`push`, `login`, `logout`, `search`, remote `pull`), `save`, `load` and remote URL `import` sources — Phase 5 image distribution; Phase 3 `import` accepts a local file or standard input only.
- advanced build syntax and BuildKit features (`ARG`, `ONBUILD`, heredocs, `RUN --mount`, `RUN --network`, `COPY --link`, `COPY --from`, remote/Git `ADD`, `xz`/`zstd`, `ADD --unpack`, wildcard/JSON sources, instruction substitution and multi-stage builds) — Phase 6.
- a background daemon, live scheduled health probes, health-based automatic restarts, a Docker-compatible remote API, OCI/Docker Hub image compatibility, Linuxulator integration, compose-like orchestration and a graphical interface — out of scope for the current product horizon; revisit only through a reviewed BRD change.
- bind propagation modes (`shared`, `slave`, `private` and recursive forms) — a FreeBSD `nullfs` platform difference, rejected explicitly rather than silently ignored.
- automatic ownership or permission changes to host bind paths — a host-safety difference; host paths retain their ownership and permissions.
- automatic host firewall and devfs management by commands other than `host-setup`.
- Docker `--mount` volume syntax and automatic `--rm` jail removal remain follow-up conventions outside the approved Phase 3 scope; Phase 3 uses `-v/--volume` and explicit removal.
- the clean-break `harry` rename and documentation migration — Phase 3 housekeeping scope (#295), not product scope.

### 📖 Terminology
- **Created jail** — a stopped jail record whose root filesystem clone exists
  and whose configuration is ready to start.
- **Lifecycle state** — the recorded and observed state of a jail: created,
  running, paused, exited or failed, subject to the Phase 1 state model.
- **Stop signal** — the signal used by `stop` or `restart`; defaults to
  `SIGTERM` and is overridden by command flags or image `STOPSIGNAL` metadata.
- **Stop timeout** — the bounded wait before a stopped jail is killed.
- **Jail log** — append-only capture of the jail workload's standard output and
  standard error, retrievable while the jail record exists.
- **Event log** — the append-only `events.jsonl` record of state, lifecycle,
  build, image and volume actions.
- **Structured output** — the shared table, JSON or Go-template representation
  produced by listing and inspection commands.
- **Named volume** — an operator-named persistent storage object managed by
  harry and mountable into jails by name.
- **Anonymous volume** — a generated persistent storage object created for a
  declared `VOLUME` path when no explicit mount is supplied.
- **Bind mount** — an explicit host directory mounted into a jail path.
- **Volume mount** — a named or anonymous volume mounted at a jail path.
- **Resource limit** — a CPU, CPU-set, memory, swap or process-count constraint
  attached to a jail and enforced through host facilities.
- **Healthcheck metadata** — the normalised `HEALTHCHECK` command and timing
  options recorded on an image; Phase 3 reports metadata and does not schedule
  background probes.
- **Jail diff** — the list of filesystem changes in a jail relative to its
  image or parent snapshot.
- **Commit** — creating a new immutable image layer from a jail's filesystem
  changes and recording its parent, metadata and history.
- **Import/export** — transferring a jail's root filesystem as a safe local tar
  archive and creating an image from such a tar archive.
- **No-daemon model** — all Phase 3 behaviour is performed by synchronous CLI
  invocations and host queries; no long-running background service is required.

## 🎭 User Scenarios and Testing
### 👤 User Story 1 — Manage the complete jail lifecycle (Priority: P1)
An operator creates a jailed service without starting it, starts and restarts
it, renames it, pauses and resumes processes, sends signals, copies files
between host and jail, attaches to its streams, inspects its processes, waits
for its exit code, prunes stopped jails and removes it cleanly. Image
`STOPSIGNAL` metadata is honoured when stopping.

**Why this priority**: Phase 1 exposed only `run`, `ps`, `exec`, `stop` and
`rm`; operators need predictable lifecycle control for real services without
resorting to host jail commands.

**Independent Test**: Create a jail from a pulled or built image, exercise every
lifecycle command in turn, verify state, process visibility, copied files and
exit codes, and confirm no dataset, jail, address, rule or state residue remains
after removal or pruning.

**Acceptance Scenarios**:

1. **Given** a local image and no existing jail name, **When** the operator
   runs `harry create --name demo image`, **Then** a created but not running jail
   is recorded, inspectable and visible in `harry ps -a`.
2. **Given** a created jail, **When** the operator runs `harry start demo`,
   pauses and unpauses it, renames it and restarts it, **Then** each operation
   reports the resulting state, `ps` reflects it and existing configuration and
   resources are preserved.
3. **Given** a jail whose image declares `STOPSIGNAL SIGQUIT`, **When** the
   operator runs `harry stop demo` without `--signal`, **Then** the jail receives
   `SIGQUIT`, the configured stop timeout is honoured and an explicit
   `--signal` overrides the image value.
4. **Given** a running or stopped jail, **When** the operator uses `cp`,
   `wait`, `attach`, `top`, `kill`, `prune` and `rm` in their documented forms,
   **Then** files, stream behaviour, exit codes, process lists, signals and
   cleanup match the command contract.
5. **Given** stopped jails and unrelated running jails, **When** the operator
   runs `harry jail prune` with and without confirmation, **Then** only eligible
   stopped jails and their owned resources are removed and running jails are
   untouched.

### 👤 User Story 2 — Observe jails and the host without a daemon (Priority: P1)
An operator follows a jail's logs, reads live statistics, streams or filters
the event log, inspects host and runtime information and sees disk usage by
images, jails and volumes — all through synchronous CLI commands.

**Why this priority**: Operators cannot run a local jail runtime without logs,
events, statistics and capacity visibility; a daemon would violate the product's
core no-daemon contract.

**Independent Test**: Run a jail that writes to standard output and error,
perform lifecycle and volume actions, then verify `logs`, `stats`, `system
events`, `system df` and `system info` while running and after stopping, with no
background process started.

**Acceptance Scenarios**:

1. **Given** a jail writing to standard output and error, **When** the operator
   runs `harry logs` with follow, tail, timestamp, since and until options,
   **Then** the selected records are returned in the documented order and follow
   mode terminates cleanly when the jail or stream ends.
2. **Given** running and stopped jails, **When** the operator runs `harry stats`
   once and in streaming mode, **Then** live CPU, memory and process figures or
   an explicit unavailable status are shown from host queries without a daemon.
3. **Given** completed lifecycle and volume actions, **When** the operator runs
   `harry system events` with filters and time bounds, **Then** matching
   append-only events are streamed or returned in order.
4. **Given** images, jails and volumes on the host, **When** the operator runs
   `harry system df` and `harry system info`, **Then** usage and host/runtime details
   are reported, unavailable optional capabilities are identified explicitly and
   secret data is not disclosed.

### 👤 User Story 3 — Consume consistent structured output (Priority: P1)
An operator pipes listing and inspection commands into JSON or renders selected
Go-template fields, and can see Phase 2 image metadata including labels and
maintainer information in the same representation across commands.

**Why this priority**: Automation and tooling need stable machine-readable
output; inconsistent per-command formatting would make Phase 3 unusable in
scripts.

**Independent Test**: Run every listing and inspection command with default
table, JSON and Go-template output, validate JSON parsing and required fields,
and verify image metadata and invalid-format errors.

**Acceptance Scenarios**:

1. **Given** existing images, jails, volumes and events, **When** any listing
   or inspection command receives `--format json`, **Then** it emits valid JSON
   with documented field names and no mixed human-only preamble.
2. **Given** the same state, **When** the operator supplies a Go template to
   any command that documents structured output, **Then** the requested fields
   render consistently; an unknown field or malformed template fails non-zero
   before any mutation.
3. **Given** an image built with `LABEL`, `MAINTAINER`, `ENV`, `EXPOSE`,
   `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT`, `CMD` and Phase 3 directives,
   **When** the operator inspects it in any supported output mode, **Then**
   metadata is present with secrets redacted where required and values match the
   image record.

### 👤 User Story 4 — Use persistent volumes and image `VOLUME` declarations (Priority: P1)
An operator creates named volumes, mounts named or bind-mounted paths into a
jail, sees image `VOLUME` paths applied automatically, inspects usage, removes
or prunes unused volumes safely and keeps persistent data across jail removal.

**Why this priority**: Stateful services need persistent data and image-declared
volume semantics; unsafe volume handling could delete data or mount paths into
inaccessible host locations.

**Independent Test**: Create, inspect, list, reuse and remove named volumes,
run jails with named and bind mounts and image `VOLUME`, verify persistence and
mount precedence, and confirm `rm -v`, `volume rm` and `volume prune` obey
ownership and in-use rules.

**Acceptance Scenarios**:

1. **Given** no volume named `data`, **When** the operator runs
   `harry volume create data`, **Then** the volume is listed and inspectable and a
   jail can mount it at a requested path; a duplicate create fails explicitly.
2. **Given** an image declaring `VOLUME /var/lib/app`, **When** the operator
   runs a jail without an explicit mount at that target, **Then** an anonymous
   volume is created and mounted there and is reported by inspect/listing.
3. **Given** a running jail using a named volume, **When** the operator tries
   to remove or prune the volume, **Then** the operation refuses to remove
   in-use storage; after the jail is removed, `rm`/`prune` remove only eligible
   unused volumes with confirmation where required.
4. **Given** an explicit bind or named mount that conflicts with or escapes a
   declared target, **When** the operator starts the jail, **Then** the
   conflict is rejected before mutation and the jail is not partially started.
5. **Given** a source jail with named, anonymous or bind mounts, **When** the
   operator passes `--volumes-from source` to `create` or `run`, **Then** its
   mounts are inherited at their targets, explicit target mounts take
   precedence or conflicts fail cleanly, and shared volumes stay protected
   while either jail references them.

### 👤 User Story 5 — Enforce and update resource limits (Priority: P2)
An operator sets CPU, CPU-set, memory, swap and process limits when creating or
running a jail, sees them applied, and updates them on a running jail without
leaking old or partial limits.

**Why this priority**: Resource isolation prevents a jail from consuming the
host; Phase 1 supported lifecycle but not enforceable limits and `update`.

**Independent Test**: Create and run jails with valid and invalid limits,
verify applied limits through host facilities and inspection, update a running
jail, and verify unsupported or invalid changes fail before mutation.

**Acceptance Scenarios**:

1. **Given** a running jail without limits, **When** the operator updates CPU,
   memory or process limits with `harry update`, **Then** the new values are
   enforced and reported and the old limits are replaced cleanly.
2. **Given** malformed, negative or unsupported limit values, **When** the
   operator creates, runs or updates a jail, **Then** the command fails before
   starting or changing the jail and preserves existing state.
3. **Given** a jail configured with limits, **When** the operator inspects it
   or lists it with structured output, **Then** configured and applied values
   are distinguished and removal clears associated host limits.

### 👤 User Story 6 — Turn jail state into images and back (Priority: P2)
An operator inspects changes in a jail, commits its filesystem and metadata into
a new image with the same layer identity model as builds, exports the
filesystem to a local tar and imports a safe tar as a new image.

**Why this priority**: Capturing, transferring and reproducing jail state is a
core operational workflow and must preserve the deterministic image model.

**Independent Test**: Modify a running or stopped jail, inspect `diff`, commit
and run the new image, export to a file and import back, verify metadata,
digests, history and rejection of unsafe archives and mount paths.

**Acceptance Scenarios**:

1. **Given** a jail created from an image, **When** files are changed and the
   operator runs `harry commit` with a tag and optional metadata changes,
   **Then** a new image with a new layer identity and inherited metadata is
   created, the source jail is unchanged and `history` records the commit.
2. **Given** a modified jail, **When** the operator runs `harry diff`, **Then**
   added, changed and deleted paths relative to the jail's image are reported
   in table or structured output without modifying the jail.
3. **Given** a jail or local tar archive, **When** the operator runs `harry export`
   and `harry import`, **Then** a safe round trip preserves regular files,
   directories, modes, ownership where applicable and the resulting image uses
   the documented digest and history model; traversal, special files and
   oversized/invalid archives are rejected before publication.
4. **Given** a volume or runtime virtual filesystem mounted in the jail,
   **When** the operator commits or exports it, **Then** mounted volumes and
   virtual filesystems are excluded from image content and the restriction is
   documented and verifiable.

### 👤 User Story 7 — Report healthcheck metadata without a daemon (Priority: P2)
An operator declares `HEALTHCHECK` instructions in a Jailfile, sees the
normalised command and timing metadata on the image and jail, and understands
the explicit no-daemon reporting boundary.

**Why this priority**: Docker compatibility requires `HEALTHCHECK`, but a
background health loop would violate the no-daemon model and require lifecycle
semantics the CLI cannot promise.

**Independent Test**: Build images with valid `HEALTHCHECK`, `HEALTHCHECK NONE`
and inherited healthcheck declarations, inspect the resulting metadata and
verify invalid commands or options fail at parse time and no background process
is started.

**Acceptance Scenarios**:

1. **Given** a Jailfile with a valid `HEALTHCHECK` instruction, **When** the
   image is built and inspected, **Then** the command, interval, timeout,
   start period and retries are normalised and reported in table, JSON and
   template output.
2. **Given** a parent image with a healthcheck and a child instruction
   `HEALTHCHECK NONE`, **When** the child image is inspected, **Then** the
   healthcheck is explicitly cleared; a later valid `HEALTHCHECK` replaces the
   previous definition.
3. **Given** a malformed healthcheck command or timing option, **When** the
   Jailfile is parsed or a build starts, **Then** the build fails with the line
   and reason before host mutation, and no daemon or scheduled probe is created.

### 👤 User Story 8 — Reclaim unused resources safely (Priority: P2)
An operator prunes stopped jails, unused images, unused volumes and combined
unused resources, with clear confirmation, filters and reclaimed-capacity
reporting while in-use resources are always protected.

**Why this priority**: Operational parity includes reclaiming disk and ZFS
resources without risking running workloads or data in use.

**Independent Test**: Populate stopped and running jails, used and unused
volumes and images, run each prune command with confirmation and force modes,
and verify only eligible unused resources disappear and running jails remain.

**Acceptance Scenarios**:

1. **Given** stopped and running jails, **When** the operator runs
   `harry jail prune` and `harry system prune` without confirmation on a terminal,
   **Then** a prompt is shown and declining leaves state unchanged; `-f`/`--force`
   performs the documented removal.
2. **Given** unused volumes and a running jail's volume, **When** the operator
   runs `harry volume prune` or `harry system prune --volumes`, **Then** only unused
   volumes are removed and in-use or explicitly protected volumes remain.
3. **Given** prune operations across multiple resource types, **When** removal
   succeeds or partially fails, **Then** the command reports reclaimed resources
   and individual failures, leaves unrelated resources intact and records the
   outcome in events.

### 👤 User Story 9 — Verify the Phase 3 exit on both supported architectures (Priority: P3)
The Phase 3 feature set is demonstrated by unit, adapter and E2E evidence and by
an identical clean-host exit checklist on `amd64` and `arm64`, with honest
compatibility and documentation updates.

**Why this priority**: The constitution makes E2E and recorded exit evidence
binding; Phase 3 cannot be claimed from unit tests alone.

**Independent Test**: Run the full E2E suite and clean-host Phase 3 checklist
on both architectures, compare behaviour and record evidence in the Phase 3
exit report, while running the repository quality checks and documentation audit.

**Acceptance Scenarios**:

1. **Given** a clean FreeBSD 14.5 host or guest, **When** the Phase 3 checklist
   is run on amd64 and arm64, **Then** all supported Phase 3 commands, failure
   paths and teardown checks pass with only documented architecture-specific
   differences.
2. **Given** a documentation update for Phase 3, **When** compatibility,
   README, CLI reference and quickstart checks run, **Then** claims match the
   verified matrix and no historical reviewed specification is rewritten.

### 👤 User Story 10 — Follow build progress live (Priority: P2)
An operator runs `harry build` and sees Docker-style build output on stdout while the build runs: planned and executing steps with safe summaries, cache hit/miss/rebuild decisions, skipped/deferred directive warnings and completion or failure status. `--quiet`/`-q` suppresses normal build output and prints only the final image identity/digest on success, and `--progress` accepts `auto`, `plain`, `tty` and `rawjson`.

**Why this priority**: silent builds hide long-running steps and cache behaviour, and operators need live feedback plus quiet and machine-readable modes without a daemon or TUI dependency.

**Independent Test**: Run builds with cache miss, cache hit, `--no-cache`, a skipped/deferred directive, failure, `--quiet` and every `--progress` value; assert live stdout ordering, stderr errors, valid raw JSON lines, no secret leakage and unchanged cleanup.

**Acceptance Scenarios**:

1. **Given** a cache miss, **When** `harry build` runs, **Then** stdout shows each step as it starts and completes with its safe summary and cache decision before the next step, ending with the normal build result.
2. **Given** cached layers or `--no-cache`, **When** the build runs, **Then** hit/reuse or forced rebuild decisions appear live for each affected step, and skipped/deferred directive warnings appear when determined rather than only at completion.
3. **Given** `--quiet`/`-q`, **When** the build succeeds, **Then** progress, selection and warning output are suppressed and only the final image identity/digest is printed to stdout; errors remain on stderr and `--quiet` takes precedence over `--progress`.
4. **Given** `--progress auto|plain|tty|rawjson`, **When** the build runs, **Then** the selected rendering is used, `rawjson` emits valid newline-delimited JSON records for progress, warnings and the final result with no human text on stdout, and an invalid value fails before any host mutation.

### ⚠️ Edge Cases
- A jail name is duplicated, missing, invalid, renamed onto an existing name, or disappears between reconciliation and an operation.
- `start`, `stop`, `restart`, `pause`, `unpause`, `kill`, `attach`, `top` or `wait` targets a jail in the wrong state, with conflicting flags, or with an unknown or unsupported signal; a process ignores the stop signal until the timeout kills it.
- `cp` encounters missing paths, malformed `jail:path` syntax, symlink loops, special files, permission failures, or a path escaping the jail root.
- `attach` targets a stopped or non-interactive jail, stdin closes, or a detach sequence arrives while signals are proxied.
- `top` receives invalid process-list options or runs against a stopped jail; processes exit while the list is formatted.
- `logs` has no captured output, meets a truncated or rotated file, is interrupted during follow mode, or the jail is removed while following.
- `stats` observes a jail disappearing between samples, host queries fail, or a requested statistic is unavailable.
- The event log is missing, malformed at a truncated line, or receives concurrent events; filters and time bounds return no matches.
- `system df` or `system info` encounters unavailable ZFS, `pf`, jail or resource-controller queries and must report partial data explicitly rather than fabricating values.
- A volume name is invalid or already exists; a mount target is relative, escapes the jail, duplicates another target, or collides with an image-declared mount.
- A volume is in use, has dependent snapshots, is removed while used, or is orphaned by an interrupted create/remove operation; `rm` with and without `-v` must apply the documented ownership rule.
- An image `VOLUME` path is absolute or duplicated; an explicit mount overrides it; a bind source is missing, read-only or a symlink; mount setup fails after the jail clone exists and must roll back cleanly.
- A `--volumes-from` source is missing, repeated, has colliding mounts or is removed while the target remains; shared anonymous and named volumes must stay protected by reference.
- A bind propagation option is supplied or host-path ownership adjustment is requested; the CLI rejects the unsupported/dangerous request and leaves host ownership unchanged.
- Resource limits are malformed, zero, negative, exceed host capability, conflict, or the host controller is unavailable; `update` succeeds for one value and fails for another.
- `commit` targets a running jail during concurrent writes, a stopped jail, a missing base image, or fails to pause or snapshot without mutating the source.
- `diff` runs with an unavailable image layer, a large tree or concurrent writes; it must return a stable explicit result or error.
- `export` encounters a read error or closed stdout; `import` receives an empty, compressed, truncated, traversal, symlink-attack, special-file or unsupported archive and must publish no image or tag.
- `commit -c` or `import -c` receives file-mutating or malformed instructions; `HEALTHCHECK` receives invalid durations, retries, command syntax or `NONE` arguments; secrets remain redacted.
- Structured output receives malformed templates, unknown fields, non-ASCII values or write failures; commands fail non-zero without corrupting state.
- Build stdout closes or blocks mid-step, `rawjson` output is truncated, a step fails after earlier progress, warnings occur before the first or after the final step, or `--quiet`/`--progress` receive conflicting/invalid input; no state corruption or secret leak may occur.
- Prune runs concurrently with jail creation, builds or volume mounts; in-use resources are never removed and partial failures are reported.
- The CLI is interrupted or crashes during any mutation; state, ZFS clones, jails, mounts, limits, rules and event logs reconcile or report actionable recovery without orphan residue.

## 📋 Requirements
### ⚙️ Functional Requirements
#### 🚦 Jail Lifecycle
- **FR-122**: `create` MUST create a stopped jail from a local image, persist
  its configuration and filesystem clone, and not start it until `start` or
  `run` is invoked.
- **FR-123**: `start` MUST start one or more stopped jails, validate their
  images, mounts, limits and state first, and report explicit errors for
  missing, running or invalid jails.
- **FR-124**: `restart` MUST stop each eligible jail with the effective stop
  signal and timeout, then start it again with its persisted configuration;
  failures MUST leave state reconciled and report whether the jail restarted.
- **FR-125**: `rename` MUST change a jail's name atomically, reject collisions
  and invalid names, update all state, port and event references and leave no
  stale jail or alias behind.
- **FR-126**: `pause` and `unpause` MUST suspend and resume all processes of
  one or more running jails, reject wrong-state targets and leave limits and
  mounts intact.
- **FR-127**: `kill` MUST send the requested validated signal to one or more
  jails, reject invalid signals and report per-jail failures without masking
  other results.
- **FR-128**: `cp` MUST copy files and directories between host and running or
  stopped jails, support archive mode, symlink policy and quiet output, reject
  unsafe traversal and special files before partial copies where possible, and
  report per-path failures.
- **FR-129**: `wait` MUST block until one or more jails stop and print each
  jail's recorded exit code in argument order; an already stopped jail MUST
  return its recorded code without waiting.
- **FR-130**: `attach` MUST attach local standard streams to a running jail
  with documented detach, stdin and signal-proxy options and MUST fail clearly
  for non-attachable states.
- **FR-131**: `top` MUST show processes inside a jail using the jail context,
  accept documented process-list options safely and never leak host processes
  into the result.
- **FR-132**: `jail prune` MUST remove eligible stopped jails according to
  documented filters and confirmation rules, preserve running jails and report
  reclaimed resources and failures.
- **FR-133**: `stop` MUST use the explicit `--signal` when supplied, otherwise
  image `STOPSIGNAL` metadata, otherwise `SIGTERM`, honour the stop timeout and
  force-stop only after the timeout expires.
- **FR-134**: Every lifecycle mutation MUST reconcile against host jail state,
  be serialised by the state lock, record an event and leave no orphaned
  datasets, mounts, limits, addresses or rules after failure.

#### 🧩 Runtime Directives and Image Metadata
- **FR-135**: `VOLUME` MUST be accepted in both profiles, recorded cumulatively
  in image metadata and used to apply default anonymous volumes at jail
  creation/run unless overridden by an explicit mount.
- **FR-136**: `STOPSIGNAL` MUST validate POSIX signal names or numbers supported
  by the host, use last-definition-wins inheritance, be recorded in image
  metadata and affect `stop` and `restart`.
- **FR-137**: `HEALTHCHECK` MUST validate and record command, interval, timeout,
  start period and retries metadata, support `HEALTHCHECK NONE` inheritance
  clearing and be reported by inspection; no background scheduler or daemon is
  required or permitted.
- **FR-138**: Phase 3 runtime directives MUST participate in cache identity and
  history inheritance, replace the Phase 2 deferred warning/skip behaviour and
  be represented in the compatibility reference.
- **FR-139**: Image listing and inspection MUST expose Phase 2 metadata
  (`ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`,
  `ENTRYPOINT`, `CMD`) and Phase 3 directives while continuing to redact secret
  values.

#### 👁️ Observability and Host Queries
- **FR-140**: `logs` MUST retrieve captured jail standard output and error
  with follow, tail, timestamp, since, until and detail options, preserve
  ordering and terminate cleanly when the stream or jail ends.
- **FR-141**: Jail log capture MUST persist for the lifetime of the jail record,
  be stored without requiring a daemon and handle missing, truncated or rotated
  logs explicitly.
- **FR-142**: `stats` MUST report live CPU, memory and process usage for running
  jails and an explicit unavailable state where a statistic cannot be queried,
  with streaming and `--no-stream`/format options and no daemon.
- **FR-143**: `system events` and the `events` shorthand MUST read and stream
  the append-only event log with time bounds and filtering, preserve event
  order and report malformed or truncated log data explicitly.
- **FR-144**: `system df` MUST report disk usage broken down by images, jails
  and volumes, including reclaimable or unavailable information where
  determinable, using host queries without mutating state.
- **FR-145**: `system info` MUST report supported host and runtime version,
  capacity and capability information, identify unavailable optional
  capabilities explicitly and never expose secrets or sensitive host data.
- **FR-146**: `system prune` MUST remove eligible unused images, stopped jails
  and, when requested, unused volumes according to confirmation, filter and
  force options, protect in-use resources and report reclaimed and failed items.
- **FR-147**: No Phase 3 operation may require a background daemon, long-running
  scheduler or hidden host service; all background-free queries must degrade
  explicitly on host query failure.

#### 🗂️ Volumes and Mounts
- **FR-148**: `volume create`, `inspect`, `ls`, `rm` and `prune` MUST manage
  named volumes with validation, persistence, structured output and explicit
  in-use protection.
- **FR-149**: Named volumes MUST use a persistent host storage backend and
  anonymous volumes MUST be created for image `VOLUME` paths without explicit
  mounts, with deterministic ownership and no host path escape.
- **FR-150**: `run` and `create` MUST accept named and bind volume mounts and
  repeatable `--volumes-from` inheritance from existing jails, validate
  sources, target paths and conflicts before mutation, mount them with the
  documented precedence and expose mount configuration in inspection.
- **FR-151**: `rm` without `-v` MUST preserve volumes by default; `rm -v`,
  `volume rm` and `volume prune` MUST remove only eligible unused volumes,
  keep volumes referenced by any remaining jail including `--volumes-from`
  inheritance, and never delete a volume used by a running mount.
- **FR-152**: Volume, bind-mount, `--volumes-from` and image-`VOLUME` failures
  MUST roll back created clones, mounts and records without partial jail
  startup or orphan residue.

#### ⚖️ Resource Limits
- **FR-153**: `create`, `run` and `update` MUST accept validated CPU, CPU-set,
  memory, swap and process-count limits and apply supported limits through
  `rctl(8)` or jail parameters.
- **FR-154**: Resource limit validation MUST reject malformed, negative,
  unsupported or conflicting values before any host mutation and preserve old
  limits on failure.
- **FR-155**: `update` MUST change limits on running jails atomically per jail
  and report partial or failed updates without leaving unrecorded host limits.
- **FR-156**: Inspection and listing MUST report configured and applied limit
  values, and jail removal MUST clear associated limit records.

#### 🖼️ Jail-to-Image Operations
- **FR-157**: `commit` MUST create a new immutable image layer and identity from
  a jail's filesystem changes using the Phase 2 layer, parent, digest and
  history model, with tags and metadata overrides validated before publication.
- **FR-158**: `commit -c` and `import -c` MUST support the documented metadata
  instruction subset and reject file-mutating or malformed instructions before
  changing any image.
- **FR-159**: `diff` MUST report added, changed and deleted filesystem entries
  relative to the jail's image snapshot without mutating the jail.
- **FR-160**: `export` MUST write the jail root filesystem as a safe tar
  stream or file, excluding mounted volumes and runtime virtual filesystems and
  reporting read/write failures without partial image mutation.
- **FR-161**: `import` MUST accept a local tar file or standard input only,
  reject unsafe paths, symlinks, special files, malformed or unsupported
  archives before publication and create a single-layer image and optional tag
  using the documented identity and history model.
- **FR-162**: `commit`, `diff`, `export` and `import` MUST share failure
  cleanup, event logging and duplicate-tag semantics with Phase 2 builds and
  MUST NOT silently overwrite an existing image or tag.

#### 🖥️ Structured Output
- **FR-163**: Every listing and inspection surface MUST support default table
  output, JSON output and Go-template output through one shared formatting
  layer.
- **FR-164**: JSON output MUST use documented stable field names and types,
  contain no human-only preamble and fail non-zero on encoding or write errors.
- **FR-165**: Go-template output MUST expose the same data model as JSON,
  reject unknown fields or malformed templates before mutation and preserve
  table compatibility where no format is supplied.
- **FR-166**: Structured output MUST include Phase 2 and Phase 3 image
  metadata, volume and limit details, event fields and jail state consistently
  across top-level and grouped commands.
- **FR-167**: Multi-target inspection and listing commands MUST produce
  deterministic ordering and handle missing or failing targets explicitly in
  each output mode.

#### 📣 Build Progress Feedback
- **FR-173**: `build` MUST stream Docker-style progress to stdout while planning and executing, showing step position/total, safe instruction summary, cache hit/miss/rebuild decision and completion or failure before subsequent steps, while preserving the existing final result in normal mode and errors on stderr.
- **FR-174**: Skipped/deferred directive warnings with line, directive and phase MUST be emitted live on the active output stream when determined, retained in the final warning summary where applicable and never leak secret values.
- **FR-175**: `--quiet`/`-q` MUST suppress progress, selection and warning output, print only the final image identity/digest to stdout on success, keep errors on stderr and take precedence if supplied with `--progress`.
- **FR-176**: `--progress` MUST accept `auto`, `plain`, `tty` and `rawjson` with `auto` as default; invalid values MUST fail before host mutation; `auto` uses terminal-oriented output on a terminal stdout and `plain` otherwise, `plain` is line-oriented, `tty` is terminal-oriented with a plain fallback when stdout is not a terminal, and `rawjson` emits newline-delimited JSON records for the complete progress, warning and final-result stream with no human text on stdout.
- **FR-177**: Progress and raw JSON output MUST use redacted, bounded summaries and handle closed stdout or write failures explicitly without masking build state, leaking secrets or skipping cleanup and reconciliation.

#### 🛡️ Verification, Safety and Phase Exit
- **FR-168**: Every Phase 3 executable behaviour MUST have focused unit or
  adapter tests and relevant E2E coverage, including failure cleanup and
  concurrent or interrupted-operation reconciliation.
- **FR-169**: Phase 3 MUST preserve the per-package 100% statement coverage
  gate, FreeBSD amd64/arm64 cross-builds, root safety checks, atomic state
  writes and append-only event logging.
- **FR-170**: Phase 3 MUST update the CLI reference, quickstart/runbooks, README
  status, compatibility reference and alias/deferred-command statements to
  match verified behaviour without rewriting historical reviewed specifications.
- **FR-171**: The Phase 3 exit MUST record an identical clean-host amd64/arm64
  checklist and full E2E evidence, with any architecture-specific difference
  identified and no unverified claim marked supported.
- **FR-172**: Bind mounts MUST reject unsupported propagation modes explicitly,
  MUST NOT automatically change host-path ownership or permissions, and MUST
  report permission failures; managed volumes may initialise ownership only
  within their own managed storage.

### 🗂️ Key Entities
- **Jail record**: identity, name, image/layer parent, lifecycle state, runtime
  mode, command, mounts, volumes, limits, port rules, address and timestamps.
- **Image and layer record**: canonical digest, parent layer identity, build
  mode, instruction/metadata summary, tags, created time and history entries.
- **Volume record**: name or generated identity, backend location, ownership
  type, labels, creation time and mount references.
- **Volume mount**: volume or host source, jail target, read/write mode,
  ownership and creation origin (explicit, anonymous or inherited).
- **Resource limit set**: CPU, CPU-set, memory, swap and process-count values,
  configured state and applied host state.
- **Log record**: jail identity, stream, timestamp and captured output segment.
- **Event record**: append-only timestamped action, outcome, actor context and
  bounded redacted details.
- **Image change entry**: path, change kind and optional metadata for diff,
  commit, export and import operations.
- **Structured result**: typed record set consumed by table, JSON and template
  renderers for each listing or inspection command.

### 🧱 Design Constraints
- The runtime target is FreeBSD `14.5-RELEASE` on `amd64` or `arm64`; no
  daemon, container runtime or OCI dependency is introduced.
- Existing Phase 1/2 state, layer identity, cache, events, adapters and host
  ownership boundaries are extended rather than replaced.
- ZFS snapshots remain the immutable layer basis; volume storage MAY use ZFS
  datasets or nullfs mounts but MUST preserve data safely and be inspectable.
- Host commands are invoked through the existing runner seam with argument
  separation, validation and redacted error output.
- Mutating commands hold the state lock and leave recoverable state and event
  records on interruption; cleanup must be bounded and idempotent.
- Structured output is read-only except where an output error occurs; output
  failure must never mask a successful mutation or corrupt state.

## 🎯 Success Criteria
### 📊 Measurable Outcomes
- **SC-027**: Every Phase 3 lifecycle command succeeds from a created jail
  through removal or prune in the E2E suite, with correct state, process and
  cleanup observations and zero orphaned resources.
- **SC-028**: `stop` and `restart` send the configured image `STOPSIGNAL` by
  default, honour explicit overrides and timeout escalation, verified by signal
  observation and exit-state checks.
- **SC-029**: `logs`, `stats`, `system events`, `system df` and `system info`
  return verified live and historical observations with no background daemon
  present, and report unavailable host capabilities explicitly.
- **SC-030**: Every listing and inspection command produces parseable JSON and
  renders Go templates from the same model, with image `LABEL`/`MAINTAINER`
  metadata visible and invalid formats rejected before mutation.
- **SC-031**: Named, anonymous and bind-mounted volumes and `--volumes-from`
  inheritance persist and mount correctly across jail removals, respect
  precedence and reference protection, reject unsupported propagation options
  without changing host ownership and leave no volume or mount residue after
  eligible removal or prune.
- **SC-032**: Valid resource limits are enforced and reported, invalid or
  unsupported updates leave prior limits intact and removal clears all host
  limit state.
- **SC-033**: `commit`, `diff`, `export` and `import` pass round-trip and
  safety scenarios, preserve deterministic layer identity and history and
  reject unsafe or file-mutating change instructions before publication.
- **SC-034**: `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` metadata round-trips
  through build, history and inspection; `HEALTHCHECK NONE` clears inheritance
  and no daemon or scheduled probe is created.
- **SC-035**: Prune operations remove only eligible unused resources, preserve
  running jails and in-use volumes, report reclaimed and failed items and leave
  state and event logs consistent.
- **SC-036**: Unit, adapter and E2E coverage meets the 100% per-package gate and
  an identical clean-host Phase 3 exit check passes on amd64 and arm64 with
  documented evidence.
- **SC-037**: Builds emit live Docker-style progress and warning records on stdout with verified cache decisions, quiet and all four progress modes behave as specified under success and failure, and no secret or cleanup regression occurs.

## 🧯 Failure Modes and Required Handling
| Failure | Required handling |
| :--- | :--- |
| Host jail or jail target missing or in the wrong state | Reject with a clear state error before mutation; reconcile state from host facts where safe. |
| Mount or volume path escapes the jail or collides with an existing mount | Fail before creating or starting the jail; no partial clone, mount or state record. |
| In-use volume removal or prune | Refuse and name the referencing jail; never delete data in use. |
| Resource controller unavailable or limit update partially fails | Report the unsupported capability or failed limit explicitly, preserve prior values and reconcile or roll back per jail. |
| Log or event data missing, truncated or malformed | Return available records or an explicit error naming the source; never loop or invent values. |
| Host query failure in `system info`/`system df` | Report unavailable sections explicitly; exit non-zero when the command's primary request cannot be fulfilled. |
| Unsafe or malformed import/export archive | Reject traversal, escaping symlinks, special files and unsupported containers before image publication or tag mutation. |
| Commit/diff/export concurrent write or snapshot failure | Do not modify the source jail or publish a partial layer; clean up temporary snapshots and report the failure. |
| Invalid structured format or closed output stream | Fail non-zero before a mutating operation or report the output failure without claiming success. |
| Interrupted operation or crash | Reconcile host resources and state before the next mutation; preserve events and leave no silent orphan. |
| Daemon or background probe suggested as a shortcut | Reject the design; all observability and healthcheck reporting must remain synchronous and no-daemon. |

## 📌 Assumptions
- **Phase 1 and Phase 2 foundation:** state store, ZFS layer snapshots, image
  metadata, event log, jail lifecycle, port rules, runner seam and host-setup
  ownership are implemented and remain the base for Phase 3.
- **Root operator:** mutating lifecycle, volume, limit, commit/import and prune
  commands run as root on a prepared FreeBSD host; read-only listing and
  inspection may run without mutating state where documented.
- **No daemon:** all work occurs in the CLI process or through synchronous host
  commands; no background service, timer or remote API is assumed.
- **Supported volume forms:** named volumes, anonymous volumes generated for
  image `VOLUME` paths, explicit bind mounts and `--volumes-from` inheritance
  are in scope; remote volume drivers, propagation modes and automatic
  host-path ownership changes are not.
- **Supported limits:** CPU, CPU-set, memory, swap and process-count limits are
  accepted where the host exposes the required control; unsupported host
  capabilities fail explicitly rather than silently degrade.
- **Healthcheck semantics:** Phase 3 records, validates, inherits and reports
  healthcheck metadata; it does not schedule or persist live health status.
- **Structured output compatibility:** existing table output stays readable and
  stable unless a field is documented as new; JSON and Go-template modes follow
  the shared output contract.
- **Build feedback stream:** normal progress and warnings go to stdout while errors stay on stderr; `--quiet` prints only the final image identity/digest on success; `rawjson` is newline-delimited JSON; no daemon or terminal-only dependency is required. After Phase 3 supports all three formerly deferred standalone directives, no recognized directive in a valid Jailfile remains skipped; the warning channel stays available for future deferred syntax and existing build/modifier warnings.
- **FreeBSD tools and host facts:** `jls`, `jexec`, `jail`, `mount`, `umount`,
  `nullfs`, `zfs`, `rctl`, `ps`, `df` and related supported host commands are
  available as appropriate; missing optional capabilities are reported.
- **Verification environments:** `vmactions/freebsd-vm` GitHub CI, the
  disposable test guests and the pinned hardware phase-exit host follow the
  Phase 1/2 safety, no-nested-jail and clean-host protocols; emulation is
  functional parity only.

### 🧪 Verification Environments
- **amd64 CI** — the FreeBSD 14.5 E2E job runs Phase 3 scenarios for lifecycle,
  observability, structured output, volumes, limits, directives, jail-to-image
  operations, pruning, failure cleanup and teardown after runtime changes.
- **arm64 build and runtime** — CI cross-builds `freebsd/arm64`; the Phase 3
  exit runs the identical product checklist and E2E suite on clean FreeBSD 14.5
  amd64 and arm64 hosts or guests and records environment differences.
- **Hardware/guest host** — privileged operations run in an isolated guest or
  dedicated test host, never a production host or nested jail; the
  `scripts/phase-exit.sh` cycle and `scripts/quality-checks/test-host.sh`
  verify clean-host ownership and teardown.
- **No fake completion** — unit tests alone do not close E2E-verified Phase 3
  capabilities; unverified platform or feature gaps are reported.

## ❓ Decisions
| ID | Decision | Status | Value or proposal | Why it matters |
| :--- | :--- | :--- | :--- | :--- |
| **OD-26** | No-daemon observability model | **Resolved** | Logs are captured per jail under the configured log directory; `stats`, `system df` and `system info` query host state synchronously; `system events` reads the append-only event log with filtering and follow; no background daemon or timer is created. | Satisfies FR-15 without compromising the no-daemon product constraint. |
| **OD-27** | HEALTHCHECK no-daemon model | **Resolved** | `HEALTHCHECK` syntax and timings are validated, inherited or cleared with `NONE` and reported through inspection/history; Phase 3 does not schedule probes, keep live health status or auto-restart jails. | Defines the no-daemon boundary required by BRD FR-15 and the risk register. |
| **OD-28** | Volume and mount model | **Resolved** | Named volumes use persistent host-backed storage managed below the configured data/dataset root; anonymous volumes are generated for `VOLUME` paths and explicit mounts override them; bind mounts use explicit host paths; in-use volumes are protected, `rm` preserves volumes unless `-v`, and mounted volumes are excluded from commit/export. | Gives safe persistent storage and clear ownership without a volume daemon. |
| **OD-29** | Resource-limit model | **Resolved** | CPU, CPU-set, memory, swap and process-count limits are validated before mutation, applied through `rctl(8)` or jail parameters where supported, updated per jail and cleared on removal; unavailable host controls fail explicitly. | Makes limits enforceable and testable on supported FreeBSD hosts. |
| **OD-30** | Structured output contract | **Resolved** | One shared formatter supplies table, JSON and Go-template output for every listing and inspection command; JSON field names/types and template lookup names are stable, image metadata includes `LABEL`/`MAINTAINER` with secrets redacted and invalid formats fail before mutation. | Makes automation consistent across old and new commands. |
| **OD-31** | Jail-to-image identity model | **Resolved** | `commit` creates a new immutable layer from the jail root filesystem relative to its image snapshot and inherits the Phase 2 digest/history model; `diff` compares against that snapshot; `export`/`import` use safe local tar streams and a single-layer image identity; runtime mounts and virtual filesystems are excluded. | Preserves deterministic provenance while enabling state capture and transfer. |
| **OD-32** | Lifecycle state and prune rules | **Resolved** | A created jail is stopped and runnable; lifecycle commands reject wrong states, `rename` is atomic, `restart` preserves configuration and applies stop/start rules, and prune/remove operations protect running jails, in-use volumes and active limits while reporting partial failures. | Prevents state corruption and resource loss during operational workflows. |
| **OD-33** | Runtime-directive inheritance | **Resolved** | `VOLUME` is cumulative; `STOPSIGNAL` is last-definition-wins and validated; `HEALTHCHECK` supports full option validation and `NONE` clears inheritance; all participate in cache identity and replace Phase 2 warning/skip behaviour. | Completes Phase 2 deferrals with deterministic image semantics. |
| **OD-34** | Scope and compatibility decisions | **Resolved by maintainer scope decision** | `--volumes-from` is in Phase 3; remote URL `import` is assigned to Phase 5; bind propagation modes and host-path ownership changes are documented FreeBSD/host-safety differences that fail explicitly rather than being silently promised; daemon/OCI/Linuxulator, compose-like orchestration and GUI are out of scope for the current product horizon, revisitable through a reviewed BRD change. | Records the maintainer scope decisions alongside the approved OD-26 to OD-33 and OD-35 decisions. |
| **OD-35** | Build progress feedback | **Resolved by maintainer decision** | Docker-style live build progress and warnings go to stdout, with cache decisions and skipped/deferred directive warnings streamed before completion; `--quiet`/`-q` prints only the final image identity/digest on success; `--progress` supports `auto`, `plain`, `tty` and `rawjson` in Phase 3; errors remain on stderr. | Operator feedback decision for Phase 3; exact wire glyphs and raw JSON field names remain plan details. |

## 🔗 Traceability
| BRD requirement | Specification coverage |
| :--- | :--- |
| FR-14 Full jail lifecycle | US-1; FR-122 to FR-134; SC-027, SC-028 |
| FR-15 Observability | US-2, US-7; FR-135, FR-137, FR-140 to FR-147; SC-029, SC-034 |
| FR-16 Structured output | US-3; FR-139, FR-163 to FR-167; SC-030 |
| FR-17 Volumes | US-4; FR-135, FR-148 to FR-152, FR-172; SC-031 |
| FR-18 Resource limits | US-5; FR-153 to FR-156; SC-032 |
| FR-19 Jail-to-image operations | US-6; FR-157 to FR-162; SC-033 |
| Phase 3 exit, verification and documentation | US-9; FR-168 to FR-171; SC-036 |
| Phase 3 build progress feedback | US-10; FR-173 to FR-177; SC-037 |
| BRD BO-1, BO-2, BO-6 and no-daemon constraints | FR-134, FR-147, FR-169; Failure Modes; Assumptions |

## 📚 References
- [BRD.md](../../BRD.md) — Phase 3 FR-14 to FR-19, risks and assumptions.
- [Phase 1 specification](../001-mvp-core/spec.md) — state, lifecycle, image
  identity, safety and verification foundations.
- [Phase 2 specification](../002-declarative-builds/spec.md) — build engine,
  layer identity, cache, runtime metadata and Phase 3 deferrals.
- [ARCHITECTURE.md](../../ARCHITECTURE.md) — state, ZFS and adapter boundaries.
- [README.md](../../README.md) — target Phase 3 command surface.
- [docs/docker-compatibility.md](../../docs/docker-compatibility.md) — Phase 3
  compatibility rows.
- [docs/jailfile-reference.md](../../docs/jailfile-reference.md) — current
  Jailfile syntax, profiles and Phase 2 deferral boundary; Phase 3 directive
  semantics are fixed in
  [contracts/jailfile.md](./contracts/jailfile.md).
- #335 — Phase 3 — Product epic.
- #336 — Phase 3 specification ticket.

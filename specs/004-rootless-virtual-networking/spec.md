# 📋 Feature Specification: Phase 4 — Rootless Privilege Separation and Virtual Networking

<!-- cspell:ignore VXLAN doas PEERCRED xucred -->

**Feature Branch:** `hp-540/specify-phase4`

**Created:** 26 December 2026

**Amended:** 28 December 2026 (HP-625 typed jail capabilities; HP-629 live build RUN output)

**Status:** Draft — awaiting maintainer review

**Input:** HP-540 (#540); HP-625 (#625); HP-629 (#629); Phase 4 — Product epic
(#528); BRD Phase 4 (FR-20, FR-23, FR-25, FR-26, FR-27); HP-531 spike verdict
(Discussion #530 and `spike/HP-531`); build-jail package bootstrap (#532)

## 🎯 Overview
Phase 4 delivers two coordinated foundations for harry: **rootless privilege
separation** for normal operators and **virtual networking** for jails. The
current CLI runs as root and jails share the host network stack through
loopback address aliases. Phase 4 changes the operating model so normal CLI
invocations run as an unprivileged operator, privileged host work is delegated
to a narrow authenticated local helper service, and jails use VNET network
stacks attached to managed `epair(4)`/`bridge(4)` networks.

The order is deliberate: the rootless helper, typed host-operation boundary,
user/helper state ownership and configuration schema refresh are implemented
first. Virtual networking is then built on those typed operations rather than
direct root CLI calls. Alongside virtual networking, Phase 4 defines a closed,
typed jail capability surface for private-namespace System V IPC workloads,
validated, authorised and rendered through the same helper boundary. The build
path also streams live `RUN` output through the helper with ephemeral terminal
retention and an opt-in scrollback flag. A build-jail package bootstrap
default, architecture diagrams and clean-host verification complete the phase.

```mermaid
flowchart LR
  O[Unprivileged operator] --> C[harry CLI]
  C -->|typed local protocol| H[Root-owned helper service]
  H --> Z[ZFS, jails, VNET, pf and devfs]
  H --> HS[Helper-private authoritative state]
  C --> US[User-private config, state, logs and credentials]
```

Figure 1 is a conceptual privilege boundary. Package layout, wire schemas and
host-command mapping are settled in the Phase 4 plan and interface contracts.

### 📐 Scope Boundary
**In scope — BRD FR-20, FR-23, FR-25, FR-26 and FR-27, plus the Phase 4
package-bootstrap task:**

- rootless CLI operation through a root-owned local helper service with
  kernel-verified peer authentication, typed operations, bounded protocol,
  managed-root confinement, helper-private authoritative state and explicit
  root bootstrap/repair;
- migration of all mutating command families from Phases 1–3 and Phase 4
  virtual networking to the helper boundary, with user-private state,
  configuration, logs and credentials;
- the clean-break configuration schema refresh: `paths.state`, `paths.log`,
  `zfs.dataset`, `network.jail.interface`, `network.jail.cidr`,
  `network.published-interface`, `stop.timeout` as a duration and
  `images.mirror`, with legacy-key rejection and migration guidance;
- non-interactive package bootstrap for `RUN` steps on pristine FreeBSD base
  images (`ASSUME_ALWAYS_YES=yes` as a build-jail-only default);
- managed virtual networks and VNET jails: `network create`, `connect`,
  `disconnect`, `inspect`, `ls`, `rm`, `prune`, jail network attachment and
  preserved `pf` port publishing;
- typed allowlisted jail capabilities for private-namespace System V IPC
  (`sysvshm`, `sysvsem` and `sysvmsg` rendered as `new`), with `--cap-add`/
  `--cap-drop`, root policy authorisation, persisted v3 state, structured
  inspection and E2E coverage for PostgreSQL/PostGIS-style workloads;
- live progressive streaming of `RUN` stdout/stderr through the helper
  boundary, with bounded redaction/sanitisation, default dynamic terminal tail
  clearing on success, unconditional bounded failure retention,
  `--keep-run-output` scrollback retention, `plain`/`rawjson`/`--quiet` modes,
  cancellation cleanup and no persistent build output;
- architecture and operational diagrams (Mermaid default, D2 only with
  documented justification), documentation, migration guide, 100% coverage and
  identical clean-host `amd64`/`arm64` Phase 4 exit evidence.

**Out of scope for Phase 4 or explicitly deferred:**

- OCI registry distribution, image push/save/load, remote `import` and image
  format conversion — Phase 5;
- advanced build syntax (`ARG`, `ONBUILD`, heredocs, `RUN --mount`,
  `RUN --network`, `COPY --link`/`--from`, remote/Git `ADD`, `xz`/`zstd`,
  `--unpack`, multi-stage builds) — Phase 6;
- IPv6 virtual networks, overlay/ingress/swarm networks, non-bridge drivers,
  VXLAN or multi-host networking, network links/link-local addresses, IPAM
  driver options and non-local scopes; unsupported flags fail explicitly
  before mutation rather than being silently accepted;
- deprecated `allow.sysvipc`, inherited host System V IPC namespaces
  (`inherit`), arbitrary raw `allow.*` or jail parameter injection, Linux
  capability names, wildcard capability sets and `--privileged` semantics;
  unsupported capability requests fail explicitly before mutation;
- persistent build log files, log collectors or remote log shipping, terminal
  screen recording and image-embedded `RUN` output history; live output is
  stream-only with bounded in-memory tails;
- a general-purpose daemon, remote HTTP/gRPC API, setuid/setgid binary,
  per-command `sudo`/`doas` wrapper for normal operations, automatic privilege
  escalation or silent fallback to privileged direct execution;
- OCI/Docker/BuildKit compatibility beyond the Phase 4 network and package
  bootstrap scope; a `--rm` convention, bind propagation modes and automatic
  host-path ownership changes remain outside this phase.

### 📖 Terminology
- **Operator** — an unprivileged local user allowed by root-owned helper policy
  to run harry commands.
- **Helper service** — the single root-owned local process that executes
  validated privileged host operations over a Unix-domain socket.
- **Peer credentials** — kernel-supplied effective UID, GID and group list of
  the connecting process; never a client-supplied identity field.
- **Typed operation** — a named, validated helper request for a domain action
  (for example jail start, volume mount or network connect), not a raw host
  command.
- **Managed root** — a dataset, host-configuration file, runtime or state path
  configured in root-owned helper policy within which operations are scoped.
- **User-private state** — per-user configuration, state, logs and credentials
  under the operator's home/configured paths, mode `0700`/`0600`.
- **Helper-private state** — root-only authoritative ownership, lease,
  operation-journal, managed-root and audit state maintained by the helper.
- **Owner UID** — the effective UID derived from peer credentials and recorded
  as the owner of each managed resource.
- **Virtual network** — a named managed bridge-backed network with an IPv4
  subnet, gateway, optional IP range and membership records.
- **VNET jail** — a jail with its own network stack attached to one or more
  virtual networks through `epair(4)` pairs and a `bridge(4)`.
- **Internal network** — a virtual network that does not expose external
  forwarding; published ports on it are rejected or isolated as specified.
- **Jail capability** — a closed, canonical capability name (`sysvshm`,
  `sysvsem` or `sysvmsg`) rendered as its corresponding FreeBSD jail parameter
  set to the private `new` namespace value; the CLI aggregate `sysvipc`
  expands to all three canonical capabilities and is never persisted.
- **Build `RUN` output** — redacted, sanitised, line-oriented stdout/stderr
  emitted while a build-jail `RUN` step executes; it is ephemeral progress
  stream data and is never persisted in state, events, image metadata/history
  or logs.
- **Kept `RUN` output** — output retained in terminal scrollback when
  `--keep-run-output` is set; it remains terminal-only and does not create
  durable logs.
- **Configuration schema refresh** — the clean-break nested kebab-case
  configuration keys and duration/mirror/path validation in FR-25.
- **Bootstrap/repair** — the explicit root-only administrative mode that
  installs or repairs the helper, host configuration and managed roots.

## 🎭 User Scenarios and Testing

### 👤 User Story 1 — Bootstrap the helper and operate harry without root (Priority: P1)
An administrator performs an explicit root bootstrap to install/configure the
root-owned helper service, policy, managed roots and socket. An ordinary
operator then runs `host-setup`, `pull`, `build`, jail lifecycle, volume,
limit, image, prune and network commands as their own UID; the CLI sends typed
requests to the helper and never invokes root host tools, `sudo`, `doas` or
setuid/setgid helpers. If the helper is absent, stopped, incompatible or
denying the caller, mutating commands fail closed with an actionable error.

**Why this priority**: Rootless operation and the typed security boundary are
the foundation for every Phase 4 workflow and prevent virtual networking from
baking in privileged CLI calls.

**Independent Test**: On a clean FreeBSD host, run the documented root
bootstrap as root, then execute a representative Phase 1–3 mutating workflow
and a network workflow as an unprivileged operator. Verify helper request logs,
ownership records, peer authentication, denied foreign/unauthorised callers and
fail-closed behaviour with the helper stopped or socket inaccessible.

**Acceptance Scenarios**:

1. **Given** a clean FreeBSD 14.5 host and root administrator, **When** the
   documented bootstrap runs, **Then** it installs/enables the helper service,
   creates the root-owned helper configuration/state directories, group/socket
   policy and managed roots, and reports every change before applying it.
2. **Given** a running helper and an allowed unprivileged operator, **When** the
   operator runs a supported mutating command, **Then** the CLI succeeds
   through the typed helper operation, records the operator UID as owner and
   leaves no root-owned files in the operator's user-private paths.
3. **Given** a stopped or missing helper, **When** an operator runs a mutating
   command, **Then** the command exits non-zero before mutation with an
   actionable service/socket error and does not attempt direct privileged
   execution or automatic escalation.
4. **Given** an unauthorised UID, a foreign resource or a caller outside the
   socket group, **When** it attempts to connect or operate, **Then** the
   helper denies it without disclosing resource contents or mutating state.

### 👤 User Story 2 — Adopt the refreshed configuration schema (Priority: P1)
An operator writes the phase-approved nested configuration and environment
overrides, validates it, and runs commands with user-private state and log
paths. Legacy v0.2.0 keys are rejected with migration guidance rather than
silently falling back to defaults.

**Why this priority**: The configuration refresh fixes ambiguities from
v0.2.0 and aligns path/ownership with rootless operation before new features
are added.

**Independent Test**: Load the documented YAML locally and via environment
overrides, verify defaults and validation failures, confirm old keys/variables
fail with actionable messages, and verify state/log directories and files are
created with user-private permissions.

**Acceptance Scenarios**:

1. **Given** a configuration using the new schema keys, **When** a command
   loads it, **Then** `paths.state`, `paths.log`, `zfs.dataset`,
   `network.jail.interface`, `network.jail.cidr`,
   `network.published-interface`, `stop.timeout` and `images.mirror` resolve
   with the documented defaults and environment overrides.
2. **Given** an old v0.2.0 key or `HARRY_*` variable name, **When** the CLI
   loads configuration, **Then** startup fails with a migration error naming
   the replacement and no command mutates the host.
3. **Given** invalid paths, CIDR, duration or non-HTTPS mirror values, **When**
   configuration loads or a mutating command starts, **Then** validation fails
   before mutation with the offending key and reason.
4. **Given** a non-root operator, **When** state and logs are written, **Then**
   directories use `0700` and files use `0600` under user-private defaults;
   credentials are never sent to the helper or written world-readable.

### 👤 User Story 3 — Create and manage virtual networks (Priority: P1)
An operator creates named bridge-backed networks, lists and inspects them in
table/JSON/template output, connects or disconnects jails, and removes or
prunes only unused networks.

**Why this priority**: Named networks are the user-facing contract for VNET
jails and must exist before jail attachment workflows can be tested.

**Independent Test**: Create networks with custom/default subnets, labels and
IP ranges; connect and disconnect jails; verify deterministic address
allocation, inspect/list formats, unsupported-flag rejection, in-use
protection, prune confirmation and zero interface/bridge residue.

**Acceptance Scenarios**:

1. **Given** no network named `backend`, **When** the operator runs
   `harry network create backend --subnet 10.60.0.0/24 --label role=backend`,
   **Then** the network is recorded, its bridge and IPAM state exist, and
   `network ls`, `network inspect` and structured outputs show it.
2. **Given** an existing network and a jail, **When** the operator runs
   `network connect backend demo --ip 10.60.0.20` or
   `network disconnect backend demo`, **Then** the jail's network membership and
   VNET interface are updated atomically and reported; conflicting addresses or
   missing membership fail cleanly.
3. **Given** an unused network and one with a connected/running jail, **When**
   the operator runs `network rm` or `network prune`, **Then** only eligible
   networks are removed, pruned networks report reclaimed resources and
   `--force`/confirmation rules match other destructive commands.
4. **Given** unsupported network options such as a non-bridge driver, IPv6,
   ingress, overlay or non-local scope, **When** the operator creates or
   connects a network, **Then** the command fails before mutation naming the
   unsupported option.

### 👤 User Story 4 — Run VNET jails and preserve port publishing (Priority: P1)
An operator runs or creates jails with a managed network (or the documented
default network), attaches and detaches networks, receives an isolated VNET
stack and keeps `pf` port publishing working. Existing v0.2.0 loopback-alias
state is handled through an explicit migration path, never silent conversion.

**Why this priority**: VNET attachment and `pf` compatibility are the core
deliverable of BRD FR-20 and must replace Phase 1 address aliasing safely.

**Independent Test**: Run a jailed service on a managed network, verify its
VNET interface/address and isolation, publish a port with `-p`, fetch through
the documented host path, verify network connect/disconnect and stop/rm cleanup,
then verify legacy state produces explicit migration guidance.

**Acceptance Scenarios**:

1. **Given** a pulled or built image and a managed network, **When** the
   operator runs `harry run -d --name web --network backend -p 8080:80 image`,
   **Then** the jail has a VNET network stack on `backend`, a stable address,
   and the published port is reachable through the documented `pf` path.
2. **Given** a running VNET jail, **When** the operator connects or disconnects
   another network, **Then** `ps`, `inspect`, `network inspect` and `port`
   reflect membership/address changes and failed attachment rolls back without
   partial interface residue.
3. **Given** a running jail on an internal network, **When** the operator
   attempts external forwarding/publication, **Then** the isolation rule is
   enforced explicitly, and `pf` anchors/rules for stopped or removed jails are
   cleaned up.
4. **Given** a legacy `loopback-alias` jail record from v0.2.0, **When** the
   operator starts or inspects it after upgrade, **Then** the CLI reports a
   documented migration path or explicit unsupported-state error and never
   silently converts or runs it as VNET.

### 👤 User Story 5 — Build images with automatic package bootstrap (Priority: P2)
An operator builds a `Jailfile` containing `RUN pkg install -y ...` on a
pristine FreeBSD base image without prefixing commands with
`env ASSUME_ALWAYS_YES=yes`. Package installation, cache hits/rebuilds, cleanup
and VNET build-jail networking remain correct.

**Why this priority**: Package installation is the common real-world build step;
the current non-interactive build jail needs a transparent, safe default.

**Independent Test**: Build a fixture with a `RUN` package command and verify
build-jail environment injection, explicit `ENV`/command override precedence,
no metadata/cache leakage, cache-hit no-jail behaviour, VNET network resolution
and failure cleanup.

**Acceptance Scenarios**:

1. **Given** a pristine base image and a `Jailfile` with `RUN pkg install -y`
   and no explicit `ASSUME_ALWAYS_YES`, **When** the build runs, **Then** the
   build jail receives `ASSUME_ALWAYS_YES=yes` only for the step and package
   bootstrap/install succeeds without an interactive prompt.
2. **Given** an image `ENV ASSUME_ALWAYS_YES=no` or
   `RUN env ASSUME_ALWAYS_YES=no pkg ...`, **When** the build runs, **Then**
   the explicit value is preserved and wins.
3. **Given** a cache-hit step, **When** the build reuses the layer, **Then** no
   build jail is started and no injected variable appears in image metadata,
   history, cache identity, state or logs.
4. **Given** a build-jail network/VNET failure or package step failure, **When**
   the step fails, **Then** the build reports the bounded error and cleans up
   the build jail, epair/address lease, temporary resolver and working dataset.

### 👤 User Story 6 — Keep ownership, state and credentials separated (Priority: P2)
Operators own their resources and private paths; the helper owns authoritative
host-resource state and enforces owner-or-root authority. Read-only
observability and repair behave predictably for multiple local users.

**Why this priority**: Rootless operation without ownership isolation could let
one local user mutate another user's jails, volumes or credentials; clear
ownership is a security and recovery requirement.

**Independent Test**: Create resources as two operators, exercise listing,
inspect, mutation denial, root repair, audit/log redaction, crash/restart
reconciliation and helper-state validation; verify user-private files remain
private and helper-private state is root-only.

**Acceptance Scenarios**:

1. **Given** resources created by operator A, **When** operator B attempts to
   list, inspect, update or remove them, **Then** the helper denies cross-owner
   access, and root repair can reconcile or transfer ownership explicitly.
2. **Given** an interrupted helper or jail operation, **When** the helper
   restarts or the next command reconciles, **Then** ownership, leases,
   datasets, interfaces, anchors and state are reconciled or reported with no
   silent orphan; helper and user audit/log files redact secrets.
3. **Given** read-only commands such as `ps`, `images`, `history`, `logs`,
   `stats`, `system df` and `system info`, **When** they run as an unprivileged
   operator, **Then** they return authorised data or explicit unavailable
   states without requiring a background observability daemon; missing
   permissions are never presented as empty success.

### 👤 User Story 7 — Verify and document the Phase 4 architecture and exit (Priority: P3)
Architecture and documentation diagrams are accurate, verification covers the
helper security boundary and VNET workflows, and identical clean-host
`amd64`/`arm64` Phase 4 exit evidence is recorded.

**Why this priority**: The constitution requires evidence over assertion and
the phase changes core architecture; documentation and diagrams must describe
verified behaviour.

**Independent Test**: Run unit/adapter/E2E tests including security and failure
injection, render architecture documents/links and diagrams, and execute the
identical clean-host Phase 4 checklist on `amd64` and `arm64`.

**Acceptance Scenarios**:

1. **Given** the Phase 4 implementation, **When** architecture documentation is
   rendered, **Then** diagrams (Mermaid default, D2 only when justified) show
   the CLI/helper boundary, host-operation flow, state ownership, network
   migration and build/OCI-relevant boundaries where applicable, and match the
   shipped behaviour.
2. **Given** unit/adapter/E2E tests, **When** checks run on FreeBSD 14.5, **Then**
   every included package meets the 100% statement coverage gate and the helper
   security/failure matrix and VNET/package-bootstrap scenarios pass without
   residue.
3. **Given** clean `amd64` and `arm64` hosts or guests, **When** the identical
   Phase 4 exit checklist runs, **Then** results, environment details, migration
   steps and any architecture-specific differences are recorded in the Phase 4
   exit report; no unverified item is claimed complete.

### 👤 User Story 8 — Enable typed private-namespace jail capabilities (Priority: P2)
An operator runs PostgreSQL/PostGIS or another workload that needs System V
IPC inside a jail by requesting an approved capability on `run`/`create`.
The helper validates the closed capability set against root policy, renders
private `new` namespace parameters, persists the canonical set and reports it
through structured inspection; unsafe or unsupported requests fail before
mutation.

**Why this priority**: PostgreSQL 16 cannot initialise a default jail without
System V IPC, yet exposing raw jail parameters or inherited host IPC would
weaken the Phase 4 helper and confinement boundary.

**Independent Test**: On FreeBSD 14.5, verify a System V shared-memory or
semaphore consumer fails in a default jail and succeeds with the approved
capability through an unprivileged helper workflow; verify canonical state,
inspect output, stop/start/restart persistence, policy denial, private
namespace isolation, unsupported input rejection and zero residue; record
PostgreSQL 16/PostGIS evidence separately from the deterministic CI fixture.

**Acceptance Scenarios**:

1. **Given** a default jail and a System V IPC consumer or PostgreSQL 16
   `initdb`, **When** it runs without capabilities, **Then** it fails with the
   expected unimplemented-shared-memory error and no capability parameters are
   rendered. **When** the operator runs with `--cap-add sysvipc` or explicit
   `--cap-add sysvshm --cap-add sysvsem`, **Then** the helper renders the
   canonical `new` namespace parameters and the workload succeeds.
2. **Given** `--cap-add`/`--cap-drop` combinations, **When** the operator uses
   the `sysvipc` aggregate, granular names, duplicates, whitespace around
   comma-separated tokens or a drop that conflicts with an add, **Then** the
   aggregate expands to canonical capabilities, duplicates are idempotent,
   drop wins, the result is stored sorted and unique, and `--cap-drop` of a
   known absent capability is accepted with no effect. Unknown, blank,
   mixed-case, `ALL`, `inherit`, `allow.sysvipc`, raw-parameter or `update`
   requests fail before mutation.
3. **Given** persisted canonical capabilities, **When** the jail is inspected,
   stopped, started or restarted, **Then** structured inspection shows the
   sorted canonical list and start/restart reapply the same `new` namespace
   configuration; removal discards the state and leaves no residue.
4. **Given** root helper policy excludes a requested capability or a request
   is malformed, **When** an unprivileged operator invokes `run`/`create`,
   **Then** the helper rejects it with a stable error before mutating state or
   host resources, records audit detail, and never exposes deprecated
   `allow.sysvipc` or `inherit` semantics.

### 👤 User Story 9 — Follow live build `RUN` output (Priority: P2)
An operator runs `harry build` and sees a `RUN` step's command output
progressively while it executes: a dynamic terminal tail that clears
successful output by default, always-retained bounded failure output, optional
`--keep-run-output` scrollback retention, and line-oriented or structured
output in `plain`/`rawjson` modes. Output is redacted, sanitised, bounded and
never persisted, including on failure or cancellation.

**Why this priority**: Build progress names each step but hides why a working
or failing `RUN` step is slow or broken; live feedback is essential for
package installs, PostgreSQL/image builds and CI diagnosis without weakening
the helper boundary or leaking secrets.

**Independent Test**: Build fixtures that emit timed stdout/stderr output,
control characters, long lines and image ENV secrets; verify live ordering and
bounded TTY tail clearing on success, failure retention, `--keep-run-output`
scrollback retention, `plain`, `rawjson`, `--quiet`, cache-hit no output,
redaction across chunks, cancellation/write-failure cleanup and zero persisted
output or host residue.

**Acceptance Scenarios**:

1. **Given** a `RUN` step that emits timed stdout/stderr on a terminal with
   default `auto`/`tty`, **When** the step runs, **Then** a bounded rolling
   tail appears progressively with step status; **When** it succeeds, **Then**
   the tail is cleared/collapsed and only the step result remains; **When** it
   fails, **Then** a bounded redacted failure tail remains visible regardless
   of `--keep-run-output`.
2. **Given** `--keep-run-output` on a terminal, **When** a `RUN` step succeeds
   or fails, **Then** its redacted sanitised lines are committed to terminal
   scrollback as they arrive and are not cleared; the flag affects terminal
   retention only and writes no state, event, image metadata/history or log
   file.
3. **Given** `plain` or non-terminal `auto`, **When** a `RUN` step runs,
   **Then** redacted sanitised stdout/stderr lines stream in arrival order;
   **Given** `rawjson`, **Then** valid NDJSON `log` records carry step/total/
   stream/data/truncated fields with no human text; **Given** `--quiet`,
   **Then** live output is suppressed, only final identity/digest prints on
   success, errors remain on stderr and quiet takes precedence over
   `--keep-run-output`.
4. **Given** image `ENV` secrets, control/ANSI/CR/binary or very long output,
   closed stdout, helper disconnect or cancellation, **When** the build runs,
   **Then** secrets are redacted across chunk/line boundaries, unsafe
   terminal/control data is sanitised and bounded, the build fails/cleans up
   explicitly without state corruption or build-jail/resolver/lease/dataset
   residue, and no output is persisted.

### ⚠️ Edge Cases
- The helper is stopped, crashes, restarts, has a stale socket, rejects a
  protocol version or is upgraded while the CLI is running.
- Two operators connect concurrently, a client disconnects mid-stream, the
  helper receives malformed JSON, unknown fields/operations or oversized or
  truncated frames, or a client floods connections.
- A request names an absolute path, `..`, a symlink escaping a managed root, a
  special file, an invalid resource name/ID or a resource belonging to another
  operator; a caller cannot read a host bind/copy source.
- A helper crashes during a mutation, leaves a lease/anchor/epair/bridge/
  snapshot, or a root repair finds inconsistent helper/user state.
- `paths.state`/`paths.log` are unwritable, symlinked, world-readable, missing,
  relative or on another filesystem; config contains legacy keys, unknown keys,
  invalid duration/CIDR/HTTPS URL or empty required values.
- A network name is duplicated/invalid/missing; subnet overlaps another network,
  loopback/LAN route or existing jail address; IP range is exhausted; bridge/
  epair creation fails partway.
- `network connect` targets a missing/stopped/running/Wrong-owner jail,
  duplicate network, alias conflict, occupied IP or internal network; disconnect
  is forced or targets an absent membership.
- `network rm` targets a network with connected/running jails; `prune`
  encounters partial bridge/epair cleanup or concurrent attachment; `-p`
  publishes on an internal network or after stop/rm.
- A legacy `loopback-alias` jail is started/attached/removed after upgrade; its
  dataset/state exists without a VNET configuration.
- A `RUN pkg` command runs as non-root user, uses shell or exec form, has an
  existing `ASSUME_ALWAYS_YES` override, runs on a cache hit, or fails during
  package fetch/bootstrap; a build jail attaches to an internal VNET network or
  resolver injection fails.
- Read-only commands run without helper connectivity or permission; helper
  unavailable/unauthorised responses must not be confused with empty results;
  code/architecture diagrams become stale after a plan decision.
- A jail request uses unsupported, mixed-case, blank, wildcard, `inherit`,
  deprecated `allow.sysvipc` or raw-parameter capabilities; the helper policy
  excludes a capability; persisted capability state is malformed or non-canonical;
  or migration/start/restart reads a v2 or existing v3 record without the
  capabilities field.
- A `RUN` step emits binary/control/ANSI/carriage-return updates, very long or
  unterminated lines, concurrent stdout/stderr, secrets split across chunks or
  lines, or more output than fits on screen; stdout closes/blocks mid-stream;
  the helper disconnects or the operator cancels; or a cache hit/skipped step
  emits no output while rebuild/no-cache streams again. `--keep-run-output`
  combines with `--quiet`, `--progress=auto|plain|tty|rawjson` or failure.

## 📋 Requirements
### ⚙️ Functional Requirements

#### 🔐 Rootless Helper and Privilege Boundary
- **FR-178**: Normal CLI operation MUST run unprivileged. A single root-owned
  local helper service MUST execute privileged host operations over a
  filesystem Unix-domain socket; no TCP listener, setuid/setgid binary or
  automatic `sudo`/`doas` fallback is permitted for normal commands.
- **FR-179**: The helper MUST authenticate every connection from kernel peer
  credentials (`LOCAL_PEERCRED`/`xucred` or equivalent), enforce root-owned
  user/group policy and socket permissions, record the caller's owner UID and
  reject spoofed identity fields, unauthorised callers and cross-owner
  mutations unless an explicit root repair is performed.
- **FR-180**: The helper protocol MUST be versioned, length-prefixed, strict
  JSON with a bounded control frame (64 KiB default), closed operation and field
  allowlists, stable error codes, request deadlines/concurrency/output limits
  and bounded streaming frames for large or bidirectional data; malformed,
  oversize, truncated, unknown or wrong-version requests MUST fail explicitly
  without mutation.
- **FR-181**: The helper MUST expose only typed domain operations for Phases 1–3
  and Phase 4 networking; it MUST NOT expose generic host command execution,
  shells, arbitrary raw `zfs`/`jail`/`pfctl`/`devfs` calls or arbitrary file
  paths. Fixed host tools and argument vectors MUST be used, and all file
  operations under managed roots MUST enforce `openat`/`os.Root` confinement,
  rejecting absolute paths, `..`, control characters, escaping symlinks and
  special files.
- **FR-182**: The helper MUST load managed roots, allowed users/groups, socket
  and state locations only from root-owned configuration; user configuration
  MUST NOT override managed roots. Bind-mount/copy source authorisation MUST
  prevent an unprivileged caller from reading, copying or mounting host files
  it could not access as that UID, and invalid source paths MUST fail before
  mutation.
- **FR-183**: Every mutating command family from Phases 1–3 and Phase 4 virtual
  networking MUST operate through the helper or explicit root bootstrap/repair:
  host setup, pull storage materialisation, build, jail lifecycle/exec/attach/
  cp/top/wait/update/rm/prune, volumes/mounts, limits, image tag/commit/diff/
  export/import/rmi/prune, system prune and network operations. Read-only
  commands MUST work directly where unprivileged access is sufficient or use
  read-only typed operations, reporting unavailable permissions explicitly.
- **FR-184**: The helper MUST maintain root-private authoritative state for
  resource ownership, address/port leases, operation journals, managed roots
  and audit records; the CLI MUST maintain user-private configuration, state,
  logs and credentials under `0700`/`0600` defaults. Helper and user state MUST
  be validated and reconciled on start/recovery, and user state MUST never be
  accepted as proof of ownership.
- **FR-185**: An explicit documented root-only bootstrap/repair mode MUST
  install/configure the helper service, socket policy, managed roots, state and
  host setup; normal commands MUST never invoke it automatically. Helper
  unavailable, socket/stale-socket errors, protocol-version mismatch,
  unauthorised requests and failed host operations MUST fail closed with
  actionable errors and no partial mutation.
- **FR-186**: The helper service MUST support clean shutdown (socket unlink,
  in-flight drain), safe startup removal of only a verified stale socket,
  version handshake, bounded audit logging with secret redaction and graceful
  recovery/reconciliation after crash, restart or upgrade. All host-side
  operations MUST use fixed binaries and separate arguments without shell
  interpolation.

#### 🧾 Configuration Schema Refresh and Migration
- **FR-187**: Configuration MUST use the nested unabbreviated kebab-case schema:
  `paths.state` (default `~/.harry/state`), `paths.log` (default
  `~/.harry/logs`), `zfs.dataset` (default `zroot/harry`),
  `network.jail.interface` (default `lo1`), `network.jail.cidr` (default
  `10.0.0.0/24`), `network.published-interface` (default `em0`),
  `stop.timeout` (duration string, default `10s`) and `images.mirror` (default
  `https://download.freebsd.org/releases`). `zfs.enabled`, `zfs.pool`,
  `stop.signal`, `templates.dir` and `templates.mirror` are removed.
- **FR-188**: Environment overrides MUST map nested keys to `HARRY_` uppercase
  underscore names (`HARRY_PATHS_STATE`, `HARRY_PATHS_LOG`, `HARRY_ZFS_DATASET`,
  `HARRY_NETWORK_JAIL_INTERFACE`, `HARRY_NETWORK_JAIL_CIDR`,
  `HARRY_NETWORK_PUBLISHED_INTERFACE`, `HARRY_STOP_TIMEOUT`,
  `HARRY_IMAGES_MIRROR`) and accept duration strings for `stop.timeout`.
  Validation MUST reject invalid paths, CIDR prefixes, non-positive/malformed
  durations, non-HTTPS mirrors and missing required values before mutation.
- **FR-189**: The schema refresh MUST be a documented clean break from v0.2.0:
  legacy keys/environment names and unknown keys MUST be rejected with an
  actionable migration error, not silently ignored or mapped; a migration guide
  MUST map old keys/env vars and document new user-private state/log ownership,
  helper-private state, bootstrap and repair steps.

#### 📦 Build-Jail Package Bootstrap
- **FR-190**: `RUN` steps MUST receive `ASSUME_ALWAYS_YES=yes` as a
  build-jail-only default when the image has not explicitly set that variable;
  the value MUST work for shell and exec forms, MUST NOT be persisted into image
  metadata, history, cache identity, state or logs, and MUST preserve explicit
  image `ENV` and command-level overrides.
- **FR-191**: Package bootstrap and build-jail network execution MUST work on a
  pristine FreeBSD base image and through the Phase 4 helper/VNET boundary;
  cache-hit steps MUST NOT start a build jail, and a failed package/network step
  MUST clean up the build jail, epair/address lease, resolver and working
  dataset.

#### 🌐 Virtual Networks and VNET Jails
- **FR-192**: `network create NAME` MUST create a named bridge-backed managed
  network with validated IPv4 subnet/gateway/IP range, labels, internal/external
  mode and deterministic IPAM; duplicate names and overlapping routes/addresses
  MUST fail before mutation. `network ls` and `network inspect` MUST support the
  shared table/JSON/template output model and deterministic ordering.
- **FR-193**: `network connect NETWORK JAIL` and
  `network disconnect NETWORK JAIL` MUST manage jail membership, static IP and
  network-scoped aliases atomically, reject missing/conflicting/unsupported
  parameters before mutation, respect owner authorisation and leave no orphan
  `epair(4)`/`bridge(4)` interfaces after failure or forced disconnect.
- **FR-194**: `network rm` and `network prune` MUST remove only eligible unused
  networks, protect networks with connected/running jails, support documented
  confirmation/force and label filters, report reclaimed resources/failures and
  keep `pf` anchors, interfaces and state consistent.
- **FR-195**: Jails created/run with a managed network MUST use VNET with their
  own network stack and `epair(4)`/`bridge(4)` attachment; `run`/`create`
  MUST support `--network`, static/automatic IPv4 selection, aliases and the
  documented default-network behaviour. VNET networking MUST replace Phase 1
  loopback address aliasing for new jails while preserving `pf` port publishing
  and cleanup semantics.
- **FR-196**: Legacy `loopback-alias` state MUST be detected and handled through
  an explicit migration path or explicit unsupported-state error; no silent
  conversion, address reuse or unsafe parallel loopback/VNET operation is
  permitted. Internal-network publishing/isolation, unsupported network flags
  and invalid membership MUST fail explicitly before mutation.

#### 🧩 Typed Jail Capabilities
- **FR-201**: The only Phase 4 jail capabilities MUST be the canonical lowercase
  granular names `sysvshm`, `sysvsem` and `sysvmsg`, rendered in helper-owned
  jail configuration as `sysvshm = "new";`, `sysvsem = "new";` and
  `sysvmsg = "new";` respectively. The CLI alias `sysvipc` MUST expand to all
  three canonical capabilities before validation and state persistence.
  Deprecated `allow.sysvipc`, `inherit`, raw `allow.*` or arbitrary jail
  parameters, Linux capability names, wildcards such as `ALL` and unsupported
  values MUST be rejected before mutation; absent capabilities leave the
  FreeBSD default disabled.
- **FR-202**: `run` and `create` (including grouped and shorthand commands)
  MUST accept repeatable and comma-separated `--cap-add`/`--cap-drop` tokens
  using the closed vocabulary and `sysvipc` alias. Surrounding whitespace is
  trimmed; blank, mixed-case, unknown or unsupported tokens fail before
  mutation. Duplicates are idempotent, the default capability set is empty,
  `--cap-drop` removes resolved capabilities and wins over `--cap-add` for the
  same canonical capability, and dropping a known absent capability has no
  effect. Capabilities are immutable after creation: `update` does not accept
  these flags, `start`/`restart` reuse persisted state, and changing
  capabilities requires remove/recreate. `--privileged` remains unsupported.
- **FR-203**: `jails.json` v3 MUST extend T027's baseline with an optional
  sorted, unique `capabilities` array of canonical names; absent or empty means
  none. Validation MUST reject aliases, duplicates, non-canonical ordering,
  unknown values and raw or control input. v2-to-v3 migration and existing v3
  records without the field MUST default to empty; `start`/`restart` MUST
  reapply persisted capabilities and removal MUST discard them with the jail.
  Structured jail inspection output MUST expose `capabilities` as a sorted
  canonical array (an empty array when none are enabled) deterministically.
- **FR-204**: Root helper policy `potter.yaml` MUST define
  `policy.allowed_capabilities`, a root-only list of canonical granular
  capabilities defaulting to `sysvshm`, `sysvsem` and `sysvmsg`; an explicit
  empty list denies all, and aggregate aliases, duplicates or unknown values
  fail policy loading. The typed `jail.start` operation MUST accept only the
  closed canonical capability fields, reject malformed or non-canonical input
  as `invalid_argument` and capabilities outside policy as `unauthorized`
  before host mutation, render the helper-owned configuration, and record
  canonical capability names with outcome in audit detail without raw
  parameter injection. Internal allowances such as `reserved_ports` MUST
  remain separate from user-requested capabilities.
- **FR-205**: Tests and FreeBSD 14.5 E2E MUST cover default-jail
  `Function not implemented`/`ENOSYS` failure and success with approved
  capabilities, private `new` namespace isolation from the host and other
  jails, policy denial, CLI add/drop/alias validation, persistence across
  stop/start/restart and inspect output, invalid state validation, helper
  audit/ownership and zero residue. Automated E2E MUST use a deterministic
  in-repo System V shared-memory/semaphore fixture and avoid network package
  fetches; PostgreSQL 16 initialisation and PostGIS availability MUST be
  recorded as clean-host or pinned-package validation evidence.

#### 📣 Live Build RUN Output
- **FR-206**: `RUN` stdout and stderr MUST stream progressively from the
  build jail through the typed helper `build.run` operation using bounded
  `stdout`/`stderr` stream frames with per-stream ordering and EOF, then through
  the CLI progress renderer; cache-hit or skipped steps MUST emit no `RUN`
  output. Cancellation, client disconnect or helper failure MUST terminate the
  command and clean up the build jail, resolver, lease and working dataset.
- **FR-207**: In terminal-oriented `auto`/`tty` mode the renderer MUST show a
  bounded rolling output tail while `RUN` executes and clear/collapse successful
  output on completion; failed `RUN` output MUST always be retained as a
  bounded redacted tail regardless of flags, while existing final error and
  FR-177 write/cleanup semantics remain. `harry build` MUST accept boolean
  `--keep-run-output` (default false) to retain successful and failed output
  lines in terminal scrollback as they arrive; it affects terminal retention
  only and MUST NOT create durable logs or persisted output. `--quiet` takes
  precedence over `--keep-run-output` and `--progress`.
- **FR-208**: `plain` (and non-terminal `auto`) MUST render redacted sanitised
  `RUN` stdout/stderr lines progressively on the progress stream in arrival
  order between existing step records; `rawjson` MUST emit valid
  newline-delimited JSON `log` records containing `type`, `step`, `total`,
  `stream` (`stdout`|`stderr`), redacted `data` and optional `truncated`, with
  no human text on stdout. `--keep-run-output` has no additional effect in
  `plain`/`rawjson`, where line records are already retained, and
  `--progress`/quiet semantics remain those of FR-176/FR-177.
- **FR-209**: All emitted `RUN` output MUST redact every non-empty image `ENV`
  value before display, including values split across chunks or lines; strip
  ANSI/VT escape sequences and replace unsafe control characters (apart from
  normalised line/tab handling) before rendering; bound each output line to
  4096 bytes and the dynamic terminal tail to 8 lines with explicit truncation
  markers/`truncated` state; and keep memory bounded independently of total
  output. Output MUST NEVER be persisted in user/helper state, events, image
  metadata/history/cache, audit logs or log files; helper audit MUST exclude
  payload data; closed stdout or write failures MUST be reported explicitly
  without masking build state or cleanup.
- **FR-210**: Tests and FreeBSD 14.5 E2E MUST cover streaming stdout/stderr
  ordering, all progress modes and `--quiet`, default success clearing and
  unconditional failure retention, `--keep-run-output`, cache-hit silence,
  multi-chunk secret redaction, control/ANSI/long output bounds, write failure,
  cancellation/helper disconnect cleanup, zero residue and absence of persisted
  output; T037/T038/T039 documentation and exit coverage MUST include live
  `RUN` output.

#### 🗂️ Ownership, Observability, Safety and Verification
- **FR-197**: Owner UID MUST be recorded and enforced for networks, memberships,
  leases and all helper-managed resources; operators MUST not list, inspect or
  mutate another operator's resources, while explicit root repair may reconcile
  or transfer ownership with audit records. Concurrent mutations MUST be
  serialised per resource/helper lock without deadlock or lost updates.
- **FR-198**: Read-only commands MUST return authorised data or explicit
  unavailable states without a background observability daemon; helper,
  network and ownership errors MUST not be reported as empty success, and
  secrets/credentials/ENV values MUST remain redacted in output, events and
  logs.
- **FR-199**: Phase 4 MUST maintain 100% per-package statement coverage, focused
  unit/adapter tests, FreeBSD 14.5 E2E coverage (including helper security,
  failure injection, ownership, config migration, package bootstrap and VNET
  connectivity/residue), `amd64`/`arm64` cross-builds and a clean-host Phase 4
  exit report with identical checklist results and documented differences.
- **FR-200**: Phase 4 documentation MUST include architecture and operational
  diagrams using Mermaid by default, D2 only when Mermaid is insufficient with
  maintainer notification and documented rendering follow-up, plus README,
  CLI/configuration/network reference, migration guide, test-host runbook and
  compatibility updates that match verified behaviour without rewriting
  historical reviewed records.

### 🗂️ Key Entities
- **Helper policy and managed-root configuration**: root-owned allowed callers,
  socket path/group, dataset root, host configuration paths, state/runtime
  directories and managed network ranges.
- **Typed request/response and stream**: version, operation name, validated
  parameters, peer identity/owner, bounded stream chunks, error code and audit
  correlation.
- **Managed resource ownership record**: resource kind/ID/name, owner UID,
  leases, state, parent references and timestamps held in helper-private state.
- **Network record**: ID/name, owner, driver/bridge, subnet, gateway, IP range,
  internal/external mode, labels and member jails.
- **Network membership/IP allocation**: network, jail, VNET interface, address,
  aliases and allocation lease.
- **User-private path set**: configuration, state, logs, events and credential
  files under operator ownership; helper-private state and audit paths remain
  root-only.
- **Build bootstrap context**: image metadata, injected build-jail default,
  explicit override source and step result without metadata leakage.
- **Migration/repair record**: legacy config/state/network entries, planned and
  applied reconciliation actions and resulting audit/event entries.
- **Jail capability set**: closed canonical capability names (`sysvshm`,
  `sysvsem`, `sysvmsg`) with CLI aggregate expansion, root policy allowance,
  sorted persisted state and rendered private `new` jail configuration.
- **Live build output**: transient `RUN` stdout/stderr stream frames and
  bounded redacted line records (`type=log`, step, total, stream, data,
  truncated) with a retention policy (clear successful dynamic tail by default,
  always retain bounded failure tail, terminal-only `--keep-run-output`) and no
  durable state.

### 🧱 Design Constraints
- Target FreeBSD `14.5-RELEASE` on `amd64` and `arm64`; single Go binary without
  new cgo/runtime dependencies; existing `golang.org/x/sys` may provide peer
  credential support.
- Existing ZFS, jail, network, state, runner and adapter seams are extended,
  not bypassed; helper operations remain testable through fakes and golden
  fixtures.
- The helper is the only privileged path for normal commands; read-only host
  queries stay daemon-free and degrade explicitly.
- User-private and helper-private state remain separate; all mutations are
  atomic, locked, event-logged and recoverable after interruption.
- Mermaid is the default diagram format; D2 is an exception documented by the
  diagramming skill rather than a CI dependency.
- Jail capabilities default to empty, use only canonical private-namespace
  values and never accept raw jail parameters or deprecated
  `allow.sysvipc`/`inherit`; root helper policy gates each request.
- Build `RUN` output is stream-only, redacted, sanitised and bounded; successful
  terminal output clears by default while failures always retain bounded
  output; `--keep-run-output` is scrollback-only and never durable state.

## 🎯 Success Criteria
### 📊 Measurable Outcomes
- **SC-038**: An allowed unprivileged operator completes representative Phase
  1–3 and Phase 4 workflows through the helper with zero privileged CLI
  execution, correct ownership records and fail-closed behaviour for stopped,
  absent, incompatible, unauthorised or cross-owner helper interactions.
- **SC-039**: Helper security tests verify kernel peer identity, socket/group
  plus UID authorisation, protocol bounds/strict decoding, path-escape rejection,
  no generic host operation and no caller-unreadable bind/copy source; security
  failures leave no state mutation.
- **SC-040**: The new configuration schema resolves all documented defaults and
  `HARRY_*` overrides, rejects invalid/legacy keys with actionable migration
  errors, and creates user-private state/log files with restricted permissions.
- **SC-041**: A pristine FreeBSD base image builds a `RUN pkg install -y` step
  without manual `ASSUME_ALWAYS_YES`; explicit overrides win, cache hits avoid
  build jails and no injected variable leaks into image metadata or cache
  identity.
- **SC-042**: `network create/connect/disconnect/inspect/ls/rm/prune` manage
  bridge/epair VNET networks with deterministic IPv4 allocation, protected
  in-use removal, owner enforcement, `pf` publishing compatibility and zero
  interface/bridge/anchor residue.
- **SC-043**: Legacy loopback-alias state and v0.2.0 configuration/state
  migration fail explicitly or follow documented migration steps; interrupted
  helper/network operations reconcile without silent orphan resources.
- **SC-044**: Architecture diagrams (Mermaid default, justified D2 exception)
  and updated runbooks/README/CLI/network/migration compatibility documentation
  match verified behaviour; no stale or unverified claims remain.
- **SC-045**: Every included package reaches 100% statement coverage, the
  FreeBSD 14.5 E2E suite passes helper/VNET failure and residue checks, and
  identical clean-host `amd64`/`arm64` Phase 4 exit evidence is recorded.
- **SC-046**: A default jail rejects System V IPC workloads and approved
  capabilities enable them through the helper with private `new` namespaces;
  canonical capabilities persist across start/restart, appear in structured
  inspection, reject unsafe/unknown/unauthorised input before mutation with
  audit evidence and leave no residue.
- **SC-047**: Live `RUN` output streams progressively in all modes; successful
  terminal output clears by default and failed output is always retained
  bounded/redacted; `--keep-run-output` retains terminal scrollback only;
  `plain`/`rawjson`/quiet behave deterministically; secrets/control data are
  redacted/sanitised/bounded; cancellation/write failure cleans up with no
  residue and no output is persisted anywhere.

## 🧯 Failure Modes and Required Handling
| Failure | Required handling |
| :--- | :--- |
| Helper absent, stopped, restarting, wrong protocol version or stale socket | Fail closed before mutation with actionable service/socket/version error; never fall back to root execution; remove only verified stale sockets on helper start. |
| Unauthorised, foreign-owner or malformed peer request | Deny with bounded error and audit without leaking details; no state/lease mutation; root repair records explicit ownership changes. |
| Path escape, traversal, symlink/special file or unreadable bind/copy source | Reject before host mutation with a path/permission error; `os.Root`/`openat` confinement and caller-permission checks enforce scope. |
| Helper crash or interrupted operation | Reconcile journals, leases, datasets, network interfaces, `pf` anchors and ownership on helper start/next command; report unresolved residue explicitly. |
| Invalid or legacy configuration | Refuse startup/mutation with the offending key and migration guidance; never silently use defaults for old keys. |
| Network creation/attachment failure or route/address conflict | Roll back bridge/epair/address/state changes atomically; report the conflict; leave no orphan interfaces or leases. |
| Network removal/prune with attached or running jails | Protect attached/running networks and report per-item failures; never remove active interfaces or `pf` rules. |
| Package bootstrap/build network failure | Bound output and clean up build jail, epair/address lease, resolver and working dataset; preserve prior layers/tags. |
| Cross-owner or concurrent mutation race | Serialise locks/leases, deny non-owner access, recover cleanly and record audit/event outcomes without lost updates. |
| Unsupported, unsafe or non-canonical jail capability, including `allow.sysvipc` or `inherit` | Reject before any jail/dataset/state mutation with an explicit error; never render accepted input or substitute `allow.sysvipc`; audit rejected requests where helper context exists. |
| Capability excluded by root helper policy or malformed persisted capability state | Deny as `unauthorized` or fail state validation before start/restart; preserve prior state, report an actionable policy/state error and never silently drop capabilities. |
| `RUN` output leaks secrets, floods terminals or becomes durable state | Redact image `ENV` values before line rendering across chunk/line boundaries; strip ANSI/VT controls and sanitise output; bound lines/tail/window; clear successful TTY output by default and retain bounded failure output; `--keep-run-output` is scrollback-only; never persist output in state/events/image/logs/audit. |
| `RUN` output stdout write fails, helper disconnects or build is cancelled | Report the write/stream error explicitly, cancel the helper command, restore resolver and clean the build jail, address lease and working dataset; retain bounded failure output where possible without corrupting state or leaving residue. |
| Stale or inaccurate architecture/documentation diagrams | Update diagrams and docs in the same change as verified behaviour; unresolved D2 rendering is documented, never silently claimed. |

## 📌 Assumptions
- **Platform and permissions:** FreeBSD 14.5 hosts provide `zfs`, `jail`,
  `jexec`, `ifconfig`, `pfctl`, `devfs`, `rctl`, `cpuset`, `getpeereid`/
  `LOCAL_PEERCRED` and `epair(4)`/`bridge(4)` as required; administrator can
  install the helper service, create a helper group/policy and grant operator
  access.
- **Root bootstrap:** administrator runs the documented root bootstrap/repair
  mode for initial host/helper setup; normal operations do not elevate
  privileges, invoke `sudo`/`doas` or auto-start the helper.
- **State defaults:** configuration remains at `~/.harry/config.yaml`;
  `paths.state`/`paths.log` default to user-private directories under the
  operator home; helper-private state defaults to a root-only system directory
  and root-owned helper configuration controls managed roots. Exact installed
  paths and service names are fixed in the Phase 4 plan/contracts without
  weakening ownership requirements.
- **Network model:** Phase 4 supports named IPv4 bridge-backed networks and VNET
  jails; a documented default VNET network is used when `--network` is omitted.
  IPv6, non-bridge drivers, overlay/swarm/ingress, links/link-local IPs, custom
  IPAM options and non-local scopes fail explicitly and remain future work.
- **Migration:** v0.2.0 root-owned state/config and loopback-alias jails are not
  silently converted; the migration guide defines explicit export/recreate or
  remove/rebuild steps and the helper admin repair path.
- **SysV IPC capabilities:** FreeBSD 14.5 `jail(8)` provides granular
  `sysvmsg`, `sysvsem` and `sysvshm` parameters with `new`, `inherit` and
  `disable` values. Phase 4 uses only `new` values and treats absent
  parameters as disabled; PostgreSQL/PostGIS workloads need at least
  `sysvshm` and `sysvsem`, while `sysvmsg` completes the closed private
  namespace surface.
- **Build output streaming:** helper stream frames carry bounded `RUN`
  stdout/stderr chunks to the CLI; the CLI owns line assembly, redaction,
  sanitisation and terminal rendering. No build log daemon or durable log
  files exist; terminal capacity/ANSI support determines dynamic rendering and
  non-terminal/plain/rawjson outputs remain deterministic.
- **Build/network boundaries:** build jails and VNET workloads use the
  privilege-separated helper and existing ZFS layer model; `RUN --network`
  modifiers and advanced build syntax remain Phase 6.
- **No general daemon:** the only persistent service is the narrow root-owned
  helper; observability stays synchronous and no HTTP/gRPC remote API,
  scheduler or container runtime is introduced.
- **Diagrams and verification:** Mermaid renders in repository documentation;
  D2 is used only for diagrams Mermaid cannot express clearly and requires
  maintainer notification plus a documented rendering follow-up.

### 🧪 Verification Environments
- **Unit/adapter suite:** helper protocol/auth/path/state and network adapters
  run behind fakes and golden fixtures; every included package meets 100%.
- **FreeBSD E2E:** isolated FreeBSD 14.5 amd64/arm64 guests exercise
  unprivileged workflows, helper denial/failure, config migration, package
  bootstrap, VNET networks, `pf` publishing and zero residue; emulation is
  functional parity only.
- **Clean-host exit:** `scripts/phase-exit.sh` is extended for Phase 4 and run
  on clean `amd64`/`arm64` hosts; unverified or hardware-specific gaps are
  reported explicitly.
- **No fake completion:** unit tests alone do not close E2E-verified
  capabilities; diagrams/docs must reflect verified behaviour.

## ❓ Decisions
| ID | Decision | Status | Value or proposal | Why it matters |
| :--- | :--- | :--- | :--- | :--- |
| **OD-36** | Helper transport and privilege model | **Resolved by HP-531 spike** | Single root-owned Unix-socket helper, same compiled binary service entry point, rc.d launch, kernel peer credentials with root-owned allowlist and socket `0660 root:harry`, no TCP/setuid/sudo normal path. | Gives a narrow auditable local boundary before VNET and all mutations depend on it. |
| **OD-37** | State and ownership model | **Resolved in this specification** | User-private paths for config/state/logs/credentials; separate root-private helper state for ownership/leases/journals/audit; owner UID enforced with explicit root repair. | Prevents cross-user mutation and keeps helper authoritative without root-owned user files. |
| **OD-38** | Configuration schema refresh | **Resolved by maintainer decision** | Nested kebab-case schema with `paths.state`/`paths.log`, `network.jail.interface`/`cidr`, `network.published-interface`, `stop.timeout` duration, `images.mirror`; clean break with legacy rejection and migration. | Removes ambiguous/unused keys and aligns user-private ownership with rootless operation. |
| **OD-39** | VNET network model and migration | **Resolved in this specification** | Managed IPv4 bridge/epair networks, documented default network, VNET jails, preserved `pf` publishing; unsupported IPv6/overlay/non-bridge options fail explicitly; legacy loopback aliases need explicit migration. | Delivers FR-20 without scope creep or silent unsafe migration. |
| **OD-40** | Build package bootstrap | **Resolved by maintainer decision** | Inject build-jail-only `ASSUME_ALWAYS_YES=yes` unless explicitly set; preserve overrides; never persist in image metadata/cache; validate through VNET build networking. | Makes pristine-image `RUN pkg` work non-interactively without changing image content. |
| **OD-41** | Helper protocol and confinement | **Resolved by maintainer decision** | Versioned bounded length-prefixed strict JSON frames, typed operation allowlist, `os.Root`/`openat` managed-root confinement, dedicated grant/repair paths and caller-permission checks for bind/copy sources. | Provides implementable security requirements and testable failure cases. |
| **OD-42** | Documentation diagram and evidence policy | **Resolved by maintainer decision** | Mermaid is the default inline format; D2 is an allowed exception with maintainer notification and deferred render automation; architecture diagrams and clean-host evidence are required phase outputs. | Keeps diagrams reviewable and avoids a premature rendering toolchain. |
| **OD-43** | Typed jail capabilities and SysV IPC | **Resolved in this specification** | Closed canonical capabilities `sysvshm`, `sysvsem` and `sysvmsg` render only private `new` namespace values; `sysvipc` CLI alias expands to all three; no `inherit`, deprecated `allow.sysvipc` or raw jail parameters; root helper policy gates requests; canonical state persists in a T040 extension of jails.json v3. | Unblocks PostgreSQL/PostGIS without exposing host IPC or allowing raw jail-parameter injection. |
| **OD-44** | Live build `RUN` output | **Resolved in this specification** | Stream `RUN` stdout/stderr through helper `build.run` stream frames; default dynamic TTY tail clears successful output on completion while failed output is always retained bounded/redacted; `--keep-run-output` retains terminal scrollback only; `plain`/`rawjson`/`--quiet` have explicit line/record/precedence contracts; output is redacted, sanitised, bounded and never persisted. | Delivers Docker-like progressive build feedback without leaking secrets, flooding terminals or creating durable log state. |

## 🔗 Traceability
| BRD requirement | Specification coverage |
| :--- | :--- |
| FR-23 Rootless privilege separation | US-1, US-6; FR-178 to FR-186, FR-197, FR-198; SC-038, SC-039, SC-043 |
| FR-25 Configuration schema refresh | US-2; FR-187 to FR-189; SC-040 |
| FR-11 Build package/bootstrap compatibility | US-5; FR-190, FR-191; SC-041 |
| FR-20 Virtual networks | US-3, US-4; FR-192 to FR-196; SC-042, SC-043 |
| FR-26 Typed jail capabilities | US-8; FR-201 to FR-205; SC-046 |
| FR-27 Live build `RUN` output | US-9; FR-206 to FR-210; SC-047 |
| Phase 4 verification, diagrams and documentation | US-7; FR-199, FR-200; SC-044, SC-045 |
| BRD BO-1, BO-4, BO-6 and security constraints | US-1, US-4, US-6; FR-181 to FR-186, FR-197, FR-198; Failure Modes |

## 📚 References
- [BRD.md](../../BRD.md) — Phase 4 FR-20, FR-23, FR-25, FR-26 and FR-27,
  risks and assumptions.
- [HP-531 spike verdict](https://github.com/geo-gaussian/harry/discussions/530) —
  peer credentials, helper boundary, path confinement and protocol findings.
- [spike/HP-531](https://github.com/geo-gaussian/harry/tree/spike/HP-531) —
  protected evidence tag.
- [Phase 1 specification](../001-mvp-core/spec.md) — state, lifecycle, image
  identity, host-setup and safety foundations.
- [Phase 2 specification](../002-declarative-builds/spec.md) — build engine,
  layer cache, build jails and package/network execution.
- [Phase 3 specification](../003-operational-parity/spec.md) — lifecycle,
  observability, volumes, limits, transfer, pruning and compatibility
  foundations.
- [ARCHITECTURE.md](../../ARCHITECTURE.md) — current adapter, state and network
  boundaries.
- [README.md](../../README.md) — Phase 4 command surface and configuration
  documentation.
- [docs/test-host.md](../../docs/test-host.md) — clean-host test lifecycle and
  phase-exit runbook.
- #528 — Phase 4 — Product epic.
- #531 / Discussion #530 — rootless-helper design spike.
- #532 — build-jail package bootstrap task.
- #536, #537 — diagramming skill and architecture diagrams.
- #540 — Phase 4 specification ticket.
- #625 — Phase 4 typed jail capabilities specification amendment.
- #629 — Phase 4 live build `RUN` output specification amendment.

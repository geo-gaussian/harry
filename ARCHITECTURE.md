# 🏗️ Architecture

<!-- cspell:ignore ZDAT JPROC -->

## 🎯 Purpose and Status

harry aims to offer a Docker-like command-line experience for managing
FreeBSD jails and related resources, backed by OpenZFS. The long-term product
covers jail lifecycle, images, virtual networks, volumes, resource limits and
system inspection. The current release v0.2.0 delivers Phases 1–3; the later
phases remain planned. [BRD.md](./BRD.md) is the phased requirements baseline
for that goal.

The repository is a Go CLI with the Phase 1 core, Phase 2 build and image
commands and the Phase 3 operational surface implemented and unit-tested. The
Phase 1 core lifecycle, entry-point exit detection, run-control service
boot/shutdown, interactive stdio, crash recovery, image hygiene and port
publishing are exercised by the FreeBSD 14.5 E2E job and the pinned hardware
phase-exit run recorded in the
[Phase-Exit Report](specs/001-mvp-core/quickstart.md#-phase-exit-report).
`--rm` remains. Raw mode and window resizing are deferred by R-8.

Phase 2 delivers deterministic build-file discovery and strict Docker/BSD
profiles, the Jailfile parser with deferred warning/Phase 6 failure policy,
safe context copy and bounded local `ADD`, `COPY`/`ADD` modifiers and metadata
composition, canonical ZFS layer caching, the concrete ephemeral build-jail
adapter with temporary resolver handling and address leasing, shared tag/layer
removal, redacted history, built-image lifecycle and clean-host `host-setup`
managed blocks. Those flows are unit-tested and verified by the FreeBSD 14.5
E2E suite and the clean-host phase-exit checklist on `amd64` and `arm64`; the
side-by-side evidence is recorded in the
[Phase 2 exit report](specs/002-declarative-builds/quickstart.md#-phase-2-exit-report).
Phase 3 — Operational parity delivers the remaining lifecycle commands,
no-daemon observability, shared structured output, ZFS-backed volumes and
mounts, resource limits, jail-to-image transfer, runtime directives, pruning
and live build progress. These flows are unit-tested, covered by the FreeBSD
14.5 E2E suite and recorded with identical clean-host `amd64`/`arm64` exit
evidence in the [Phase 3 exit report](specs/003-operational-parity/quickstart.md#-phase-3-exit-report).
Virtual network commands and registry and image-transfer commands still return
a not-implemented error until their later phases.

### 🧭 Phase 1 As Built

| Area | State |
| :--- | :--- |
| `host-setup`, `pull`, `run -d`, `ps`, `exec`, `stop`, `rm`, `images`, `rmi` | Implemented, unit-tested and exercised by the FreeBSD 14.5 E2E job |
| Durable state, reconciliation, root check and error boundary | Implemented |
| Encoding-version migration | Implemented: reconcile renames image datasets idempotently when the encoder version advances, updates the record and appends an `encoding.migrate` event; crash-point tests inject a higher encoder version |
| Entry-point and run-control runtime modes | Entry-point records its exit status and `ps -a` reports `exited (code)`; run-control boots `/etc/rc`, shuts services down with `/etc/rc.shutdown` and is E2E-verified | `--rm` |
| Interactive `run -i` and `exec -i` | Implemented: standard streams are inherited, `-t` requires a terminal and the exit code is propagated | Raw mode and window resizing deferred by R-8 |
| Port publishing and `pf` redirects | Implemented for `run -p`; per-jail `rdr` rules are loaded, listed and released on `stop`/`rm`, and disabled pf, missing anchor and syntax errors are classified; host-local reachability is E2E-verified and external-interface LAN reachability is verified on the pinned hardware run | — |
| Crash recovery and partial-create tests | Implemented: creating/partial/error records and orphaned allocations are reconciled; crash-after-clone, crash-after-start and orphan-allocation E2E pass | — |
| Jail and ZFS adapter fixtures and error classes | `jls` and `zfs-list` fixtures replay; jail and pf error classes are classified; ZFS mount/unmount, busy retry and error context are covered | — |
| Phase 1 exit | Hardware run, clean-host teardown and exit criteria recorded in the [Phase-Exit Report](specs/001-mvp-core/quickstart.md#-phase-exit-report) |

### 🧭 Phase 2 As Built

| Area | State |
| :--- | :--- |
| `init`, build-file discovery, profiles and warnings | `harry init` writes the starter `Jailfile` and refuses case-insensitive overwrite; deterministic discovery, strict Docker/BSD modes, explicit mode flags, deferred warning/skip summaries and Phase 6 rejection are unit-tested and E2E-verified |
| Build engine, cache and layer lifecycle | Canonical hash/cache decisions, ZFS layer snapshots, working clones, `--no-cache` reload/conflict handling, failure cleanup and stale-build reconciliation are unit-tested and E2E-verified; cache misses and hits are deterministic |
| Build jails and network `RUN` | Ephemeral `hp-build-<id>` jails, temporary resolver handling, ephemeral address leases, bounded output redaction and network-dependent RUN cache miss/hit are E2E-verified on FreeBSD 14.5 `amd64` and `arm64`; shared host networking remains until Phase 4 |
| Extended directives, modifiers and command matrix | `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`, `ENV`, `EXPOSE`, `COPY`/`ADD` `--chown`/`--chmod`/`--exclude`, local tar/gzip/bzip2 `ADD`, metadata filesystem effects and the full `ENTRYPOINT`/`CMD` matrix are unit-tested and E2E-verified |
| Tags, history and shared removal | `tag`, redacted base-to-top `history`, shared-layer `rmi` rules, referencing-jail refusal and built-image lifecycle with port publishing are unit-tested and E2E-verified |
| Clean-host ownership and Phase 2 tooling | `host-setup` owns managed `pf.conf`/`devfs.rules` blocks with backups, validation, rollback and confirmation; the E2E suite and phase-exit script cover Phase 2 scenarios, failure injection and clean-host teardown on `amd64` and `arm64` |
| Phase 2 exit | Complete: clean-host `amd64`/`arm64` checklist and parity evidence are recorded in the [Phase 2 exit report](specs/002-declarative-builds/quickstart.md#-phase-2-exit-report) |

### 🧭 Phase 3 As Built

| Area | State |
| :--- | :--- |
| Jail lifecycle | `create`, `start`, `restart`, `rename`, `pause`, `unpause`, `kill`, `cp`, `attach`, `top`, `wait`, `stop`, `rm` and `jail prune` share state locking, reconciliation, event recording, `STOPSIGNAL` defaults and overrides, rollback and zero-residue cleanup; user-tested and E2E-verified |
| Observability and host queries | `logs`, `stats`, `events`/`system events`, `system df` and `system info` query host and log state synchronously without a daemon and report unavailable facts explicitly; unit/adapter-tested and E2E-verified |
| Structured output | Shared table, JSON and Go-template formatting covers jail, image, history, inspect, volume, port and observability records with quiet mode, validation, redaction and explicit write errors; unit-tested and E2E-verified |
| Volumes and mounts | ZFS-backed named and anonymous volume CRUD and prune, bind and named `-v/--volume` mounts, `--volumes-from` inheritance, image `VOLUME` application, reference protection and mount cleanup are unit-tested and E2E-verified |
| Resource limits | CPU, CPU-set, memory, swap and process-count validation and application through `rctl(8)`, `cpuset(1)` and jail parameters, with requested/applied reporting, atomic per-jail `update` and removal cleanup; unit/adapter-tested and E2E-verified |
| Jail-to-image transfer | `commit`, `diff`, `export` and `import` share the Phase 2 layer/identity model, metadata subset validation, normalized safe archives, duplicate-tag and failure cleanup rules; unit-tested and E2E-verified |
| Runtime directives | `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` inherit and clear through metadata composition, history, cache identity, structured inspection and runtime behaviour with no health probe daemon; unit-tested and E2E-verified |
| Pruning | `jail prune`, `image prune`, `volume prune` and combined `system prune` support filters, confirmation/force, protected references and dependents, reclaimed reporting and per-item failure cleanup; unit-tested and E2E-verified |
| Build progress | Live stdout plan/cache/step/warning/result events and `--quiet` plus `--progress auto`, `plain`, `tty` and `rawjson` rendering with terminal detection, redaction and explicit stream failure handling; live helper-streamed `RUN` lines are assembled, redacted across chunks, sanitised, bounded and rendered in TTY, plain and raw JSON modes; unit-tested and E2E-verified |
| Phase 3 exit | Complete: clean-host `amd64`/`arm64` checklist and parity evidence are recorded in the [Phase 3 exit report](specs/003-operational-parity/quickstart.md#-phase-3-exit-report) |

## 🧩 Current Structure

- `main.go` calls `command.Execute`.
- `command/` defines the Cobra command tree, flags, argument validation,
  top-level shorthands, configuration initialisation, and version output.
  Phase 1–3 command groups and shorthands are wired; `build` uses the concrete
  ephemeral build-jail adapter and leases, `run` applies built-image metadata
  and command composition, and `volume`, `system`, `jail`, `image` and `inspect`
  handlers use the Phase 3 services. Network commands and registry/image
  save/load placeholders return a not-implemented error.
- `internal/config/` resolves flags, `HARRY_*` environment variables, the
  YAML configuration file and built-in defaults; `internal/image/` resolves,
  downloads, verifies and extracts base archives; `internal/lifecycle/` creates,
  starts, stops, lists, reconciles, records, executes commands in and removes
  jails, releases their network resources, and lists and removes images;
  `internal/jail/` defines the domain types, the jail adapter seam and the
  ephemeral build-jail runner. `internal/runner/` is the only package that
  executes a host command. `internal/zfs/` and `internal/network/` carry the
  dataset, pf anchor, loopback and address adapters; `internal/host/` adds the
  version policy, host setup and managed host blocks; `internal/jailfile/`
  holds build-file discovery, parsing, composition, profile and warning rules;
  `internal/format/` holds the shared table, JSON and Go-template formatter;
  `internal/limits/` validates and applies CPU, memory, swap and process limits
  through `rctl(8)` and `cpuset(1)`; `internal/observe/` implements logs,
  stats, events and host overview queries; `internal/volume/` implements
  ZFS-backed volume records, mounts and reference protection;
  `internal/jailimage/` implements commit, diff, export and safe import;
  `internal/build/` holds context/archive handling, copy/modifiers, canonical
  layer hashing, cache decisions, layer publication/cleanup, live progress
  rendering and the build engine; `internal/state/` and `internal/encode/`
  hold the JSON store, event log and dataset-name codec.
- `.specify/` contains the Spec Kit templates, scripts, and workflow;
  `.github/skills/` contains the Copilot skills. Feature specifications will
  normally be created under `specs/`.
- Maintainer-only tracker audits under `scripts/quality-checks/` include
  `ticket-audit.sh` for board and hierarchy hygiene and `phase-exit-audit.sh`
  for the clean-house phase-exit gate with maintainer-approved carry-overs.
  `ticket-key.sh` reads the repository-bound ticket key from
  `project.yaml` and parses padded ticket identifiers for those checks.
- `e2e/` holds the FreeBSD-only acceptance harness. It creates a unique
  file-backed pool, dataset, state file and test anchor per run, exercises real
  ZFS snapshot, clone and destroy operations plus jail start, exec and remove,
  runs the documented Phase 1 quickstart through the built CLI, exercises Phase 2
  scaffold, discovery, modes, modifiers, cache, command-matrix, tag/history/rmi,
  built-image lifecycle and network RUN scenarios, and exercises Phase 3
  lifecycle, observability, structured output, volumes and mounts, limits,
  jail-to-image, runtime directives, pruning and build-progress scenarios;
  injects pull, clone, start, exec, stop, destroy, working-clone, apply,
  snapshot, rename, publish, build-jail start/resolver/network, host-setup
  rollback and interrupted-build failures with residue checks, reports the
  FreeBSD version and always tears the environment down.
- The GitHub and Forgejo quality-assurance workflows run Go checks and cross-compile
  FreeBSD binaries. Both also run a `vmactions/freebsd-vm` E2E job on FreeBSD
  14.5 that runs the harness in `e2e/` through `scripts/e2e.sh`; the harness
  prepares the dedicated file-backed pool and `pf` anchor, and the job uploads
  the host version and per-attempt logs. The E2E job is a required check for
  `main`. Pull requests targeting `main` run checks while draft, a final
  cancellation-safe `pull-request-state` job marks draft pull requests ready
  after all jobs succeed and returns ready pull requests to draft after a
  failure, pull-request concurrency cancels superseded runs so the latest run
  owns all check contexts, main pushes queue without cancellation, and
  pull-request size checks compare each stacked layer with its direct base SHA. Pull requests whose changed paths are all explicitly allowlisted
  non-runtime paths still report that required check as successful but skip the
  E2E build, FreeBSD guest, suite and log upload; runtime code, `Makefile`,
  `testdata`, E2E and host scripts, the quality-assurance workflows and
  `scripts/quality-checks/e2e-scope.sh` always run E2E. Branch pushes use the
  same scope classifier over the pushed range; tag pushes and manual runs
  always execute E2E.

The root command reads and validates configuration on startup. The settings
drive `host-setup`, `pull`, `build`, `run`, `ps`, `exec`, `stop`, `rm`,
`images` and `rmi`; the remaining commands do not yet use them. `ps`, `run`,
`pull`, `build`, `exec`, `stop` and `rm` reconcile state with `jls` and
`zfs list` before reading or acting, and migrate image dataset names when the
encoding version advances.
`stop` and `rm` release the loopback address, port allocations and per-jail
`pf` rules. `images` lists registered images, and `rmi` refuses an image that
any jail still uses before destroying its dataset and snapshots. See
[DEVELOPMENT.md](./DEVELOPMENT.md) for validation and platform limitations.

### 🧩 Current Component and Command Flow

The implemented Phase 1–3 CLI keeps command handlers thin and routes host
interaction through domain services, adapters and the shared runner. This is
the current v0.2.0 flow; the planned Phase 4 helper boundary below changes who
holds privilege, not the domain separation.

```mermaid
flowchart LR
  CLI[CLI command handlers] --> CFG[Configuration and state paths]
  CLI --> SVC[Lifecycle, build, observe, volume and format services]
  SVC --> STATE[StateStore JSON and event log]
  SVC --> ZFS[ZFSManager]
  SVC --> JAIL[JailManager]
  SVC --> NET[NetworkManager]
  SVC --> RUN[CommandRunner]
  RUN --> TOOLS[Host tools with separate arguments]
  ZFS --> ZDAT[(ZFS datasets and snapshots)]
  JAIL --> JPROC[(jail, jexec and jls)]
  NET --> PF[(pf anchors and loopback)]
```

## 🗺️ Planned Architecture

The following describes the implemented design and how later phases extend it.
Requirements and acceptance criteria live in [BRD.md](./BRD.md).

### 🧱 Layering

Commands stay thin. Each capability is implemented in a domain service that
depends on narrow interfaces for host interaction:

- `ZFSManager`: dataset creation, cloning, snapshot management and destruction;
- `JailManager`: jail creation, execution, status polling and teardown;
- `NetworkManager`: address allocation, interface attachment and `pf` anchor
  updates;
- `StateStore`: jail, image and port-allocation metadata plus an
  append-only event log;
- `CommandRunner`: executes a host command with separate arguments and returns
  stdout, stderr and an exit code.

Host adapters call `zfs`, `jail`, `jexec`, `jls` and `pfctl` with separate
arguments, always through `CommandRunner`. Business logic must not invoke host
tools directly, so that it is testable deterministically on any platform.

### 🗂️ ZFS Dataset Layout

The dataset root comes from configuration (`zfs.dataset`, default
`zroot/harry`):

```text
<dataset>/
├── images/
│   └── <encoded-image>@base      # Pulled base image snapshot
├── layers/
│   └── <layer-hex>@layer         # Immutable build layer snapshot
├── build/
│   └── <build-id>/               # Ephemeral working clone
└── jails/
    └── <jail_id>/                # Writable user jail clone
```

Image identity is canonical in the state store as `repository:tag` plus a
digest; the dataset path is a derived, escaped representation. The encoding is
a byte-wise whitelist: `A-Z`, `a-z`, `0-9`, `.` and `-` pass through, `_`
becomes `_5F`, and every other byte becomes `_` plus two uppercase hex digits.
Each image dataset records `harry:identity` and
`harry:encoding` user properties, and `reconcile` renames datasets
idempotently when the encoding version advances. Jails are writable clones of
the layer snapshot they were created from.

### 🧱 Host Managed Blocks and pf Anchor

`host-setup` owns the managed host configuration; no other command edits
`/etc/pf.conf`, `/etc/devfs.rules` or `/etc/rc.conf.d/netif`. Each managed block
is delimited by `# BEGIN harry` and `# END harry` markers,
preserves every unrelated line, and keeps one retained
`<path>.pre-harry` backup before the first change. A candidate file is
written atomically through `<path>.harry.tmp` and rolled back to the
backup (or removed when it did not exist) if validation or reload fails.

- **`/etc/pf.conf`:** the managed block inserts the parent anchor rules
  `rdr-anchor "harry/*"` and `anchor "harry/*"` before the first
  filter rule so redirects and filter rules apply. A candidate file is checked
  with `pfctl -nf` before it replaces `/etc/pf.conf`, and `pfctl -f` reloads the
  active ruleset. Existing exact anchor lines outside the managed block are
  accepted only when both are present; partial or duplicate anchor entries are
  refused.
- **Per-jail redirects:** each jail's `rdr` rules live only in the
  `harry/<jail-id>` sub-anchor. VNET redirects target the primary (first)
  membership address; publishing on an internal primary network is rejected
  before mutation and the helper revalidates the primary membership before
  start. Applying redirects replaces that sub-anchor's contents idempotently;
  forced removal of a published primary network removes its redirects and port
  allocations with rollback. `stop` and `rm` flush the jail's filter and
  translation rules, and reconciliation prunes sub-anchors whose jail is no
  longer recorded. No rule is written outside the `harry` anchor tree, and a
  disabled `pf` or missing parent anchor is classified explicitly.
- **`/etc/devfs.rules`:** the managed block defines `[harry=<number>]`
  with `$devfsrules_hide_all`, `$devfsrules_unhide_basic` and
  `$devfsrules_unhide_login`. `host-setup` reuses an existing managed or
  operator-managed `harry` ruleset number, or selects the lowest unused
  number starting at 10. A conflicting or duplicate ruleset is refused, and a
  reload failure rolls the file back.
- **`/etc/rc.conf.d/netif`:** the managed block adds the configured loopback
  interface to `cloned_interfaces` when no operator setting already includes it
  and persists `ifconfig_<interface>_alias0="inet <gateway>/<prefix>"` for the
  subnet's gateway address (default `lo1` and `10.0.0.1/24` for
  `10.0.0.0/24`). A conflicting operator `cloned_interfaces` setting fails with
  the exact replacement line instead of being overwritten.

`host-setup` prints checks, exact planned changes and warnings, requires
confirmation on a terminal unless `-y`/`--yes` is given, refuses to change a
non-terminal host without those flags, and writes nothing in `--dry-run`. The
second run reports the host as initialised and emits no change lines.

### 🔁 Layer Lifecycle

A build step hashes its parent identity, profile, instruction, modifiers,
skipped classification and copied/added content. A matching immutable layer
snapshot with matching `harry:layer`, `parent` and `mode` properties is
reused without creating a working clone or build jail. On a miss the engine
clones the parent snapshot to `<dataset>/build/<build-id>`, mounts and applies
the instruction, snapshots `@layer`, renames the dataset to
`<dataset>/layers/<layer-hex>`, sets its properties and destroys working clones
with bounded busy retries on failure. `--no-cache` executes every step and
compares only `zfs diff` paths against the shared parent snapshot, reusing
equal immutable snapshots or failing with `ErrLayerConflict` on divergence. If
`zfs diff` is unavailable, a paired byte-for-byte comparison verifies content,
modes, ownership, entry types, symlinks and special entries without hashing.
Active transactions are persisted in
`builds.json` under the state lock. Cache-miss `RUN` steps execute in an
ephemeral `hp-build-<build-id>` jail with temporary resolver handling and an
ephemeral loopback address lease, both removed before snapshots or cleanup.

```mermaid
flowchart TD
  Plan[Plan Jailfile step] --> Hash[Hash parent, instruction and inputs]
  Hash --> Lookup{Immutable layer matches?}
  Lookup -- yes --> Reuse[Reuse cached layer]
  Lookup -- no --> Clone[Clone working dataset from parent]
  Clone --> Apply[Apply step or run build jail]
  Apply --> Snapshot[Snapshot and publish layer]
  Snapshot --> Done[Record history and return result]
  Reuse --> Done
  Apply -- failure --> Cleanup[Destroy working clone and release lease/resolver]
  Cleanup --> Fail[Report bounded error]
```

### 🌐 Network Model and Migration Path

Phase 1 assigns each jail an address on a dedicated loopback interface and
configures it to use that address. Jails share the host network stack, so they
are not isolated at layer 3.

Phase 4 replaces this with `epair(4)`/`bridge(4)` and VNET jails. To keep that
migration contained, jail state records a `network_mode` field from
Phase 1, address handling sits behind `NetworkManager`, and `pf` mapping logic
is independent of the addressing mode.

```mermaid
flowchart LR
  subgraph OldPhase[Phase 1 current loopback alias]
    L1[Jail shares host stack] --> L2[lo1 alias 10.0.0.x]
  end
  subgraph NewPhase[Phase 4 planned VNET]
    V1[VNET jail] --> V2[epair pair]
    V2 --> V3[Bridge network subnet]
    V3 --> V4[pf rdr anchor 8080 to jail port 80]
  end
  OldPhase -.->|explicit migration never silent| NewPhase
```

### 🧠 State and Recovery

State lives as `jails.json`, `images.json`, `volumes.json`, `builds.json`,
`ports.json` and an append-only `events.jsonl` under the configured data
directory (`/var/db/harry` by default), avoiding a database or cgo
dependency. Phase 4 uses `jails.json` `schema_version: 3` with VNET endpoint
records and optional sorted unique canonical capabilities (`sysvshm`,
`sysvsem`, `sysvmsg`), `images.json` `schema_version: 3` and `volumes.json`
`schema_version: 1`, while `builds.json`, `ports.json` and `events.jsonl`
remain `schema_version: 1`. Capability validation rejects aliases, duplicates,
unsorted entries and unknown or raw values; legacy jails migrate with empty
capabilities. Root helper policy `policy.allowed_capabilities` gates typed
`jail.start` requests and malformed sets fail before mutation; the helper
renders only private `new` namespace parameters into its jail configuration
and records canonical capability names with the outcome in audit detail.
VNET jail lifecycle resolves helper-owned
memberships into `vnet.interface` entries, attaches epairs and configures
addresses inside the jail on start, detaches runtime epairs on stop, and
updates endpoints atomically on connect/disconnect with rollback. Build jails
use an ephemeral helper-owned VNET membership on the external default `harry`
network, auto-created from the configured CIDR when absent, and clean up the
jail, epair, lease, membership and temporary resolver on success or failure.
`build.run` streams stdout and stderr over bounded typed frames with ordered
per-channel sequence numbers and explicit EOF, and cancellation or client
disconnect stops the command and runs cleanup. Readers
accept legacy `jails.json` v1/v2 and `images.json` v1/v2, convert them in memory and
rewrite them atomically with a `state.migrate` event on the first mutation or
reconciliation; corrupt or newer versions are
refused without being overwritten. State documents are written with mode
`0600`, an exclusive `state.lock` lock serialises writers, and every JSON
document is replaced atomically through a temporary file, `fsync` and rename
while the event log is appended and `fsync`ed. Event records carry an action,
subject, outcome and optional detail, but never ENV values, image contents or
secrets. On startup the store reconciles with `jls` and `zfs list`,
correcting jails that were stopped, removed or partially created while the CLI
was not running, validating referenced layer datasets and snapshots, cleaning
stale build jails, configs, working clones and ephemeral address leases, and
reporting orphan layer datasets without deleting completed layers.

```mermaid
flowchart TD
  Start[Command or startup] --> Lock[Acquire state lock]
  Lock --> Load[Load versioned JSON state]
  Load --> Schema{Supported schema?}
  Schema -- no --> Refuse[Refuse without overwriting]
  Schema -- yes --> Reconcile[Reconcile with jls and zfs list]
  Reconcile --> Repair[Correct stopped, missing or orphan records]
  Repair --> Write[Atomic writes and append events]
  Write --> Run[Run requested operation]
```

Dataset destruction unmounts `devfs` and `nullfs` first and then retries with
bounded backoff to tolerate `dataset is busy`. Teardown also releases the
address and removes the jail's `pf` rules.

### 🖥️ Execution Model

harry is a direct, root-privileged CLI with no daemon. Commands query the host
for live state, persist durable state through `StateStore`, and invoke host
tools with separate arguments. Implemented mutating commands refuse to run
without root, while `ps`, `images` and `version` remain usable. Configuration
and command errors pass through a redaction boundary that removes URL userinfo,
secret query values and secret-like key/value pairs before printing. A daemon
may be considered only if observability or concurrency requirements later
demand it.

### 🔐 Planned Phase 4 Privilege Separation and State Ownership

Phase 4 (BRD FR-23 and FR-25, informed by the `spike/HP-531` verdict) moves
normal operation from a root-privileged CLI to an unprivileged CLI with a
narrow root-owned local helper. The helper authenticates callers with kernel
peer credentials, validates typed operations against root-owned managed roots
and keeps authoritative ownership, lease, journal and audit state private. The
CLI keeps only user-private configuration, state, logs and credentials. This
is a planned target, not v0.2.0 behaviour.

```mermaid
flowchart LR
  Operator[Unprivileged operator] --> CLI[harry CLI]
  CLI -->|user-private config, state, logs| UserPaths[(paths.state and paths.log)]
  CLI -->|typed framed requests over Unix socket| Helper[Root-owned helper service]
  Helper --> Policy[Root-owned helper policy and managed roots]
  Helper --> HState[(Helper-private ownership, leases and audit)]
  Helper --> ZFS[ZFS datasets and layers]
  Helper --> Jails[jail, jexec and VNET epair/bridge]
  Helper --> PF[pf anchors, devfs and rc.conf blocks]
```

```mermaid
flowchart TB
  subgraph UserPaths[User-private paths 0700 and 0600]
    Config[~/.harry/config.yaml]
    State[paths.state default ~/.harry/state]
    Logs[paths.log default ~/.harry/logs]
    Creds[User credentials]
  end
  subgraph HelperPaths[Helper-private state root only]
    Owners[Owner UID and resource ownership]
    Leases[Address and port leases]
    Journal[Operation journals and recovery]
    Audit[Helper audit log]
  end
  CLI[Unprivileged CLI] --> UserPaths
  CLI -->|typed request with kernel peer identity| Service[Helper service]
  Service --> HelperPaths
  Service --> Host[ZFS, jails, VNET, pf and devfs]
```

### 📦 Planned Phase 5 OCI Distribution

Phase 5 (BRD FR-21 and FR-24) keeps ZFS snapshots and clones as the internal
image/layer model and adds an OCI external representation: manifests, configs,
layers and multi-platform indexes in OCI Image Layout archives, transferable
through any OCI Distribution-compatible registry. This diagram is the planned
flow; OCI format and registry implementation are not present in v0.2.0.

```mermaid
flowchart LR
  ZFS[ZFS images and layer snapshots] --> Export[Export to OCI layers and manifest]
  Export --> Layout[OCI Image Layout archive]
  Export --> Manifest[OCI manifest and index for freebsd/amd64 and freebsd/arm64]
  Layout --> Save[harry image save]
  Registry[OCI Distribution-compatible registry] --> Pull[harry image pull]
  Push[harry image push] --> Registry
  Manifest --> Push
  Manifest --> Load[harry image load]
  Layout --> Load
  Load --> Import[Import into ZFS image and layer records]
  Pull --> Import
  Import --> ZFS
```

### ✅ Testing Strategy

Every package, including adapters, targets 100% statement coverage. Only
`main.go`, generated code and the `osExecRunner` wrapper are excluded; the
wrapper is covered with real harmless commands.

Adapters are tested twice:

- **Unit tests** run against a fake `CommandRunner` and replay golden fixtures
  under `testdata/`. Fixtures are captured from a real FreeBSD host, and each
  set records the FreeBSD version and the command that produced it.
- The host version check is covered by a fixture captured on
  `14.5-RELEASE` amd64, plus synthetic fixtures for a pending reboot, a
  userland-only patch, a major upgrade awaiting reboot, an unsupported release
  and a custom kernel.
- **E2E tests** run the same behaviour in a real FreeBSD environment — the
  `vmactions` CI VM or a bhyve guest on the test host — using a dedicated
  file-backed pool and a test `pf` anchor. At each phase exit, one run executes
  directly on the pinned 14.5 host to validate the real NIC and LAN path. E2E
  is the source of truth: a unit test that passes while E2E fails is a defect
  in the unit test.

Machine-readable output (`zfs -H -p`, `jls --libxo json`) is preferred to keep
fixtures stable; `pfctl` text output is the most fragile and is reviewed when
the pinned FreeBSD release changes.

## 🔭 Open Decisions

The Phase 1 decisions, including the kernel-versus-userland check and the
dataset-name encoding, are resolved in
[specs/001-mvp-core/spec.md](./specs/001-mvp-core/spec.md); Phase 2 decisions
are resolved in [specs/002-declarative-builds/spec.md](./specs/002-declarative-builds/spec.md);
Phase 3 decisions OD-26 to OD-35 and its contracts are recorded in
[specs/003-operational-parity](./specs/003-operational-parity/). Later phases
settle their own decisions in their specifications rather than assuming them
here.

## 📚 Further Reading

- [BRD.md](./BRD.md) — phased requirements baseline and acceptance criteria.
- [README.md](./README.md) — intended interface and roadmap.
- [DEVELOPMENT.md](./DEVELOPMENT.md) — setup, checks and spec-driven workflow.
- [SECURITY.md](./SECURITY.md) — privilege, isolation and reporting policy.

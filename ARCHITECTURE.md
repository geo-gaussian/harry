# 🏗️ Architecture

<!-- cspell:ignore doas -->

## 🎯 Purpose and Status

harry aims to offer a Docker-like command-line experience for managing
FreeBSD jails and related resources, backed by OpenZFS. The long-term product
covers jail lifecycle, images, virtual networks, volumes, resource limits and
system inspection. The current release **v0.2.0** delivers Phases 1–3; Phase 4
is implemented in this checkout and verified by unit, adapter and FreeBSD 14.5
E2E coverage, while its clean-host `amd64`/`arm64` exit evidence remains to be
recorded. Phases 5–6 remain planned. [BRD.md](./BRD.md) is the phased
requirements baseline for that goal.

The repository is a Go CLI with the Phase 1 core, Phase 2 build and image
commands, the Phase 3 operational surface and the Phase 4 rootless helper,
virtual networking, typed capability and live build-output implementation.
The Phase 1 core lifecycle, entry-point exit detection, run-control service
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
synchronous observability, shared structured output, ZFS-backed volumes and
mounts, resource limits, jail-to-image transfer, runtime directives, pruning
and live build progress. These flows are unit-tested, covered by the FreeBSD
14.5 E2E suite and recorded with identical clean-host `amd64`/`arm64` exit
evidence in the [Phase 3 exit report](specs/003-operational-parity/quickstart.md#-phase-3-exit-report).

Phase 4 — Rootless privilege separation and virtual networking is implemented
under [specs/004-rootless-virtual-networking](specs/004-rootless-virtual-networking/).
Normal commands run as an unprivileged operator through the narrow root-owned
`potter` helper service over `/var/run/harry/potter.sock`; the helper is the
only persistent `harry` background process and there is no general-purpose
daemon, scheduler, remote API, background observability collector or container
runtime. Phase 4 also adds the nested configuration schema and migration
diagnostics, managed `epair(4)`/`bridge(4)` VNET networks, typed
private-namespace capabilities and helper-streamed live build `RUN` output.
Registry and image-transfer commands remain Phase 5 placeholders and fail
explicitly before mutation; advanced build syntax remains Phase 6.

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

### 🧭 Phase 4 As Built

| Area | State |
| :--- | :--- |
| Rootless helper boundary | `harry helper setup`/`repair` are root-only; normal commands run unprivileged in group `harry` and fail closed when the `potter` service, socket or protocol version is unavailable. The service authenticates kernel peer credentials, accepts only closed typed operations scoped to managed roots, bounds frames and connections, passes validated descriptors and exposes no generic host command or HTTP API; unit/adapter-tested and E2E-verified |
| Configuration schema and migration | Nested kebab-case `paths`, `zfs`, `network`, `stop` and `images` schema with `HARRY_*` overrides, strict YAML validation, user-private `0700`/`0600` paths, explicit legacy key/environment/path errors and a clean-break migration guide; unit-tested and documented in the [v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md) |
| Ownership, recovery and audit | Helper-private `ownership.json`, `networks.json`, `leases.json`, journals and rotated redacted `audit.jsonl`; owner UID enforcement, cross-owner denial, per-resource locks, rollback, startup reconciliation and explicit root `helper repair` ownership transfers are unit/adapter-tested and E2E-verified |
| Virtual networks and VNET jails | Managed IPv4 bridge networks with deterministic IPAM, default `harry` network, VNET `epair`/bridge lifecycle, external `harry/net-ID` NAT/pass rules, preserved `harry/jailID` redirects, internal-network publishing rejection and legacy `loopback-alias` migration errors; unit/adapter-tested and E2E-verified |
| Typed private-namespace capabilities | Closed canonical `sysvshm`/`sysvsem`/`sysvmsg` vocabulary with `sysvipc` expansion, root `policy.allowed_capabilities` gating, immutable persisted sorted `capabilities` in `jails.json` v3, helper-only `new` namespace rendering, canonical inspect output and audit detail; unit/adapter-tested and E2E-verified |
| Build bootstrap and live `RUN` output | Helper-owned VNET build jails, transient build-only `ASSUME_ALWAYS_YES=yes` with explicit overrides, bounded helper `build.run` stdout/stderr streams, CLI line assembly, cross-chunk `ENV` redaction, sanitisation, line/tail bounds, terminal/plain/rawjson/quiet rendering and scrollback-only `--keep-run-output`; unit/adapter-tested and E2E-verified |
| Phase 4 exit | Unit tests, adapter tests, the 100% per-package coverage gate, FreeBSD 14.5 E2E coverage and cross-builds are complete; clean-host `amd64`/`arm64` Phase 4 exit evidence is tracked by T039 (#590) in the [Phase 4 quickstart](specs/004-rootless-virtual-networking/quickstart.md) |

## 🧩 Current Structure

- `main.go` routes the internal source-probe child mode and otherwise calls
  `command.Execute`.
- `command/` defines the Cobra command tree, flags, argument validation,
  top-level shorthands, configuration initialisation and version output.
  Phase 1–4 command groups and shorthands are wired; registry `login`,
  `logout`, `push` and `search` and image `save`/`load` remain explicit
  placeholders. Mutating commands construct typed helper clients and observe
  paths query the helper where host data is required; root-only
  `helper setup`/`repair` and the hidden `helper serve` entry point use the
  local bootstrap, repair and service code.
- `internal/config/` resolves the strict nested YAML schema, `HARRY_*`
  overrides and defaults with legacy-key migration diagnostics;
  `internal/helper/` implements the framed protocol, root policy, kernel peer
  authentication, managed-root confinement, private state, ownership, leases,
  journals, redacted audit, server/client, bootstrap, service and repair, with
  the closed typed operations under `internal/helper/ops/`; `internal/vnet/`
  provides network records, validation and deterministic IPAM;
  `internal/lifecycle/` creates, starts, stops, lists, reconciles, records,
  executes commands in and removes jails and releases their network resources;
  `internal/jail/` defines domain types, VNET and capability configuration
  rendering, the jail adapter seam and the ephemeral build-jail runner;
  `internal/runner/` executes host commands with separate arguments;
  `internal/zfs/` and `internal/network/` carry dataset, `pf` anchor, redirect,
  NAT, bridge/epair and legacy loopback adapters; `internal/host/` adds the
  version policy, host setup and managed host blocks; `internal/image/`
  resolves, downloads, verifies and extracts base archives;
  `internal/jailfile/` holds build-file discovery, parsing, composition,
  profile and warning rules; `internal/format/` holds the shared table, JSON
  and Go-template formatter; `internal/limits/` validates and applies CPU,
  memory, swap and process limits through `rctl(8)` and `cpuset(1)`;
  `internal/observe/` implements logs, stats, events and host overview
  queries; `internal/volume/` implements ZFS-backed volume records, mounts and
  reference protection; `internal/jailimage/` implements commit, diff, export
  and safe import; `internal/build/` holds context/archive handling,
  copy/modifiers, canonical layer hashing, cache decisions, package bootstrap,
  layer publication/cleanup, live `RUN` stream assembly, redaction,
  sanitisation, rendering and the build engine; `internal/state/` and
  `internal/encode/` hold user-private JSON state, events and the dataset-name
  codec.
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
  built-image lifecycle and network RUN scenarios, exercises Phase 3
  lifecycle, observability, structured output, volumes and mounts, limits,
  jail-to-image, runtime directives, pruning and build-progress scenarios, and
  exercises Phase 4 rootless helper bootstrap, security, crash recovery,
  configuration migration, VNET networks and jails, `pf` publishing, package
  bootstrap, typed capabilities and live `RUN` output;
  injects pull, clone, start, exec, stop, destroy, working-clone, apply,
  snapshot, rename, publish, build-jail start/resolver/network, host-setup
  rollback, helper disconnect and interrupted-build failures with residue
  checks, reports the FreeBSD version and always tears the environment down.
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

The top-level CLI command validates configuration on startup, including
strict legacy rejection and user-private path checks. Normal commands load
operator-owned domain state from `paths.state` and write logs under
`paths.log`, route privileged host work through typed helper clients, and fail
closed when the `potter` socket, service or protocol version is unavailable or
the caller is unauthorised. Root-only `helper setup` installs or repairs the
service, policy and managed roots; root-only `helper repair` reconciles helper
records, leases, journals, network plumbing, anchors and datasets; normal
commands never start the helper or fall back to root. State writes remain
atomic with `state.lock`, and reconciliation handles crashed operations and
stale resources. See [DEVELOPMENT.md](./DEVELOPMENT.md) for validation and
platform limitations.

### 🧩 Current Component and Command Flow

The CLI keeps command handlers thin and sends privileged host operations over
the local helper boundary. The helper holds root policy and authoritative
ownership, lease, journal and audit state, while the operator process owns
user-private configuration, domain state, logs and credentials.

```mermaid
flowchart LR
  Operator[Unprivileged operator] --> CLI[harry CLI handlers]
  CLI --> CFG[Strict config and user-private state/logs]
  CLI --> CLIENT[Typed helper client and protocol]
  CLIENT -->|framed requests and bounded streams| SOCKET[Unix socket potter.sock]
  SOCKET --> SERVER[potter root helper service]
  SERVER --> AUTH[Kernel peer auth and root policy]
  SERVER --> OPS[Closed typed operations and ownership checks]
  OPS --> HelperState[(Helper ownership, networks, leases, journals and audit)]
  OPS --> RUN[CommandRunner]
  RUN --> TOOLS[Fixed host tools with separate arguments]
  OPS --> ZFS[ZFS datasets and snapshots]
  OPS --> JAIL[jail, jexec, jls and VNET]
  OPS --> NET[pf anchors, devfs and netif blocks]
```

## 🗺️ Implemented Architecture and Planned Extensions

The following describes the implemented Phase 1–4 design and how later phases
extend it. Requirements and acceptance criteria live in
[BRD.md](./BRD.md).

### 🧱 Layering

Commands stay thin. Each capability is implemented in a domain package behind
narrow interfaces; normal CLI code talks to helper clients while the root
`potter` service owns policy, authentication, confinement and host mutation:

- `Helper protocol and client`: framed request/response, stream/cancel frames,
  bounded reads, kernel peer identity at the server and fail-closed errors;
- `Helper service`: root policy, managed-root confinement, closed typed
  operation registry, helper-private ownership and address/port leases,
  journals, redaction and audit;
- `ZFSManager`, `JailManager` and `NetworkManager`: dataset, jail, VNET
  bridge/epair, `pf` anchor/redirect/NAT and legacy loopback adapters;
- `StateStore`: user-private jail, image, volume, build, port and event state;
- `CommandRunner`: executes fixed host tools with separate arguments and
  returns stdout, stderr and exit status.

Host adapters call `zfs`, `jail`, `jexec`, `jls`, `ifconfig`, `pfctl`, `devfs`,
`rctl`, `cpuset` and `pw` with fixed argument vectors, always through
`CommandRunner`. Business logic must not invoke host tools directly or accept
raw host commands from clients, so it remains deterministically testable and
confined by the helper policy.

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

`host-setup` through the helper owns the managed host configuration; no other
command edits `/etc/pf.conf`, `/etc/devfs.rules` or `/etc/rc.conf.d/netif`.
Root-only `harry helper setup` installs the root policy and service that allow
those managed writes. Each managed block is delimited by `# BEGIN harry` and
`# END harry` markers, preserves every unrelated line, and keeps one retained
`<path>.pre-harry` backup before the first change. A candidate file is written
atomically through `<path>.harry.tmp` and rolled back to the backup (or removed
when it did not exist) if validation or reload fails.

- **`/etc/pf.conf`:** the managed block inserts `nat-anchor "harry/*"`,
  `rdr-anchor "harry/*"` and `anchor "harry/*"` before the first filter rule so
  redirects, NAT and filter rules apply. A candidate file is checked with
  `pfctl -nf` before it replaces `/etc/pf.conf`, and `pfctl -f` reloads the
  active ruleset. Existing exact anchor lines outside the managed block are
  accepted only when all three are present; partial or duplicate anchor entries
  are refused.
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
  the exact replacement line instead of being overwritten. This retained
  loopback block supports migration diagnostics and the historical Phase 1–3
  path; new VNET jails use bridge/epair interfaces and `network.jail.cidr`
  seeds the default VNET network.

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
Active transactions are persisted in `builds.json` under the state lock.
Cache-miss `RUN` steps execute in an ephemeral helper-owned VNET build jail
attached to the external default `harry` network, with temporary resolver
injection and an ephemeral address lease. The build adds a transient
build-jail-only `ASSUME_ALWAYS_YES=yes` default unless the image environment
already sets it; explicit image `ENV` and command-level overrides win. The
jail, epair, lease, resolver and working dataset are removed before snapshots
or cleanup.

```mermaid
flowchart TD
  Plan[Plan Jailfile step] --> Hash[Hash parent, instruction and inputs]
  Hash --> Lookup{Immutable layer matches?}
  Lookup -- yes --> Reuse[Reuse cached layer]
  Lookup -- no --> Clone[Clone working dataset from parent]
  Clone --> Apply[Apply step or run VNET build jail]
  Apply --> Snapshot[Snapshot and publish layer]
  Snapshot --> Done[Record history and return result]
  Reuse --> Done
  Apply -- failure --> Cleanup[Destroy clone and release VNET resources]
  Cleanup --> Fail[Report bounded error]
```

### 📣 Live Build RUN Flow

After cache lookup, a cache-miss `RUN` step runs in the helper-owned VNET build
jail. The helper streams raw stdout and stderr chunks over typed `StreamFrame`
frames with per-channel sequence numbers and explicit EOF; it never persists
payload in state, events, journals, audit or logs. The CLI owns line assembly,
cross-chunk redaction of every non-empty image `ENV` value to `***`, ANSI and
control sanitisation, UTF-8 line bounds of 4096 bytes, eight-line terminal tail
bounds and progress rendering. `--progress auto` on a terminal and `tty` clear
successful output and retain bounded failed output; `plain` and non-terminal
`auto` stream sanitised lines; `rawjson` emits newline-delimited JSON `log`
records; `--quiet` takes precedence; `--keep-run-output` affects terminal
scrollback only. Cancellation, closed stdout, write errors or helper disconnect
cancel the helper run and clean the build jail, epair, lease, resolver and
working dataset while preserving prior tags and layers. See the
[build-output contract](specs/004-rootless-virtual-networking/contracts/build-output.md).

```mermaid
sequenceDiagram
  participant U as Build user
  participant CLI as harry build CLI
  participant H as potter helper
  participant BuildJail as VNET build jail
  U->>CLI: build --progress/--keep-run-output/--quiet
  CLI->>H: build.prepare and build.apply
  H->>BuildJail: start VNET jail with resolver, lease and transient bootstrap
  CLI->>H: build.run stream request
  loop stdout and stderr output
    BuildJail-->>H: command output chunks
    H-->>CLI: StreamFrame stdout/stderr seq/data/eof
    CLI->>CLI: assemble, redact ENV, sanitise and bound lines
    CLI-->>U: TTY tail, plain line, rawjson log or quiet result
  end
  H-->>CLI: exit status and stream EOF
  CLI->>H: build.publish and build.cleanup
  H->>BuildJail: remove jail, epair, lease, resolver and working clone
```

### 🌐 Virtual Networks and Legacy Migration

Phase 4 replaces the Phase 1 loopback alias with managed bridge/epair VNET
networks. A network has a ten-hex ID and unique name; its bridge is `harry`
plus the first eight ID characters, and each membership uses an `epair` pair
with `hv` plus eight membership characters and `a`/`b` sides. Networks use IPv4
subnets `/8` to `/30` with a gateway and optional `--ip-range`; deterministic
IPAM selects the lowest free usable address, static addresses must be owned and
unused, and duplicate names, overlapping routes, unsupported drivers, IPv6,
ingress/overlay options, links and custom IPAM options fail before mutation.
The default network `harry` is created on first VNET use from
`network.jail.cidr`, is external and cannot be removed or pruned.

Membership records live in helper-private `networks.json` and mirror into user
`jails.json` v3 endpoints. VNET jails render required `vnet.interface` entries;
runtime epairs attach on start, detach on stop, and update atomically with
rollback on connect/disconnect. Legacy v2 `loopback-alias` records remain
readable for inspect and removal only; start, restart, run and network
connect/disconnect reject them with a migration error naming the
[v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md) and legacy
state path. See the
[networking contract](specs/004-rootless-virtual-networking/contracts/networking.md).

```mermaid
flowchart LR
  subgraph Legacy[Legacy loopback-alias state]
    L1[Phase 1/2 jail] --> L2[Loopback alias address]
  end
  subgraph Current[Implemented Phase 4 VNET]
    V1[VNET jail] --> V2[epair pair]
    V2 --> V3[harry bridge subnet]
    V3 --> V4[Gateway and deterministic IPAM]
  end
  Legacy -.->|inspect or remove only, export and recreate explicitly| Current
```

### 🔌 VNET, NAT and pf Flows

External networks install outbound NAT and pass rules in `harry/net-<ID>`
using the helper policy published interface, and the helper ensures IPv4
forwarding when external networks exist. Internal networks install no outbound
rules and reject published ports on the primary network before mutation.
Per-jail redirects remain in `harry/<jailID>` using the primary membership
address and are removed by stop, remove or forced primary disconnect. Bridge,
epair, lease, anchor and endpoint changes roll back together on failure.

```mermaid
flowchart LR
  Client[Host or LAN client] -->|published port| Redirect[harry/jailID pf redirect]
  Redirect --> Addr[Jail primary address]
  subgraph VNET[VNET jail network stack]
    Addr --> Workload[Workload]
    JailSide[epair jail side] --> Addr
  end
  HostSide[epair host side] --- JailSide
  HostSide --> Bridge[harry bridge]
  Bridge --> Gateway[Gateway address]
  Bridge --> Rules[harry/net-ID NAT and pass]
  Rules --> NIC[Policy published interface]
  NIC --> External[External network]
  Bridge -.->|internal networks install no outbound rules| Blocked[Publishing rejected]
```

### 🧠 State, Ownership and Recovery

Operator domain state lives under `paths.state` (default `~/.harry/state`) as
`jails.json`, `images.json`, `volumes.json`, `builds.json`, `ports.json` and
append-only `events.jsonl`; logs live under `paths.log` (default
`~/.harry/logs`). Directories are `0700`, files are `0600`, writes replace
JSON atomically through a temporary file with `fsync` and rename, and an
exclusive `state.lock` serialises writers. The clean-break schema uses
`jails.json` v3 with VNET endpoints and optional sorted unique canonical
capabilities (`sysvshm`, `sysvsem`, `sysvmsg`), `images.json` v3,
`volumes.json` v1 and `builds.json`/`ports.json`/`events.jsonl` v1. Legacy
v1/v2 jail and image readers convert in memory and write back with a
`state.migrate` event; corrupt or newer versions and legacy root-owned or
`loopback-alias` state fail without overwrite. Event records carry an action,
subject, outcome and optional detail, but never ENV values, image contents or
secrets.

The helper keeps root-only authoritative state in `/var/db/potter`: owner UID
records in `ownership.json`, network and membership records in `networks.json`,
address and port leases in `leases.json`, per-operation journals in `journals/`
and rotated redacted `audit.jsonl` lines bounded to 4 KiB. Mutating operations
resolve ownership and leases under the state lock, write a journal with host
resource sentinels, take ordered per-resource locks, apply changes and roll
back in reverse order on failure. Startup and every mutation reconcile pending
journals, leases, interfaces/bridges, `pf` anchors, datasets/snapshots and
ownership; explicit root `helper repair` reconciles host drift and can perform
audited ownership transfers. Read-only observe paths filter by owner and report
explicit unavailable states rather than empty success.

```mermaid
flowchart TD
  Start[Command operation] --> Config[Validate strict config and private paths]
  Config --> UserState[Load and validate user-private state]
  UserState --> Schema{Supported schema?}
  Schema -- no --> Refuse[Refuse without overwriting]
  Schema -- yes --> Reconcile[Helper reconciles journals, leases and host facts]
  Reconcile --> Repair[Roll back or correct stale and partial resources]
  Repair --> Write[Atomic user/helper writes and redacted events]
  Write --> Run[Apply requested operation or fail closed]
```

Dataset destruction unmounts `devfs` and `nullfs` first and then retries with
bounded backoff to tolerate `dataset is busy`. Teardown releases VNET
endpoints, epairs, address and port leases and the jail's `pf` rules.

### ⚙️ Configuration and Migration

`~/.harry/config.yaml` or `--config PATH` is a strict nested kebab-case
mapping with `paths`, `zfs`, `network`, `stop` and `images` sections; settings
resolve as command-line flag, `HARRY_*` environment variable, configuration
file and built-in default where exposed. Strict validation rejects unknown or
duplicate keys, non-string values and legacy v0.2.0 names (`data_dir`,
`log_dir`, `zfs.enabled`, `zfs.pool`, `stop.signal`, `stop.timeout_seconds`,
`templates.*`, `network.loopback_*` and `network.external_interface`) with the
replacement and a pointer to the
[v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md). Paths must
be absolute after `~` expansion, avoid parent and control components and be
operator-owned `0700` directories when present; `zfs.dataset` and
`network.published-interface` must stay within root helper policy managed
roots; `network.jail.cidr` seeds the default VNET network; `stop.timeout` is
a positive Go duration; `images.mirror` is an HTTPS URL without userinfo.
Legacy `/var/db/harry` and `/var/log/harry` paths and root-owned state are not
converted silently. Root helper policy `/usr/local/etc/harry/potter.yaml`
(`0600`) separately controls socket and state paths, allowed users and groups,
managed roots, published interfaces and `policy.allowed_capabilities`; user
configuration cannot widen it. See the
[configuration contract](specs/004-rootless-virtual-networking/contracts/configuration.md).

```mermaid
flowchart TD
  Start[CLI startup] --> Load[Read config file and HARRY_* environment]
  Load --> Strict{Strict schema and legacy scan}
  Strict -- unknown or legacy --> Reject[Reject with replacement and migration guide]
  Strict -- valid --> Defaults[Apply defaults and environment overrides]
  Defaults --> Validate{Paths, dataset, CIDR, timeout and mirror valid?}
  Validate -- no --> Reject
  Validate -- yes --> Policy[Check managed roots against root helper policy]
  Policy -- outside policy --> Reject
  Policy -- allowed --> Ready[Use private user paths and helper operations]
```

### 🖥️ Execution Model

`harry` is a single binary with two operational modes. Normal operator
commands run unprivileged in group `harry` and communicate with the narrow
root-owned `potter` helper over `/var/run/harry/potter.sock`; `harry helper
setup` and `harry helper repair` run only as root, and hidden `harry helper
serve` runs in the foreground as a root service started by
`/usr/local/etc/rc.d/potter` via base FreeBSD `/usr/sbin/daemon`. `potter` is
the only persistent `harry` background process: it is a narrow local privilege
helper, not a general-purpose container daemon, scheduler, remote HTTP/gRPC
API, background observability collector or log daemon. Observability (`logs`,
`stats`, `events`, `system df`, `system info`) is synchronous through helper
queries and user logs.

The helper authenticates every connection using kernel peer credentials,
allows only root policy-approved users and groups, validates closed typed
operations against managed roots and confines tree and source access. Normal
mutating commands fail closed when the helper is stopped, missing,
incompatible or unauthorised; they never use `sudo`/`doas`, setuid/setgid
wrappers, automatic service start or direct root fallback. Configuration and
command errors pass through a redaction boundary that removes URL userinfo,
secret query values, credentials and secret-like key/value pairs before
printing; helper audit and events are bounded and redacted. Root repair is
explicit, audited and never triggered automatically by normal commands.

### 🔐 Implemented Phase 4 Privilege Separation and State Ownership

Phase 4 implements the privilege boundary from BRD FR-23 and FR-25. The
unprivileged CLI owns only user-private configuration, domain state, logs and
credentials; root helper policy, managed roots, ownership, networks, leases,
journals and audit are root-only under `/usr/local/etc/harry` and
`/var/db/potter`. `harry helper setup` is idempotent and creates or repairs the
group, policy, state and runtime directories, rc.d service, enablement and
managed dataset roots; `harry helper repair` reconciles host drift and
explicit audited ownership transfers. Every mutating helper operation
authorises the kernel peer UID as owner, uses closed typed operations and
journals and rolls back host changes. Helper startup removes only a verified
stale socket, drains on `SIGTERM`/`SIGINT` and unlinks its own socket; normal
commands never start it. No setuid or setgid helper or per-command elevation
path exists; the constitution's narrow-helper exception permits only this
`potter` service. See the
[helper contract](specs/004-rootless-virtual-networking/contracts/helper.md).

```mermaid
flowchart LR
  Operator[Unprivileged operator] --> CLI[harry CLI]
  CLI -->|user-private config, state, logs| UserPaths[(paths.state and paths.log)]
  CLI -->|typed framed requests over Unix socket| Helper[potter root helper service]
  RootAdmin[Root administrator] -->|helper setup and repair| Helper
  Helper --> Policy[potter.yaml policy and managed roots]
  Helper --> HelperState[(ownership, networks, leases, journals and audit)]
  Helper --> ZFS[ZFS datasets and layers]
  Helper --> Jails[jail, jexec, VNET epair/bridge]
  Helper --> PF[pf anchors, devfs and netif blocks]
```

```mermaid
flowchart TB
  subgraph UserPaths[User-private paths 0700 and 0600]
    Config[~/.harry/config.yaml]
    State[paths.state default ~/.harry/state]
    Logs[paths.log default ~/.harry/logs]
    Creds[User credentials]
  end
  subgraph HelperPaths[Helper-private paths root only]
    Policy[potter.yaml 0600 root-owned]
    Owners[Owner UID and resource ownership]
    Networks[Network and membership records]
    Leases[Address and port leases]
    Journal[Operation journals and recovery]
    Audit[Redacted rotated audit log]
  end
  CLI[Unprivileged CLI] --> UserPaths
  CLI -->|typed request with kernel peer identity| Service[potter helper service]
  Service --> Policy
  Service --> HelperPaths
  Service --> Host[ZFS, jails, VNET, pf and devfs]
```

### 🧩 Typed Capability Policy and Render Flow

Phase 4 exposes only canonical lowercase granular System V IPC capabilities:
`sysvshm`, `sysvsem` and `sysvmsg`. The CLI alias `sysvipc` expands to all
three before validation and persistence and is never stored, rendered or sent
to the helper as a capability value. `--cap-add` and `--cap-drop` are accepted
only by `run` and `create` and their grouped and shorthand forms; tokens are
repeatable, comma-separated and whitespace-trimmed, duplicates are idempotent,
drop wins over add, and invalid, blank, mixed-case, wildcard, `inherit`,
`disable`, `allow.sysvipc`, raw `allow.*` or Linux names fail before mutation.
Capabilities are immutable after creation; `start` and `restart` validate and
reapply the persisted sorted canonical array. `jails.json` v3 stores the
optional sorted unique `capabilities` array, and JSON and template inspection
expose it deterministically with an empty array when disabled.

Root policy `policy.allowed_capabilities` defaults to all three canonical
capabilities; an empty list denies all, and aliases, duplicates or unknown
values fail policy loading at helper startup. The typed `jail.start` operation
maps malformed or non-canonical input to `invalid_argument` and policy denial
to `unauthorized` before host mutation, renders only private `"new"` namespace
parameters itself, and audits canonical capability names and outcome without
raw parameters or secrets. Private namespaces isolate each jail from host and
other-jail System V IPC keys while host administrators can still observe
kernel IPC resource use. See the
[capabilities contract](specs/004-rootless-virtual-networking/contracts/capabilities.md).

```mermaid
flowchart LR
  Flags[run or create capability flags] --> Resolve[Trim, split CSV, expand sysvipc, drop wins]
  Resolve -- invalid --> Reject[Reject before mutation]
  Resolve -- valid --> State[(jails.json v3 sorted capabilities)]
  State --> Start[start or restart typed jail.start]
  Start --> Policy{Root policy allowed_capabilities?}
  Policy -- no --> Deny[unauthorized before host mutation]
  Policy -- yes --> Render[Helper renders canonical new namespaces and config]
  Render --> Audit[Audit canonical names and outcome]
  Render --> Jail[VNET FreeBSD jail]
```

### 📦 Build and OCI Boundaries

Phase 4 builds and images remain ZFS-native. A build consumes a local
`Jailfile` context, records immutable layer snapshots under `<dataset>/layers`
and writes the built image record to user-private `images.json`; cache hits
start no build jail. Cache-miss `RUN` steps use the helper VNET build jail,
transient package bootstrap default and streamed output described above, but
`RUN` output is never written into image metadata, history, cache or state.
`harry pull` materialises official FreeBSD base archives into image datasets;
registry pulls and pushes, `image save`/`load` and remote import remain Phase 5
placeholders and fail explicitly before mutation. Phase 5 adds an OCI external
representation (manifests, configs, layers and multi-platform indexes in OCI
Image Layout archives) and registry transport without replacing the internal
ZFS model. The diagram separates the implemented Phase 4 boundary from planned
Phase 5 distribution.

```mermaid
flowchart LR
  subgraph Phase4[Implemented Phase 4 ZFS-native boundary]
    Base[Official FreeBSD base archive] --> Pull[harry pull]
    Pull --> ZFS[(ZFS images and layer snapshots)]
    Context[Build context and Jailfile] --> Build[Helper-backed VNET build jail]
    Build -->|live RUN stream to CLI only| Output[Progress and terminal only]
    Build --> ZFS
    ZFS --> Jail[VNET jail clone]
  end
  subgraph Phase5[Planned Phase 5 OCI distribution boundary]
    ZFS --> Export[Export OCI layers and manifest]
    Export --> Layout[OCI Image Layout archive]
    Layout --> Save[harry image save]
    Layout --> Push[harry image push]
    Push --> Registry[OCI Distribution-compatible registry]
    Layout --> Load[harry image load]
    Registry --> RemotePull[harry image pull]
    Load --> Import[Import into ZFS image records]
    RemotePull --> Import
    Import --> ZFS
  end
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

Phase 4 extends these checks with helper protocol, peer-authentication, policy,
confinement, state, journal, recovery and redaction tests; private-path and
migration checks; deterministic SysV IPC capability fixtures; and FreeBSD 14.5
E2E scenarios for rootless workflows, helper security and recovery, VNET
networks and jails, `pf` publishing, package bootstrap and live `RUN` output.
Clean-host `amd64`/`arm64` Phase 4 exit evidence remains tracked by T039
(#590) in the
[Phase 4 quickstart](specs/004-rootless-virtual-networking/quickstart.md).

Machine-readable output (`zfs -H -p`, `jls --libxo json`) is preferred to keep
fixtures stable; `pfctl` text output is the most fragile and is reviewed when
the pinned FreeBSD release changes.

## 🔭 Open Decisions

The Phase 1 decisions, including the kernel-versus-userland check and the
dataset-name encoding, are resolved in
[specs/001-mvp-core/spec.md](./specs/001-mvp-core/spec.md); Phase 2 decisions
are resolved in [specs/002-declarative-builds/spec.md](./specs/002-declarative-builds/spec.md);
Phase 3 decisions OD-26 to OD-35 and its contracts are recorded in
[specs/003-operational-parity](./specs/003-operational-parity/); Phase 4
decisions OD-36 to OD-44 and its contracts are recorded in
[specs/004-rootless-virtual-networking](./specs/004-rootless-virtual-networking/).
Later phases settle their own decisions in their specifications rather than
assuming them here.

## 📚 Further Reading

- [BRD.md](./BRD.md) — phased requirements baseline and acceptance criteria.
- [README.md](./README.md) — intended interface and roadmap.
- [DEVELOPMENT.md](./DEVELOPMENT.md) — setup, checks and spec-driven workflow.
- [SECURITY.md](./SECURITY.md) — privilege, isolation and reporting policy.
- [Phase 4 specification and contracts](specs/004-rootless-virtual-networking/spec.md)
  — helper, configuration, VNET, capability and live build-output contracts.
- [v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md) — Phase 4
  clean-break configuration, private paths and VNET migration steps.
- [Docker compatibility reference](docs/docker-compatibility.md) — verified
  feature status and evidence scope.

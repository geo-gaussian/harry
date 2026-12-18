# 📋 Feature Specification: Phase 1 — MVP Core

**Feature Branch:** `hp-003/phase-1-spec`

**Created:** 7 December 2026

**Status:** Phase 1 core as built and phase exit recorded (#43)

**Input:** HP-003 (#2); Phase 1 of [BRD.md](../../BRD.md)

## 🎯 Overview

Phase 1 is the first end-to-end product slice: prepare a FreeBSD host, obtain
an official FreeBSD base image, run a jail from it, inspect and enter that jail,
publish a port, then stop and remove it without leaving residue. It establishes
the identity, state and adapter model that every later phase extends.

This specification defines required behaviour and acceptance criteria. Interface
signatures, the state schema and the dataset-name escaping scheme are settled in
the plan that follows this review. Decisions that are not yet safe to fix are
listed under **❓ Decisions** rather than assumed.

### 📐 Scope Boundary

**In scope** — BRD FR-01 to FR-10:

- `host-setup` host preparation;
- `pull` of official FreeBSD base images;
- `run`, `ps`, `exec`, `stop` and `rm`;
- dual runtime modes (`entry-point`/`ep` and
  `run-control`/`rc`/`run-commands`);
- `pf` port mapping inside the `harry-potter` anchor;
- `images` and `rmi`;
- durable JSON state, image identity and reconciliation.

**Out of scope for Phase 1** — deferred by [BRD.md](../../BRD.md):

- `Jailfile` parsing, `build` and layer caching (Phase 2);
- volumes, resource limits, logs, statistics, events, structured output,
  `start`, `restart`, `rename`, `pause`, `kill`, `commit`, `diff`, `export` and
  `import` (Phase 3);
- VNET jails and virtual networks (Phase 4);
- registry `push`/`login` and image `save`/`load` (Phase 5);
- OCI images, Linuxulator, a daemon or a GUI.

### 📖 Terminology

- **Jail** — the canonical noun for the runtime object created from an image
  and the FreeBSD isolation mechanism itself. It is also the domain package
  name, `internal/jail`.
- **Pot** — an informal synonym for a jail; the CLI exposes it as the `pot`
  and `p` aliases.
- **Container** — the Docker-compatible synonym for a jail. It stays in CLI
  aliases (`container`, `c`) and Docker-parity statements.

The specification uses *jail* as the default noun and *container* only where
the Docker comparison is the point. The configured dataset root is
`zroot/azkaban`, with `potions/` and `jails/<jail-id>` beneath it, so the
layout does not repeat the `jails` noun.

Cross-cutting FreeBSD, ZFS, firewall and Go vocabulary — such as *dataset*,
*anchor* and *cgo* — is defined in [GLOSSARY.md](../../GLOSSARY.md); this
section records only the naming contract.

## 🎭 User Scenarios and Testing

### 👤 User Story 1 — Prepare a host safely (Priority: P1)

An operator installs harry-potter on a fresh FreeBSD host and runs
`hp host-setup`.
The command reports the datasets, loopback address and `pf` anchor it intends to
use, verifies prerequisites, and creates only what is missing. Re-running it
changes nothing.

**Why this priority**: every other command depends on the dataset root, address
pool and `pf` anchor being valid.

**Independent Test**: on a clean host, run `host-setup`, capture `zfs list`,
`ifconfig` and `pfctl -sA`, then run `host-setup` again and confirm the second
run reports no changes and exits 0.

**Acceptance Scenarios**:

1. **Given** a host without the dataset hierarchy, **When** the operator runs
   `hp host-setup`, **Then** the `potions` and `jails` datasets exist under the
   configured root and the command exits 0.
2. **Given** an initialised host, **When** the operator runs `hp host-setup`
   again, **Then** no ZFS, interface or firewall change is made and the command
   exits 0.
3. **Given** `pf` is disabled or the anchor is not included, **When** the
   operator runs `hp host-setup`, **Then** the command explains how to include
   the anchor, makes no firewall change and exits non-zero.
4. **Given** the configured address block overlaps an existing interface
   route, **When** the operator runs `hp host-setup`, **Then** the command
   refuses with an actionable error and changes nothing.
5. **Given** `--dry-run`, **When** the operator runs `hp host-setup --dry-run`,
   **Then** every intended change is reported and the host is not modified.

---

### 👤 User Story 2 — Pull a base image and run a detached jail (Priority: P1)

An operator pulls an official FreeBSD release and starts a background jail from
it. The command returns a jail identifier once the jail is running and
recorded in state.

**Why this priority**: this is the smallest journey that delivers the product's
core value.

**Independent Test**: run `hp pull freebsd:<release>`, then
`hp run -d --name demo freebsd:<release> /bin/sh -c 'sleep 60'`, and confirm the
jail appears in `jls` and in `hp ps`.

**Acceptance Scenarios**:

1. **Given** a supported release and a reachable mirror, **When** the operator
   runs `hp pull freebsd:<release>`, **Then** an image is registered with
   `repository:tag`, digest, source, size and architecture, and a read-only
   `@base` snapshot exists.
2. **Given** a pulled image, **When** the operator runs `hp run -d`, **Then** a
   writable clone exists, the jail is running, and state records the jail
   identity, dataset, address and runtime mode.
3. **Given** a missing image, **When** the operator runs `hp run`, **Then** the
   command fails with a message naming the `pull` command and creates no
   dataset, jail or state record.
4. **Given** a checksum mismatch during `pull`, **When** the command fails,
   **Then** no image is registered and no partial image dataset remains.
5. **Given** a jail name that is already in use, **When** the operator
   runs `hp run --name`, **Then** the command fails before creating any
   resource.

---

### 👤 User Story 3 — Inspect and enter a running jail (Priority: P1)

An operator lists jails, checks which address and ports each uses, and runs
a command inside one without opening a separate shell session.

**Why this priority**: without inspection, a running jail cannot be operated or
debugged.

**Independent Test**: run two jails, one running and one stopped, and
compare `hp ps` with `hp ps -a`; run `hp exec` with a command that exits 7 and
confirm the CLI exits 7.

**Acceptance Scenarios**:

1. **Given** a running jail, **When** the operator runs `hp ps`, **Then**
   the output shows identifier, name, image, IP address, published ports and
   status.
2. **Given** a stopped jail, **When** the operator runs `hp ps`, **Then**
   it is omitted; when the operator runs `hp ps -a`, **Then** it is shown with
   a stopped status.
3. **Given** a running jail, **When** the operator runs
   `hp exec <jail> sh -c 'exit 7'`, **Then** stdout and stderr are
   forwarded and the CLI exits 7.
4. **Given** a stopped or absent jail, **When** the operator runs
   `hp exec`, **Then** the command fails with a clear error and does not start a
   jail.

---

### 👤 User Story 4 — Stop and remove without residue (Priority: P1)

An operator stops a jail and removes it. The dataset, address, port allocation
and `pf` rules are released, and a second `rm` reports that the jail no
longer exists without corrupting state.

**Why this priority**: clean teardown is the host-safety guarantee the product
is judged on.

**Independent Test**: run a jail with a published port, call `stop`, then
`rm`, and verify with `jls`, `zfs list`, `ifconfig` and
`pfctl -a harry-potter -sr` that nothing remains.

**Acceptance Scenarios**:

1. **Given** a running jail, **When** the operator runs `hp stop`, **Then**
   the jail stops within the configured timeout, its `pf` rules are removed, its
   dataset remains and state reports stopped.
2. **Given** a stopped jail, **When** the operator runs `hp rm`, **Then**
   the dataset is destroyed, the address and ports are released, `pf` rules are
   absent and the state record is purged.
3. **Given** a running jail, **When** the operator runs `hp rm`, **Then**
   the command refuses and names `stop`, without changing any resource.
4. **Given** a partially created jail left by a failed `run`, **When** the
   operator runs `hp rm`, **Then** any existing dataset, jail, address and rules
   are removed and the state record is purged.
5. **Given** an already removed jail, **When** the operator runs `hp rm`
   again, **Then** the command reports that it was not found, exits non-zero
   and leaves state unchanged.

---

### 👤 User Story 5 — Publish a service port (Priority: P2)

An operator starts a jail running an HTTP service and publishes port 80 from
the jail on host port 8080. The service is reachable on the host port, and the
mapping disappears when the jail stops.

**Why this priority**: a jail with no reachable service is of limited
operational use, but the core lifecycle must exist first.

**Independent Test**: run a jail with `-p 8080:80`, fetch
`http://127.0.0.1:8080/`, stop the jail, and confirm the connection is
refused.

**Acceptance Scenarios**:

1. **Given** a free host port, **When** the operator runs
   `hp run -d -p 8080:80 <image>`, **Then** the service is reachable on the host
   port within 5 seconds of the command returning.
2. **Given** a running jail with a published port, **When** the operator
   runs `hp stop` or `hp rm`, **Then** the mapping is removed and the port is no
   longer reachable.
3. **Given** a host port already allocated to another jail, **When** the
   operator runs `hp run -p` with the same host port, **Then** the command fails
   before creating any resource.
4. **Given** a published port, **When** the active ruleset is inspected,
   **Then** the rule appears only under the `harry-potter` anchor and the main
   ruleset is unchanged.

---

### 👤 User Story 6 — Use the runtime mode that fits the workload (Priority: P2)

An operator runs a one-shot command or a full service host. The chosen mode is
recorded, and the jail's state reflects how the process ended.

**Why this priority**: the dual execution model is a stated product objective,
but either mode alone still delivers a usable jail.

**Independent Test**: run a jail in `entry-point` mode with
`/bin/sh -c 'exit 3'` and confirm the recorded exit code is 3; run one in
`run-control` mode and confirm `/etc/rc` starts services and `stop` shuts them
down.

**Acceptance Scenarios**:

1. **Given** `--runtime entry-point`, **When** the foreground process exits 3,
   **Then** the jail stops, state records exit code 3 and `hp ps -a` shows an
   exited status.
2. **Given** `--runtime run-control`, **When** the jail starts, **Then**
   `/etc/rc` boots the image's services and the jail remains running.
3. **Given** a jail in `run-control` mode, **When** the operator runs
   `hp stop`, **Then** services receive a clean shutdown before the jail is
   killed.
4. **Given** any jail, **When** its state is inspected, **Then** the
   runtime mode and network mode are present.

---

### 👤 User Story 7 — Manage local images (Priority: P2)

An operator lists the images available on the host and removes one that is no
longer needed.

**Why this priority**: image hygiene matters on a long-lived host, but the core
lifecycle can work with a single image.

**Independent Test**: pull one image, confirm `hp images` shows it, `rmi` it,
and confirm both the dataset and the snapshot are gone.

**Acceptance Scenarios**:

1. **Given** a pulled image, **When** the operator runs `hp images`, **Then**
   the identity, digest, size and age are shown.
2. **Given** an image with no jails, **When** the operator runs `hp rmi`,
   **Then** the image dataset and its snapshots are destroyed.
3. **Given** an image referenced by any jail, **When** the operator runs
   `hp rmi`, **Then** the command refuses and names the referencing jails.

---

### 👤 User Story 8 — Trust state after a restart or crash (Priority: P2)

An operator reboots the host or a CLI invocation is interrupted. The next
command reports the real state of the host instead of stale records.

**Why this priority**: durable state without reconciliation lies, which is worse
than losing the history.

**Independent Test**: start a jail, remove it behind the CLI's back
with `jail -r`, then run `hp ps` and confirm the jail is not reported as
running.

**Acceptance Scenarios**:

1. **Given** a jail running when the CLI exits, **When** a new CLI
   invocation runs `hp ps`, **Then** the jail is still reported running.
2. **Given** a jail removed outside the CLI, **When** the operator runs
   `hp ps -a`, **Then** the jail is reported stopped or in error, never
   running.
3. **Given** a record left in a creating state by a crash, **When** the
   operator runs `hp ps -a`, **Then** the record is reported as partial and
   `hp rm` can clean it up.
4. **Given** a corrupt state file, **When** any command reads it, **Then** the
   command fails with the file path and does not overwrite the file.

---

### ⚠️ Edge Cases

- The host runs out of disk space during clone or extraction.
- Two jails request the same name, address or host port simultaneously.
- The address pool is exhausted or the requested address is outside the
  configured subnet.
- The `pf` anchor is reloaded externally and jail rules disappear while
  jails keep running.
- The host reboots while jails are recorded as running.
- The image's FreeBSD userland is newer than the host kernel.
- The installed kernel and userland are on different FreeBSD releases, or a
  new kernel is installed but not yet running.
- An image identity encodes to a component that exceeds the dataset-path
  budget.
- `pull` is interrupted between download, extraction and snapshot creation.
- The published checksum is missing from the mirror.
- A jail is removed while `stop` is waiting for its timeout.
- Two CLI processes mutate state at the same time.
- A `base.txz` entry attempts to escape the target dataset through an absolute
  path or `..`.
- The configured data directory is not writable, or another user can read it.

## 📋 Requirements

### ⚙️ Functional Requirements

#### 🖥️ Host Initialisation

- **FR-001**: `host-setup` MUST resolve settings in the order command-line flag,
  environment variable, configuration file, built-in default.
- **FR-002**: `host-setup` MUST validate, before any mutation, that the process
  runs as root, ZFS is available, the data directory is writable, `pf` is
  enabled and the `harry-potter` anchor is included, and that the running
  kernel and installed userland are a supported FreeBSD release on a supported
  architecture.
- **FR-003**: `host-setup` MUST create the `potions` and `jails` datasets
  beneath the configured dataset root and MUST leave existing datasets and
  their properties untouched.
- **FR-004**: `host-setup` MUST create or verify a dedicated loopback interface
  carrying the configured address block, with defaults of `lo1` and
  `10.0.0.0/24`, and MUST persist it across a reboot without re-running
  `host-setup`; it MUST NOT attach jails to the host's LAN interface.
- **FR-005**: `host-setup` MUST refuse a configured address block that overlaps
  an existing interface route, naming the conflicting route and making no
  change.
- **FR-006**: `host-setup` MUST NOT edit `/etc/pf.conf`. When the anchor is
  missing it MUST print the exact lines to add, make no firewall change and
  exit non-zero. **Phase 2 supersession:** FR-098 in the
  [Phase 2 specification](../002-declarative-builds/spec.md) and #177 permit
  only `host-setup` to manage delimited `harry-potter` blocks in
  `/etc/pf.conf` and `/etc/devfs.rules` with backups, validation, rollback and
  confirmation; every other command keeps this prohibition.
- **FR-007**: `host-setup` MUST support `--dry-run`, reporting every intended
  change without applying it.
- **FR-008**: `host-setup` MUST be idempotent: a second run on an initialised
  host reports no changes and exits 0.
- **FR-009**: `host-setup` MUST refuse a dataset root equal to a pool root or
  containing unrelated child datasets, unless the operator passes `--force`;
  forcing MUST print a warning naming the affected datasets.

#### 🖼️ Base Images

- **FR-010**: `pull` MUST accept `freebsd:<release>`, map it to the configured
  official mirror and the host architecture, and reject unsupported
  `repository`, release or architecture values with an actionable error.
- **FR-011**: `pull` MUST download `base.txz` over HTTPS with a bounded retry
  policy, a timeout and resume where the server supports it.
- **FR-012**: `pull` MUST verify the archive's SHA256 against the published
  checksum before extraction. A missing checksum or a mismatch MUST abort the
  command.
- **FR-013**: `pull` MUST extract `base.txz` into a dedicated dataset, exclude
  `devfs` entries, and preserve ownership, permissions, flags, hard links and
  symbolic links.
- **FR-014**: Extraction MUST reject absolute paths, `..` traversal and entries
  that would escape the dataset root.
- **FR-015**: On any failure after the dataset is created, `pull` MUST remove
  the partial dataset and temporary files, and MUST NOT register an image.
- **FR-016**: On success, `pull` MUST create a read-only `@base` snapshot and
  register an image with `repository:tag`, digest, source URL, checksum, size,
  architecture, release and creation time.
- **FR-017**: Re-pulling the same identity with the same digest MUST be
  idempotent. A different digest for an existing tag MUST be rejected while any
  jail references that image.
- **FR-018**: `run` MUST refuse an image whose userland major version exceeds
  the host kernel major version, using a comparison mechanism verified on
  14.5-RELEASE.

#### 📦 Jail Lifecycle

- **FR-019**: `run` MUST require a locally registered image and MUST name the
  `pull` command when it is absent.
- **FR-020**: `run` MUST create a writable clone of the image's `@base`
  snapshot at `<dataset-root>/jails/<jail-id>`.
- **FR-021**: `run` MUST allocate an address from the configured pool, using
  `--ip` when supplied. A requested address outside the subnet, already
  allocated, or an exhausted pool MUST fail before cloning.
- **FR-022**: `run` MUST allocate every requested host port before cloning and
  MUST fail if any is already allocated.
- **FR-023**: `run` MUST generate jail parameters for hostname, path,
  `ip4.addr`, `allow.*`, `devfs` ruleset and the start command for the selected
  runtime mode, passing each value as a separate argument.
- **FR-024**: `run -d` MUST return only after the jail is running and the
  jail record is persisted, printing the jail identifier.
- **FR-025**: `run` without `-d` MUST attach standard input, output and error;
  `-i` and `-t` MUST keep standard input open and allocate a pseudo-terminal.
- **FR-026**: `run --rm` MUST remove the jail automatically when it exits,
  including when the process exits non-zero.
- **FR-027**: A failure after cloning MUST roll back the clone, address and port
  allocations, and MUST NOT leave a record in a running state.
- **FR-028**: `ps` MUST list running jails with identifier, name, image, IP
  address, published ports and status. `ps -a` MUST include stopped and failed
  jails.
- **FR-029**: `ps` MUST derive status from the host reconciled with state, never
  from persisted state alone.
- **FR-030**: `exec` MUST run the command through `jexec(8)`, forward standard
  input, output and error, and propagate the command's exit code.
- **FR-031**: `exec` MUST fail without starting a jail when the target is
  stopped, absent or ambiguous.
- **FR-032**: `stop` MUST send the configured stop signal (`SIGTERM` by
  default), wait for the configured timeout (10 seconds by default), then kill
  the jail if it is still running.
- **FR-033**: `stop` MUST update state to stopped only after the host confirms
  the jail is gone, and MUST be idempotent for an already stopped jail.
- **FR-034**: `rm` MUST refuse a running jail and name `stop`, unless the
  jail record is already partial or failed.
- **FR-035**: `rm` MUST unmount `devfs` and any `nullfs` mounts, destroy the
  clone with bounded retries, release the address and ports, remove the
  jail's `pf` rules and purge the state record.
- **FR-036**: `rm` MUST accept a name or identifier; an ambiguous reference MUST
  fail without guessing.
- **FR-037**: Commands accepting several jails MUST attempt each one,
  report every failure and exit non-zero if any failed.

#### 🔁 Runtime Modes

- **FR-038**: Every jail record MUST include the runtime mode
  (`entry-point` or `run-control`) and the network mode (`loopback-alias` in
  Phase 1).
- **FR-039**: `entry-point` mode MUST run a single foreground process; when it
  exits, the jail MUST stop and the exit code MUST be recorded.
- **FR-040**: `run-control` mode MUST boot `/etc/rc`; `stop` MUST give services
  a clean shutdown before escalating to a kill.
- **FR-041**: The default runtime mode MUST be `entry-point`; `run-control` is
  selected explicitly on the command line. The flag accepts `ep` and
  `entry-point` as synonyms for `entry-point`, and `rc`, `run-control` and
  `run-commands` as synonyms for `run-control`.

#### 🌐 Port Mapping

- **FR-042**: `run -p` MUST accept
  `[host_ip:]host_port:jail_port[/protocol]`, where protocol is `tcp` or
  `udp` and defaults to `tcp`; the flag MUST be repeatable.
- **FR-043**: Port rules MUST be loaded only inside the `harry-potter` anchor
  through `NetworkManager`; no command may run `pfctl -f`, `pfctl -F`, or edit
  `/etc/pf.conf`.
- **FR-044**: A published port MUST be reachable on the host and through the
  configured external interface, and the mapping MUST be verified in E2E.
- **FR-045**: `stop` and `rm` MUST remove the jail's rules, and
  reconciliation MUST prune rules for jails that no longer exist.
- **FR-046**: Two jails MUST NOT hold the same host address and port for
  the same protocol.

#### 🗄️ Image Listing and Removal

- **FR-047**: `images` MUST list identity, short digest, size and age for every
  registered image.
- **FR-048**: `rmi` MUST destroy an unreferenced image dataset and all of its
  snapshots.
- **FR-049**: `rmi` MUST refuse an image referenced by any jail, naming the
  referencing jails, and MUST report an unknown image as an error.

#### 🧠 State, Identity and Reconciliation

- **FR-050**: State MUST be stored as JSON under the configured data directory,
  as `jails.json`, `images.json`, `ports.json` and an append-only
  `events.jsonl`, with file mode `0600`, directory mode `0700`, and atomic
  replacement through a temporary file, `fsync`, rename and a directory
  `fsync`. `events.jsonl` is appended to and `fsync`ed without being rewritten.
- **FR-051**: Every state file MUST carry `schema_version: 1` at its root. A
  newer version MUST cause a refusal with an upgrade message; a corrupt file
  MUST cause a failure naming the path without being overwritten.
- **FR-052**: State MUST record jails, images, address allocations, port
  allocations and an append-only event log with timestamp, action, subject and
  outcome.
- **FR-053**: Images MUST be identified by `repository:tag` plus digest and
  source. The dataset name MUST be derived from that identity and MUST NOT be
  the primary key. Each image record and its dataset MUST record the encoding
  version used to derive the name.
- **FR-054**: The dataset-name encoding MUST be reversible and collision-free
  for supported repository, tag and digest values, MUST be covered by
  round-trip tests, and MUST reject an encoded component that is empty, `.` or
  `..`, or longer than the configured budget before creating a dataset.
- **FR-055**: Every command that reads state MUST reconcile it with `jls` and
  `zfs list` before reporting or acting.
- **FR-056**: Reconciliation MUST mark a jail whose jail process and dataset
  are both absent as stopped or error, MUST never report it as running, and MUST
  report partially created records.
- **FR-057**: Reconciliation MUST record corrections in the event log rather
  than deleting records silently.
- **FR-058**: Commands that mutate state MUST hold an exclusive lock; a
  concurrent invocation MUST fail with a clear message rather than interleave
  writes.
- **FR-059**: Addresses and host ports MUST be released only after the resource
  that held them is gone, and MUST NOT be reallocated while still recorded as
  allocated.

#### 🛡️ Cross-Cutting Safety

- **FR-060**: Every host command MUST execute through the `CommandRunner` seam
  with separate arguments. No business logic may invoke `os/exec`, a shell or a
  command string assembled by interpolation.
- **FR-061**: Every mutating command MUST fail early with an actionable message
  when the process is not privileged.
- **FR-062**: Output, event log and errors MUST NOT contain environment
  variable values, image contents or host-specific secrets.
- **FR-063**: The binary MUST run on a base FreeBSD installation with no
  interpreted runtime and MUST cross-compile for `freebsd/amd64` and
  `freebsd/arm64`.
- **FR-064**: Every package, including adapters, MUST reach 100% statement
  coverage, excluding only `main.go`, generated code and the `osExecRunner`
  wrapper.
- **FR-065**: Adapter tests MUST replay golden fixtures under `testdata/`
  stamped with the FreeBSD version and the command that produced them; fixtures
  MUST be refreshed only in a reviewed change.
- **FR-066**: E2E tests MUST run in a real FreeBSD environment — the
  `vmactions` CI VM or a bhyve guest on the test host — against a dedicated
  file-backed pool and a test anchor, MUST inject at least one failure per
  lifecycle stage and MUST verify teardown leaves no residue. At each phase
  exit, one run MUST execute directly on the pinned 14.5 host to validate the
  `pf` and network path on real hardware.

### 🗂️ Key Entities

| Entity | Represents | Key attributes | Identity |
| :--- | :--- | :--- | :--- |
| **Image** | An official FreeBSD base image | repository, tag, digest, source URL, checksum, size, architecture, release, snapshot, created time | `repository:tag` plus digest |
| **Jail** | The runtime object created from an image; `container` is the Docker-compatible synonym | identifier, name, image reference, dataset, address, ports, runtime mode, network mode, state, exit code, created and started times | Opaque identifier, unique name |
| **Address allocation** | A host loopback address assigned to a jail | address, jail, state | Address within the configured block |
| **Port allocation** | A host port mapped to a jail port | host address, host port, jail port, protocol, jail | Host address, port and protocol |
| **Event** | An append-only record of a state change | timestamp, action, subject, outcome | Monotonic position in the log |
| **State file** | A versioned JSON document | schema version, entity records | Path plus schema version |

### 🧱 Design Constraints

- **Dataset layout** — the configured root is `zroot/azkaban`, with
  `potions/<encoded-image>` and `@base`, and a writable `jails/<jail-id>` clone
  per jail. The exact encoding is fixed by FR-054.
- **Host version check** — `host-setup` determines the installed kernel, the
  running kernel and the installed userland with `freebsd-version -k`, `-r`
  and `-u`, and cross-checks them with `uname -K`, `-U` and `-m`. Only
  `freebsd-version` is authoritative, because `uname` honours `UNAME_*`
  environment variables. The accepted release is `14.5-RELEASE` with any
  `-pN` patch level on `amd64` or `arm64`; patch-level differences between
  kernel and userland are legitimate after a userland-only security update. A
  release or branch mismatch between the running kernel and the installed
  userland is an error, an installed kernel with a newer patch level than the
  running one is a reboot-pending warning, and a version that cannot be parsed
  is a best-effort warning. Probes run with a minimal environment that clears
  `ROOT` and `UNAME_*`, and with fixed binary paths. Fixtures are captured on
  `14.5-RELEASE-p5` (amd64).
- **Dataset-name encoding** — the image component is the UTF-8 identity
  encoded byte-wise: `A-Z`, `a-z`, `0-9`, `.` and `-` pass through, `_`
  becomes `_5F`, and every other byte becomes `_` plus two uppercase
  hexadecimal digits. The whole identity is one component, so `/`, `@` and `#`
  cannot create nesting or snapshot and bookmark semantics. Encoding is
  versioned with `encoding_version: 1`, stored on the image record and as the
  `harry-potter:encoding` ZFS user property, while the canonical identity is
  stored in `harry-potter:identity`. A later encoder bumps the version and
  `reconcile` renames datasets idempotently, never destroying and recreating
  them; the record and property make a crash mid-migration recoverable. An
  encoded component longer than the 200-byte safety budget is rejected before
  `zfs create`, below the ZFS path limit of 255 bytes.
- **Execution model** — a direct, root-privileged CLI with no daemon; every
  command queries the host and persists through `StateStore`.
- **Adapters** — `ZFSManager`, `JailManager`, `NetworkManager` and `StateStore`
  depend on `CommandRunner`; no adapter owns business rules.
- **Configuration** — `data_dir`, `zfs.dataset` (default
  `zroot/azkaban`), `templates.mirror`, `templates.dir`, and the network
  settings. The plan splits the current `network.default_interface` and
  `default_subnet` pair (`em0` and `10.0.0.0/24`) into the dedicated jail
  loopback (`lo1`, `10.0.0.0/24`) and a separate external interface used for
  `pf` redirects, so the external NIC is never used for jail addressing.
- **Command surface** — `hp host-setup`, `hp pull`, `hp run`, `hp ps`,
  `hp exec`, `hp stop`, `hp rm`, `hp images` and `hp rmi`, plus their
  management-group equivalents where the command tree already defines them.
  `hp host-setup` is documented in the README and BRD but is not registered in
  `command/` yet; Phase 1 adds it as a root command. `hp init` is reserved for
  the Phase 2 Jailfile scaffolder, mirroring `docker init`, and is out of
  Phase 1 scope. `hp potions` and `hp rmp` are documented synonyms for
  `hp images` and `hp rmi`; they are not implemented in Phase 1.
- **Runtime mode flag** —
  `--runtime ep|entry-point|rc|run-control|run-commands`; `ep` and
  `entry-point` are synonyms, `rc`, `run-control` and `run-commands` are
  synonyms, and `entry-point` is the default (FR-041). Docker's `--init`
  injects a tiny PID 1 reaper and is not the same control.
- **State format** — state is JSON: `jails.json`, `images.json`, `ports.json`
  and an append-only `events.jsonl`, each with `schema_version: 1`;
  machine-written, strict, serialised with the standard library and
  deterministic for atomic writes, schema versions and tests. YAML remains the
  user-facing configuration format. A YAML export can be added later without
  changing the canonical format.
- **Phase 1 limitation** — stopped jails cannot be restarted until `start`
  arrives in Phase 3; `run` is the only way to start one.

## 🎯 Success Criteria

### 📊 Measurable Outcomes

- **SC-001**: On a clean pinned FreeBSD host, the sequence `host-setup`, `pull`,
  `run -d`, `ps`, `exec`, `stop`, `rm` completes with exit status 0 and requires
  no manual dataset, interface or `pf` command.
- **SC-002**: After `rm` or a failed lifecycle stage, `zfs list`, `jls`,
  `ifconfig` and `pfctl -a harry-potter -sr` show no dataset, jail, address or
  rule belonging to the jail.
- **SC-003**: State survives a CLI restart; a jail removed outside the CLI is
  reported stopped or in error on the next command, never running.
- **SC-004**: A service published with `-p` is reachable on the host port within
  5 seconds of `run` returning and refused within 5 seconds of `stop` or `rm`.
- **SC-005**: `host-setup` and a repeated `pull` of the same digest are
  idempotent: the second invocation changes nothing and exits 0.
- **SC-006**: CI reports 100% statement coverage for every non-excluded package
  and a green FreeBSD E2E job.
- **SC-007**: Failure injection at clone, start, exec, stop and destroy leaves
  no orphaned dataset, jail, address or rule in every case.
- **SC-008**: The binary cross-compiles for `freebsd/amd64` and `freebsd/arm64`
  and runs on a base installation without Python, Perl or third-party packages.
- **SC-009**: `host-setup` accepts `14.5-RELEASE-p5` and refuses
  `14.4-RELEASE` before making any change, naming the detected and required
  releases.
- **SC-010**: An image dataset written with encoding version 1 is renamed
  idempotently by `reconcile` when the encoder version advances, with no data
  loss and no duplicate datasets.

## 🧯 Failure Modes and Required Handling

| Scenario | Required behaviour |
| :--- | :--- |
| `pf` disabled or anchor absent | `host-setup` fails with the exact configuration lines, changes nothing. |
| Unsupported FreeBSD release or architecture | `host-setup` fails before mutation, naming the detected and required release or architecture. |
| Running kernel and installed userland on different releases | `host-setup` fails, instructing the operator to complete the upgrade and reboot. |
| Installed kernel patch level newer than the running one | `host-setup` warns that a reboot is required and continues. |
| Address block overlaps an existing route | `host-setup` refuses before mutation and names the route. |
| ZFS unavailable or root dataset missing | `host-setup` fails before mutation with the failing check. |
| Checksum missing or mismatched | `pull` aborts, removes temporary files, registers nothing. |
| Encoded image component exceeds the budget | `pull` fails before creating the dataset, naming the limit and the encoded length. |
| Dataset encoding version is older than the binary | `reconcile` renames the dataset idempotently and records an event; a crash mid-rename is recovered on the next run. |
| Mirror unavailable after retries | `pull` fails, leaves no partial dataset or image record. |
| Extraction interrupted | `pull` removes the partial dataset; reconciliation reports any residue. |
| Image release newer than the kernel | `run` refuses before cloning. |
| Name, address or port already allocated | `run` fails before cloning, with the conflicting owner named. |
| Jail start fails after clone | `run` destroys the clone, releases address and ports, records nothing running. |
| `exec` against a stopped jail | Fails with a clear error and starts nothing. |
| `stop` exceeds its timeout | Escalates to kill, records the forced stop and reports it. |
| Dataset busy during `rm` | Unmounts `devfs` and `nullfs`, retries with bounded backoff, reports failure if still busy. |
| Crash between clone, start and state write | Next command reconciles, marks the record partial, and `rm` cleans it. |
| State file corrupt or newer schema | Command fails naming the path or version, never overwrites. |
| Concurrent CLI invocations | Second invocation fails on the lock with a clear message. |
| Host reboot | Reconciliation marks jails stopped; nothing auto-starts in Phase 1. |

## 📌 Assumptions

- **Pinned baseline:** the supported and tested host release is FreeBSD
  `14.5-RELEASE` and its security patch levels on `amd64` and `arm64`, with
  ZFS and `pf` enabled. The reference host runs `14.5-RELEASE-p5`. Older
  releases, including `14.4-RELEASE`, are unsupported for the MVP.
- Golden fixtures and E2E runs are captured on `14.5-RELEASE` patch levels
  only; no `14.4` fixture set is committed.
- Images with older userland may run under a 14.5 kernel; the verified
  combination is 14.5 userland on 14.5.
- The operator runs the CLI as root and does not install it setuid or setgid.
- The operator has included `rdr-anchor "harry-potter/*"` before any filter
  rules and `anchor "harry-potter/*"` in the active `pf` configuration once;
  harry-potter never edits it.
- The dataset root defaults to `zroot/azkaban`, with `potions/` and
  `jails/` beneath it.
- The default address block can be changed when it overlaps the host's LAN; no
  jail is attached to the LAN interface in Phase 1.
- Only official FreeBSD `base.txz` archives are pulled; there is no registry.
- The host architecture is `amd64` or `arm64`; cross-architecture images are not
  supported.
- One host, no clustering, no daemon and no concurrent orchestration.
- Jail names are unique on the host and follow the documented naming rule
  fixed in the plan.
- Phase 1 jails share the host network stack and are not isolated at layer 3.
- Volumes, resource limits and structured output are unavailable until later
  phases.

### 🧪 Verification Environments

- **amd64 CI** — `vmactions/freebsd-vm@v1` boots a FreeBSD 14.5 guest with
  QEMU on an `ubuntu-latest` runner and runs the E2E suite on pull requests
  that change more than documentation; documentation-only pull requests report
  the required E2E check as successful while skipping the guest and suite. The
  guest runs as root, so a file-backed ZFS pool, `jail`/`jexec` and `pf` are
  exercised inside it.
- **arm64 build** — CI cross-compiles for `freebsd/arm64` and runs unit tests
  on the host architecture.
- **arm64 runtime** - verified at the Phase 2 exit (#178) on a clean FreeBSD
  14.5-RELEASE arm64 QEMU WHPX guest on an arm64 host: the complete Phase 2
  acceptance checklist and E2E suite passed, with evidence side by side with
  the clean amd64 guest in the
  [Phase 2 exit report](../002-declarative-builds/quickstart.md#-phase-2-exit-report).
  The Phase 1 hardware exit was the pinned `amd64` host.
- **amd64 hardware** - a bhyve guest on the pinned 14.5 home server provides
  an isolated, disposable E2E environment with its own kernel, ZFS, `pf` and
  network stack; the Phase 1 hardware exit ran directly on that host. The
  Phase 2 exit used a clean FreeBSD 14.5-RELEASE amd64 QEMU TCG guest and amd64
  CI; the emulated second-host port check is recorded in the Phase 2 exit
  report.
- **No nested jails** — the E2E environment is the `vmactions` VM, a bhyve
  guest or the host, never a jail. `pf`, `lo1` aliasing and `zpool` creation
  are host-level operations that a jail cannot own without near-host
  privileges.
- **Runner proof** — the chosen environment must demonstrate ZFS, `jail` and
  `pf` before it satisfies the E2E requirement. If `vmactions` cannot exercise
  them, fall back to a self-hosted 14.5 runner.

## ❓ Decisions

All decisions are resolved. OD-2 and OD-3 were confirmed against the reference
host (`14.5-RELEASE-p5`, amd64) on 2026-12-08.

| ID | Decision | Status | Value or proposal | Why it matters |
| :--- | :--- | :--- | :--- | :--- |
| **OD-1** | Pinned FreeBSD release and supported range | **Resolved** | `14.5-RELEASE` with any `-pN` patch level, on `amd64` and `arm64`; fixtures are captured from the `14.5-RELEASE` `vmactions` guest and the reference host runs `14.5-RELEASE-p5` | Patch levels are security updates and must be accepted; the release branch is what fixtures and version checks depend on. |
| **OD-2** | Kernel-versus-userland comparison mechanism | **Resolved** | `freebsd-version -k`, `-r` and `-u` are authoritative; `uname -K`, `-U` and `-m` are advisory cross-checks because `uname` honours `UNAME_*`; `14.5-RELEASE` plus any `-pN` is accepted, patch-level differences are legitimate, a release mismatch between the running kernel and the installed userland is an error, and an installed kernel with a newer patch level is a reboot-pending warning. Confirmed on the reference host: all three probes report `14.5-RELEASE-p5`, `uname -K` and `-U` report `1405000`, and `UNAME_r=99.9-RELEASE` changes `uname -r` but not `freebsd-version` | The BRD requires the check and forbids assuming a flag; the captured behaviour fixes the mechanism and avoids rejecting patched hosts. |
| **OD-3** | Reversible dataset-name escaping scheme | **Resolved** | UTF-8 byte-wise whitelist: `A-Z`, `a-z`, `0-9`, `.` and `-` pass through, `_` becomes `_5F`, and every other byte becomes `_` plus two uppercase hexadecimal digits; the identity is one component, so `/`, `@` and `#` cannot create hierarchy or snapshot and bookmark semantics; `encoding_version: 1` is stored on the image record and as `harry-potter:encoding`, with the canonical identity in `harry-potter:identity`; `reconcile` renames datasets on a version bump; a 200-byte safety budget sits below the 255-byte ZFS path limit | The scheme must be reversible, collision-free and safe to change in a later release without data loss. |
| **OD-4** | FreeBSD CI runner and E2E environment | **Resolved** | `vmactions/freebsd-vm@v1` on `ubuntu-latest` with `release: 14.5` runs amd64 E2E per pull request, skipping the build, guest and suite for documentation-only changes while reporting the required check as successful; CI cross-compiles for `freebsd/arm64` and runs unit tests on the host architecture. The arm64 runtime parity validation was completed at the Phase 2 exit (#178) on clean FreeBSD 14.5-RELEASE amd64 and arm64 QEMU guests, with the identical complete Phase 2 acceptance checklist and E2E suite recorded side by side in the Phase 2 exit report; a bhyve guest on the pinned 14.5 host provides isolated E2E; one direct host run per phase exit covers the real NIC and LAN path when the pinned hardware host is used, while the emulated Phase 2 guests record QEMU host forwarding as an environment difference | `vmactions` gives reproducible per-PR coverage, bhyve gives an isolated real-kernel environment, the phase-exit runs cover clean-host and emulated parity, and the arm64 runtime gap is closed with recorded evidence. |
| **OD-5** | Loopback interface and subnet defaults | **Resolved** | `lo1` with `10.0.0.0/24` for jail addressing, configurable and overlap-checked; the external NIC remains separate and is used only by `pf` redirects | The jail loopback must not be the LAN interface, and the default block may collide with the LAN. |
| **OD-6** | Runtime-mode flag name | **Resolved** | `--runtime ep\|entry-point\|rc\|run-control\|run-commands`, default `entry-point`; `ep`/`entry-point` and `rc`/`run-control`/`run-commands` are synonyms | Keeps Docker's `--init` (PID 1 reaper) distinct from booting `/etc/rc`. |
| **OD-7** | Jail identifier format | **Resolved** | 10 lowercase hexadecimal characters (40 bits) with a uniqueness check | Compact output with enough entropy for a single host; the uniqueness check removes the collision risk. |
| **OD-8** | Port-redirect interface and reachability scope | **Resolved** | `rdr` on the configured external interface; host-local traffic arrives on `lo0` and needs a separate rule or the LAN address; assert host and LAN reachability at the phase-exit hardware run | Defines the `pf` rules and what "reachable" means in E2E. |
| **OD-9** | `rm` behaviour for a running jail | **Resolved** | Refuse and require `stop`, as Docker does; Phase 1 has no `-f` or `kill` override | Matches Docker's refusal and keeps Phase 1 free of a force-removal surface. |
| **OD-10** | State schema version and file split | **Resolved** | `schema_version: 1` in `jails.json`, `images.json`, `ports.json` and `events.jsonl`; the first three are rewritten atomically, the event log is appended and `fsync`ed; a newer version refuses and a corrupt file fails without being overwritten; YAML remains configuration-only, with an explicit `export --format yaml` later | Sets the migration contract and the atomic-write boundary for later phases. |

## 📌 As-Built Status

The Phase 1 core lifecycle and image hygiene are built and exercised by the
FreeBSD 14.5 E2E job. The pinned hardware phase exit was recorded in the
[Phase-Exit Report](quickstart.md#-phase-exit-report) on 15 December 2026.

| Area | As built | Remaining |
| :--- | :--- | :--- |
| `host-setup`, `pull`, `run -d`, `ps`, `exec`, `stop`, `rm`, `images`, `rmi` | Implemented, unit-tested and exercised by the E2E quickstart | — |
| Durable state, reconciliation, root check and error boundary | Implemented; crash-between-write, partial-create and orphaned-allocation E2E verified | — |
| Encoding-version migration | Implemented: reconcile renames an image dataset idempotently when the encoder version advances, updates the record and appends an `encoding.migrate` event; crash-point tests cover all four steps | — |
| Entry-point runtime mode | Runs the command, stops the jail when it exits and records the exit code; `ps -a` shows `exited (code)` | `--rm` |
| Run-control runtime mode | Implemented: `/etc/rc` boots, `/etc/rc.shutdown` stops services and the stop timeout bounds the clean shutdown; E2E verifies a base service | — |
| Interactive `run -i` and `exec -i` | Implemented: standard streams are inherited, `-t` requires a terminal and the exit code is propagated | Raw mode and window resizing deferred by R-8 |
| Port publishing and `pf` redirects | Implemented: `-p` parsing, host-port allocation, per-jail `rdr` rules, listing inside the anchor and release on `stop`/`rm`; disabled pf, missing anchor and syntax errors are classified; host-local and external-interface LAN reachability verified on the pinned hardware run | — |
| Jail and ZFS adapter fixtures and error classes | `jls` and `zfs-list` fixtures replay; jail error classes, ZFS mount/unmount, busy retry and command arguments are covered | — |
| Pinned hardware exit run | Recorded in the [Phase-Exit Report](quickstart.md#-phase-exit-report): full lifecycle, LAN port path, reboot reconciliation and clean-host teardown | — |

### 🧭 Deviations and Rationale

- **Port publishing is host-local in the E2E harness.** The `-p` surface
  parses and validates bindings, allocates host ports, loads `rdr` rules into
  the per-jail sub-anchor and releases them on `stop` and `rm`. The quickstart
  asserts reachability from the host and that the main ruleset is unchanged;
  the second-host external-interface check was exercised by the pinned hardware
  exit run and is recorded in the [Phase-Exit Report](quickstart.md#-phase-exit-report).
- **Interactive sessions use inherited standard streams.** `run -i` and
  `exec -i` attach the host's stdin, stdout and stderr, propagate the exit code
  and require a terminal for `-t`. Raw mode and window resizing are deferred by
  R-8; the host terminal remains in its normal mode.
- **Entry-point exit detection is implemented; `--rm` remains.** Entry-point
  jails record their exit status and reconciliation records it from
  `/.harry-potter-exit`, so `ps -a` reports `exited (code)`. `--rm` remains.
- **Crash recovery is covered.** Reconciliation corrects `creating`, `partial`
  and `error` records, prunes allocations with no owning jail and records each
  correction in the event log. The E2E covers a crash after clone, a crash
  after jail start and orphaned allocations.
- **Encoding migration is implemented.** `reconcile` renames an image dataset
  whose recorded encoding version is older than the binary's encoder, sets
  `harry-potter:encoding`, updates the image record and appends an
  `encoding.migrate` event. The four crash points, a conflicting identity and a
  newer unknown version are covered in `internal/state/migrate_test.go` with an
  injected target version and a fake dataset adapter; the binary still ships
  encoding version 1, so no production version bump triggers a rename yet. The
  migration uses `zfs rename` only, so the `@base` snapshot and clones survive
  (SC-010).
- **Adapter coverage is complete.** The captured `jls`, `zfs-list` and `pfctl`
  fixtures are replayed, and the jail, ZFS and pf adapters classify their error
  classes. ZFS teardown retries a busy dataset with bounded exponential
  backoff, and adapter failures name the operation and dataset.
- **The hardware exit run is recorded.** The `vmactions` guest proves the
  clean amd64 path; the pinned host run for the real NIC and LAN path, SC-004's
  external-interface check and SC-009's `14.5-RELEASE-p5` hardware check are
  recorded in the [Phase-Exit Report](quickstart.md#-phase-exit-report). The
  `14.4-RELEASE` refusal remains unit-tested with the synthetic fixture because
  no 14.4 host was available.
- **The arm64 runtime parity validation was completed.** The Phase 2 exit
  (#178) ran the identical complete Phase 2 acceptance checklist from clean
  FreeBSD 14.5-RELEASE amd64 and arm64 QEMU guests and recorded side-by-side
  evidence in the Phase 2 exit report. The Phase 1 exit used the pinned
  `amd64` host.

### 🚦 Exit Criteria

- Met in CI/E2E: SC-001 (clean `vmactions` guest), SC-002, SC-003, SC-005,
  SC-006, SC-007 and SC-008 (cross-compiles for `amd64` and `arm64` and runs
  on the base amd64 environment; arm64 runtime parity was completed at the
  Phase 2 exit (#178)).
- Met in unit tests: SC-010 (all four rename crash points with an injected
  encoder version; the binary still ships encoding version 1).
- Met on the pinned hardware run: SC-004 (host-local and second-LAN-host port
  reachability, unchanged main ruleset and refusal after `stop`) and SC-009
  (`14.5-RELEASE-p5` accepted; `14.4-RELEASE` refusal unit-tested with the
  synthetic fixture). The evidence and clean-host teardown are recorded in the
  [Phase-Exit Report](quickstart.md#-phase-exit-report).

## 🔗 Traceability

| BRD requirement | Specification coverage |
| :--- | :--- |
| FR-01 Host initialisation | US-1; FR-001 to FR-009 |
| FR-02 Base image acquisition | US-2, US-7; FR-010 to FR-018 |
| FR-03 Jail lifecycle | US-2, US-3, US-4; FR-019 to FR-037 |
| FR-04 Dual runtime modes | US-6; FR-038 to FR-041 |
| FR-05 Port mapping | US-5; FR-042 to FR-046 |
| FR-06 State inspection | US-3; FR-028 to FR-031 |
| FR-07 Clean teardown | US-4; FR-032 to FR-037, FR-045, FR-059 |
| FR-08 Image listing and removal | US-7; FR-047 to FR-049 |
| FR-09 State persistence and reconciliation | US-8; FR-050 to FR-059 |
| FR-10 Image identity model | US-2, US-8; FR-016, FR-053, FR-054 |

## 📚 References

- [BRD.md](../../BRD.md) — phased requirements baseline.
- [ARCHITECTURE.md](../../ARCHITECTURE.md) — planned layering and testing
  strategy.
- [SECURITY.md](../../SECURITY.md) — privilege and isolation policy.
- [DEVELOPMENT.md](../../DEVELOPMENT.md) — checks, coverage and fixtures.

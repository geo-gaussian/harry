# ✅ Tasks: Phase 1 — MVP Core

**Input**: Design documents from `specs/001-mvp-core/`

**Prerequisites**: [plan.md](./plan.md) and [spec.md](./spec.md);
[research.md](./research.md), [data-model.md](./data-model.md) and
[contracts/](./contracts/) are available.

**Tests**: every task that changes executable behaviour includes its focused
test task. Documentation-only work has no test task.

**Organisation**: tasks are grouped by user story so each story is independently
implementable and testable. Each task cites the GitHub issue it implements.
Issue #59 (HP-055) was added while generating this list because image listing
and removal had no ticket.

## 🧰 Phase 1: Setup (Shared Infrastructure)

**Purpose**: tooling and test environment that every later task depends on.

**Progress**: T001 to T004 are complete and merged in PRs #73, #74 and #75.
Ticking them records the scripted and documented work only: the tracking issues
#3 (HP-004) and #7 (HP-008) remain open for the host-specific preparation and
for the jail lifecycle suite wired in by T087.

- [x] T001 [P] Add the per-package 100% coverage gate to `Makefile` as a target
      that invokes the POSIX helper at `scripts/quality-checks/coverage-gate.sh` (#8)
- [x] T002 [P] Document and script the isolated FreeBSD test environment,
      including the file-backed pool and test anchor, in `scripts/test-env.sh`
      (#3)
- [x] T003 [P] Create the `testdata/` layout and provenance format in
      `testdata/README.md` (#9)
- [x] T004 [P] Add the `vmactions/freebsd-vm` E2E job skeleton to
      `.github/workflows/builder.yaml` and `.forgejo/workflows/builder.yaml`,
      invoking the probe and harness scripts under `scripts/` (#7)

## 🧱 Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: the seams, state and shared utilities that block every user story.

**⚠️ Critical**: no user story work starts until this phase is complete.

**Progress**: T005 to T019 are complete. The command runner, the domain
interfaces, the state store and event log, the dataset-name codec, the host
version probe, the reconciliation classification and configuration precedence
are in place, and every package reaches the coverage gate. T012 covers the
configuration layer only: `host-setup` itself remains T027 to T032. The
adapters and lifecycle services that consume these seams remain in later
phases.

- [x] T005 Define `Result`, `CommandRunner` and the `osExecRunner` wrapper in
      `internal/runner/runner.go` (#4)
- [x] T006 Implement `FakeRunner` with call recording and scripted results in
      `internal/runner/fake.go` (#4)
- [x] T007 [P] Define the `ZFSManager` interface in `internal/zfs/zfs.go` (#5)
- [x] T008 [P] Define the `JailManager`, `Params` and `Runtime` types in
      `internal/jail/manager.go` (#5)
- [x] T009 [P] Define the `NetworkManager`, `Redirect` and `Report` types in
      `internal/network/network.go` (#5)
- [x] T010 [P] Define the `StateStore`, `Event` and `Unlock` types in
      `internal/state/store.go` (#5)
- [x] T011 Extend `internal/jail/types.go` with `RuntimeMode`, `NetworkMode`,
      `Address`, `ImageRef` and the `partial` state, citing `data-model.md`
      `Jail.runtime_mode`, `Jail.network_mode`, `Jail.address`, `Jail.image`
      and `Jail.state` (#19)
- [x] T012 Implement configuration precedence and the loopback/external split
      in `internal/config/config.go` and `command/root.go`, citing
      `data-model.md` `Jail.address` for the address block (#10)
- [x] T013 Implement `internal/state` atomic replacement, `flock` and schema
      validation in `internal/state/store.go`, citing `data-model.md`
      `schema_version` and `contracts/state.md` (#6)
- [x] T014 Implement the append-only event log in `internal/state/events.go`,
      citing `data-model.md` `events.jsonl` (#6)
- [x] T015 Implement the reversible codec, decoder and budget in
      `internal/encode/encode.go`, citing `contracts/encoding.md` and
      `data-model.md` `Image.encoding_version` (#18)
- [x] T016 Implement the host version probe with the minimal environment in
      `internal/host/version.go`, following OD-2 (#10)
- [x] T017 Implement the reconciler classification in
      `internal/state/reconcile.go`, citing the State Machine table in
      `data-model.md` (#20)
- [x] T018 Add state tests for atomic writes, corruption, newer schema and
      lock contention in `internal/state/store_test.go` (#6)
- [x] T019 [P] Add codec round-trip, collision, malformed and boundary tests in
      `internal/encode/encode_test.go` (#18)

**Checkpoint**: the seams, store and codec are green; user stories can begin.

## 🖥️ Phase 3: User Story 1 — Prepare a host safely (Priority: P1)

**Goal**: `hp host-setup` validates the host, creates only what is missing and
is safe to re-run.

**Progress**: T020 to T032 are implemented. T020 to T022 are captured from the
`vmactions` FreeBSD 14.5 guest by the `capture-fixtures` workflow job and
committed under `testdata/`; the synthetic sets remain for the conditions a real
host cannot easily produce. `hp host-setup` is exercised by the FreeBSD 14.5
E2E job; SC-009's `14.5-RELEASE-p5` acceptance was verified on the pinned
hardware exit run (#43) and the `14.4-RELEASE` refusal is unit-tested with the
synthetic fixture.

**Independent Test**: run `host-setup` twice on a clean guest, capture
`zfs list`, `ifconfig` and `pfctl -sA`, and confirm the second run changes
nothing.

### 🧪 Tests for User Story 1

- [x] T020 [P] [US1] Capture version-probe fixtures under
      `testdata/host/14.5-RELEASE-p5/` with provenance (#9, #10)
- [x] T021 [P] [US1] Add synthetic version fixtures for reboot-pending,
      userland-only patch, unsupported release and custom kernel under
      `testdata/host/synthetic/` (#10)
- [x] T022 [P] [US1] Add `pfctl` anchor fixtures under
      `testdata/network/14.5-RELEASE-p5/` (#36)
- [x] T023 [P] [US1] Add host-setup tests for idempotency, dry-run, unsupported
      release and a missing anchor in `internal/host/setup_test.go` (#10)

### 🛠️ Implementation for User Story 1

- [x] T024 [P] [US1] Implement ZFS create, list, snapshot, clone, mount,
      unmount and destroy in `internal/zfs/adapter.go` (#11)
- [x] T025 [P] [US1] Implement ZFS error classification with fixtures in
      `internal/zfs/errors.go` (#12)
- [x] T026 [P] [US1] Implement anchor verification, redirect listing and pf
      error classification in `internal/network/pf.go` (#33)
- [x] T027 [US1] Implement host-setup validation and dataset creation in
      `internal/host/setup.go`, citing `data-model.md` `schema_version` for the
      data directory (#10)
- [x] T028 [US1] Implement the `devfs` ruleset check and operator instructions
      in `internal/host/setup.go`, following research R-11 (#10). *Phase 2
      supersession:* #177 replaces the manual-only check with `host-setup`
      managed-block ownership.
- [x] T029 [US1] Implement loopback live apply and the managed
      `/etc/rc.conf.d/netif` block, preserving other lines and refusing a
      conflicting `cloned_interfaces`, in `internal/network/loopback.go`,
      following research R-2 (#10)
- [x] T030 [US1] Implement address-block overlap detection in
      `internal/network/overlap.go` (#10)
- [x] T031 [US1] Implement `--dry-run` and `--force` reporting in
      `internal/host/setup.go` (#10)
- [x] T032 [US1] Register `hp host-setup` as a root command in
      `command/host.go` (#10)

**Checkpoint**: `hp host-setup` is idempotent and SC-009 passes.

## 🚀 Phase 4: User Story 2 — Pull and run detached (Priority: P1)

**Goal**: pull an official image and start a background jail from it.

**Independent Test**: `hp pull freebsd:14.5-RELEASE`, then
`hp run -d --name demo ...`, and confirm the jail is in `jls` and `hp ps`.

**Progress**: T033, T034 and T036–T048 are complete and merged in PRs #103 and
#104. T035 is complete; the jail adapter replays captured `jls` and error
fixtures, classifies exists/not-found/permission failures and asserts command
arguments independently. The ZFS adapter now includes mount/unmount, classified
failures with operation and dataset context, and bounded exponential retry for
busy datasets during teardown.

### 🧪 Tests for User Story 2

- [x] T033 [P] [US2] Add image identity tests for repository, tag, digest and
      invalid values in `internal/image/identity_test.go` (#17)
- [x] T034 [P] [US2] Add pull tests for checksum mismatch, missing checksum,
      interrupted extraction and rollback in `internal/image/pull_test.go`
      (#14, #16)
- [x] T035 [P] [US2] Add jail adapter tests and fixtures under
      `internal/jail/adapter_test.go`, `internal/jail/errors_test.go`,
      `testdata/jail/14.5-RELEASE/` and `testdata/jail/synthetic/` (#24)
- [x] T036 [P] [US2] Add run tests for a missing image, duplicate name, rollback
      and address exhaustion in `internal/lifecycle/run_test.go` (#22)

### 📥 Implementation for User Story 2

- [x] T037 [P] [US2] Implement image identity parsing in
      `internal/image/identity.go`, citing `data-model.md` `Image.identity`,
      `Image.repository`, `Image.tag` and `Image.digest` (#17)
- [x] T038 [P] [US2] Implement mirror resolution and download with retry and
      resume in `internal/image/download.go` (#13)
- [x] T039 [P] [US2] Implement checksum retrieval from the release `MANIFEST`
      and SHA256 verification in `internal/image/checksum.go`, citing research
      R-10 (#14)
- [x] T040 [P] [US2] Implement safe `base.txz` extraction in
      `internal/image/extract.go`, including `xz -dc` decompression before
      `archive/tar` and the traversal validation, following research R-9 (#15)
- [x] T041 [US2] Implement the `@base` snapshot and image registration in
      `internal/image/pull.go`, citing `data-model.md` `Image.dataset`,
      `Image.snapshot`, `Image.encoding_version`, `Image.checksum`,
      `Image.size_bytes`, `Image.architecture` and `Image.release` (#16)
- [x] T042 [US2] Implement image persistence in `internal/state/files.go` and
      `internal/state/filestore.go`, citing `data-model.md` `Image.identity`
      (#19)
- [x] T043 [US2] Implement the `<jail-id>.conf` renderer in
      `internal/jail/config.go`, using `host.hostname` and a valid `exec.stop`
      path, following research R-1 (#21)
- [x] T044 [US2] Implement jail start and list in `internal/jail/adapter.go`,
      starting with `jail -f <file> -c` (#21)
- [x] T045 [US2] Implement the run service with name, address, port allocation,
      clone and start in `internal/lifecycle/run.go`, citing `data-model.md`
      `Jail.id`, `Jail.name`, `Jail.address`, `Jail.dataset`, `Jail.state`,
      `Jail.runtime_mode`, `Jail.network_mode` and the State Machine (#22)
- [x] T046 [US2] Implement rollback after a failed clone or start in
      `internal/lifecycle/run.go` (#22)
- [x] T047 [US2] Register `hp pull` and `hp run`, plus their management-group
      equivalents, in `command/image.go` and `command/jail.go` (#22)
- [x] T048 [US2] Implement the image-identity encoding call at pull time in
      `internal/image/pull.go`, using `internal/encode` (#18)

**Checkpoint**: `pull` registers an image and `run -d` returns a running jail.

## 🔍 Phase 5: User Story 3 — Inspect and enter a running jail (Priority: P1)

**Goal**: list jails and run a command inside one.

**Independent Test**: run one jail, compare `hp ps` with `hp ps -a`, and
confirm `hp exec` propagates exit code 7.

### 🧪 Tests for User Story 3

- [x] T049 [P] [US3] Add ps tests for running, stopped and partial jails in
      `internal/lifecycle/ps_test.go` (#23)
- [x] T050 [P] [US3] Add exec tests for exit-code propagation, stopped and
      unknown jails in `internal/lifecycle/exec_test.go` (#25)

### 🔎 Implementation for User Story 3

- [x] T051 [US3] Implement `ps` and `ps -a` rendering from reconciled state in
      `internal/lifecycle/ps.go`, citing `data-model.md` `Jail.state` (#23)
- [x] T052 [US3] Implement `exec` through `jexec(8)` with stdio forwarding and
      exit-code propagation in `internal/lifecycle/exec.go` (#25)
- [x] T053 [US3] Register `hp ps` and `hp exec` in `command/jail.go`
      (#23, #25)

**Progress**: T049, T050, T051, T052 and T053 are complete; `hp ps` and
`hp exec` are registered. Interactive `exec -i` is complete with T071 and T075.

**Checkpoint**: `ps` reflects the host and `exec` preserves the status.

## 🧹 Phase 6: User Story 4 — Stop and remove without residue (Priority: P1)

**Goal**: stop a jail and remove every trace of it.

**Independent Test**: run a jail with a port, `stop`, then `rm`, and verify
`jls`, `zfs list`, `ifconfig` and `pfctl -a harry-potter -sr` are clean.

### 🧪 Tests for User Story 4

- [x] T054 [P] [US4] Add stop tests for a clean shutdown, timeout escalation and
      an already stopped jail in `internal/lifecycle/stop_test.go` (#26)
- [x] T055 [P] [US4] Add rm tests for a running refusal, partial removal and a
      second `rm` in `internal/lifecycle/remove_test.go` (#27)
- [x] T056 [P] [US4] Add residue tests that assert the address and `pf` rules
      are released in `internal/lifecycle/remove_test.go` (#28)

### 🛑 Implementation for User Story 4

- [x] T057 [US4] Implement `stop` with `SIGTERM`, timeout and kill escalation in
      `internal/lifecycle/stop.go`, removing the jail with `jail -r <name>`
      (#26)
- [x] T058 [US4] Implement `rm` with `devfs`/`nullfs` unmount and bounded
      retries in `internal/lifecycle/remove.go`, citing the State Machine in
      `data-model.md` (#27)
- [x] T059 [US4] Release the address and remove the jail sub-anchor on `stop`
      and `rm` in `internal/lifecycle/network_release.go` (#28)
- [x] T060 [US4] Register `hp stop` and `hp rm` in `command/jail.go`
      (#26, #27)

**Progress**: T054 to T060 are complete; `hp stop` and `hp rm` are registered
and release the address, port allocations and per-jail pf rules.

**Checkpoint**: SC-002 and SC-007 pass for the normal and partial paths.

## 🌐 Phase 7: User Story 5 — Publish a service port (Priority: P2)

**Goal**: publish a jail port on a host port and remove it on teardown.

**Independent Test**: run with `-p 8080:80`, fetch the service, stop the jail,
and confirm the connection is refused.

### 🧪 Tests for User Story 5

- [x] T061 [P] [US5] Add `-p` parsing tests for host IP, protocol and invalid
      values in `internal/lifecycle/ports_test.go` (#34)
- [x] T062 [P] [US5] Add port conflict and exhaustion tests in
      `internal/state/ports_test.go` (#34)
- [x] T063 [P] [US5] Add `pf` rendering tests for host-local and external rules
      in `internal/network/pf_test.go` (#35)

### 🔌 Implementation for User Story 5

- [x] T064 [P] [US5] Implement `-p` parsing and validation in
      `internal/lifecycle/ports.go`, citing `data-model.md`
      `PortBinding.host_port`, `PortBinding.jail_port` and
      `PortBinding.protocol` (#34)
- [x] T065 [P] [US5] Implement host-port allocation and conflict detection in
      `internal/state/ports.go`, citing `data-model.md` `ports[].host_port` and
      `ports[].protocol` (#34)
- [x] T066 [US5] Implement redirect rendering and the per-jail sub-anchor in
      `internal/network/pf.go`, following research R-5 and R-12 (#35)
- [x] T067 [US5] Wire port allocation into `run`, `stop` and `rm` in
      `internal/lifecycle/run.go` and `internal/lifecycle/remove.go` (#35)

**Progress**: T061 to T067 are complete. `-p` parsing, validation, host-port
allocation, per-jail `rdr` rendering and the `run`/`stop`/`rm` lifecycle are in
place.

**Checkpoint**: SC-004 passes on the guest and the main ruleset is unchanged.

## ⚙️ Phase 8: User Story 6 — Runtime modes (Priority: P2)

**Goal**: run a one-shot command or a full service host and record the outcome.

**Independent Test**: `entry-point` with `exit 3` records 3; `run-control`
boots `/etc/rc` and stops cleanly.

### 🧪 Tests for User Story 6

- [x] T068 [P] [US6] Add runtime-mode tests for the synonyms and the canonical
      stored value in `command/run_test.go` and
      `internal/lifecycle/run_test.go` (#30, #31)
- [x] T069 [P] [US6] Add entry-point tests for exit 0 and exit 3 in
      `internal/jail/entrypoint_test.go` and the lifecycle/E2E; `--rm` remains a
      follow-up (#31)
- [x] T070 [P] [US6] Add run-control tests for `/etc/rc` and shutdown in the
      FreeBSD E2E (#30)
- [x] T071 [P] [US6] Add interactive `-i` tests for stdio and a non-terminal
      `-t` error in `command/exec_test.go` and `command/run_test.go` (#32)

### 🏁 Implementation for User Story 6

- [x] T072 [US6] Implement the `--runtime` flag, synonyms and canonical storage
      in `command/jail.go` and `internal/jail/runtime.go`, citing
      `data-model.md` `Jail.runtime_mode` (#30, #31)
- [x] T073 [US6] Implement `entry-point` start and exit-status capture in
      `internal/jail/entrypoint.go`, following research R-7 (#31)
- [x] T074 [US6] Implement `run-control` start and graceful shutdown in
      `internal/jail/config.go` and `internal/lifecycle/stop.go` (#30)
- [x] T075 [US6] Implement interactive `-i` stdio attachment in
      `internal/lifecycle/exec.go` and `run.go`, following research R-8 (#32)

**Progress**: T068 to T075 are complete. Entry-point jails run
`/.harry-potter-start`, record the status in `/.harry-potter-exit`, stop when
the process exits, and reconciliation reports `exited (code)`. Run-control
boots `/etc/rc`, stops services with `/etc/rc.shutdown` and bounds the clean
shutdown by the configured timeout. Interactive `-i` inherits standard streams
and propagates the exit code; `-t` requires a terminal. `--rm` is a follow-up;
raw mode and window resizing are deferred by R-8.

**Checkpoint**: the recorded mode and exit code match the workload.

## 🖼️ Phase 9: User Story 7 — Manage local images (Priority: P2)

**Goal**: list images and remove an unreferenced one.

**Independent Test**: pull an image, confirm `hp images` shows it, `rmi` it, and
confirm the dataset and snapshots are gone.

### 🧪 Tests for User Story 7

- [x] T076 [P] [US7] Add image-listing tests in
      `internal/lifecycle/images_test.go` (#59)
- [x] T077 [P] [US7] Add rmi tests for a referenced image, an unknown image and
      snapshot destruction in `internal/lifecycle/images_test.go` (#59)

### 🗑️ Implementation for User Story 7

- [x] T078 [P] [US7] Implement `hp images` in `internal/lifecycle/images.go`,
      citing `data-model.md` `Image.identity`, `Image.digest` and
      `Image.size_bytes` (#59)
- [x] T079 [P] [US7] Implement `hp rmi` with reference checks and snapshot
      destruction in `internal/lifecycle/images.go`, citing
      `data-model.md` `Image.dataset` (#59)
- [x] T080 [US7] Register `hp images` and `hp rmi` in `command/image.go` (#59)

**Progress**: T076 to T080 are complete; `hp images` lists identity, short
digest, size and age, and `hp rmi` refuses referenced images before destroying
the dataset and its snapshots.

**Checkpoint**: image hygiene works without touching a referenced image.

## 🧠 Phase 10: User Story 8 — Trust state (Priority: P2)

**Goal**: reconcile durable state with the host after a crash or reboot.

**Independent Test**: start a jail, remove it with `jail -r` behind the CLI's
back, and confirm `hp ps -a` never reports it as running.

### 🧪 Tests for User Story 8

- [x] T081 [P] [US8] Add reconciliation tests for every state-table row in
      `internal/state/reconcile_test.go` (#20)
- [x] T082 [P] [US8] Add crash-recovery tests for `creating`, `partial` and
      `error` records in `internal/lifecycle/reconcile_test.go` and the E2E
      (#29)
- [x] T083 [P] [US8] Add encoding-migration crash-point tests in
      `internal/state/migrate_test.go` (SC-010) (#18, #20)

### 🔁 Implementation for User Story 8

- [x] T084 [US8] Implement partial-record detection and correction events in
      `internal/lifecycle/reconcile.go`, citing the State Machine in
      `data-model.md` (#29)
- [x] T085 [US8] Implement the encoding-version rename migration in
      `internal/state/migrate.go`, following `contracts/encoding.md` (#18, #20)
- [x] T086 [US8] Implement the jail-removed-outside-the-CLI correction in
      `internal/lifecycle/reconcile.go` (#20)

**Progress**: T081–T086 are complete; reconciliation runs from `hp ps`, `hp run`
and `hp pull`, corrects creating/partial/error records, prunes allocations with
no owning jail and migrates image datasets when the encoder version advances
(SC-010). The E2E covers a crash after clone, a crash after jail start and
orphaned allocations; `internal/state/migrate_test.go` covers the four rename
crash points, the conflicting-identity refusal and the unknown future version
with an injected encoder version.

**Checkpoint**: SC-003 and SC-010 pass after a CLI restart and a reboot.

## 🧪 Final Phase: Polish and Cross-Cutting Concerns

- [x] T087 [P] Build the E2E harness with a file-backed pool and test anchor in
      `e2e/harness_test.go` and `scripts/test-env.sh` (#37)
- [x] T088 [P] Add the quickstart E2E scenario in `e2e/quickstart_test.go`
      (#38)
- [x] T089 [P] Add failure injection for pull, clone, start, exec, stop and
      destroy in `e2e/failure_test.go` (#39)
- [x] T090 Wire the E2E suite into the `vmactions` CI job in
      `.github/workflows/builder.yaml`, invoking the harness script under
      `scripts/` (#40)
- [x] T091 [P] Refresh every golden fixture with a version stamp under
      `testdata/` (#41)
- [x] T092 Run the coverage audit and close gaps in `Makefile` and the
      `internal/` packages (#42)
- [x] T093 Verify the Phase 1 exit criteria and record the hardware run in
      `specs/001-mvp-core/quickstart.md` (#43)
- [x] T094 Update the specification, architecture and README as-built in
      `specs/001-mvp-core/spec.md`, `ARCHITECTURE.md` and `README.md` (#44)
- [x] T095 [P] Add the root privilege check and the secret-free error boundary
      in `command/root.go` (#154)

**Progress**: T087 is complete; the harness creates a unique file-backed pool
and test anchor per run, exercises real ZFS and jail operations, reports the
FreeBSD version and always tears the environment down. T088 is complete; the
quickstart test drives `host-setup`, `pull`, `images`, `run`, `ps`, `exec`,
`stop`, `rm` and `rmi` through the built CLI and asserts the resulting host and
state. T090 is complete; the E2E job runs `scripts/e2e.sh`, uploads the host
version and per-attempt logs, and is a required check for `main`. T089 is
complete; the failure suite injects pull, clone, start, exec, stop and destroy
failures and asserts no orphaned dataset, jail, address or rule. T091 is
complete; the capture job recorded host, ZFS, pfctl and jls fixtures on
14.5-RELEASE with PROVENANCE, and adapter tests replay the new jail and
zfs-list fixtures. T092 is complete; every included package is at 100%
statement coverage, the exclusions are documented, and `make coverage-report`
prints the function-level report before enforcing the gate. T095 is complete;
implemented mutating commands fail early without root, read-only commands stay
usable, and configuration and command errors are redacted before printing. T094
is complete; the specification records the as-built core, deviations and open
exit criteria, and ARCHITECTURE and README reflect the E2E-verified core. T093
is complete; the Phase-Exit Report records the pinned hardware run, the
external LAN port path, reboot reconciliation, clean-host teardown and all
Phase 1 exit criteria.

## 🔗 Dependencies and Execution Order

### 📶 Phase Dependencies

- **Setup (Phase 1)**: no dependencies; T001 to T004 can run in parallel.
- **Foundational (Phase 2)**: depends on Setup; blocks every user story.
- **User Stories (Phases 3 to 10)**: depend on Foundational.
  US1 is the earliest; US2 depends on US1's adapters; US3 depends on US2's run;
  US4 depends on US2 and US3; US5 depends on US4's teardown; US6 depends on US2;
  US7 depends on US2; US8 depends on US2 and US4.
- **Polish**: depends on the stories it validates.

### 🧷 Story Dependencies

| Story | Depends on | Reason |
| :--- | :--- | :--- |
| US1 | Foundational | Host checks and adapters. |
| US2 | US1 | Datasets, ZFS adapter and the pull path. |
| US3 | US2 | A jail must exist to inspect. |
| US4 | US2, US3 | Stop and rm act on a recorded jail. |
| US5 | US4 | Ports are released by the teardown path. |
| US6 | US2 | Both modes build on `run`. |
| US7 | US2, #19 | Images must be registered before listing. |
| US8 | US2, US4 | Reconciliation corrects run and removal records. |

### ↔️ Within Each Story

Tests first where practical, then models, services and command wiring; the
story is complete only when its checkpoint passes.

### 🔀 Parallel Opportunities

- T001 to T004; T007 to T010; T019; T020 to T023; T024 to T026.
- T033 to T036; T037 to T040; T049 to T050; T054 to T056.
- T061 to T063; T064 to T065; T068 to T071; T076 to T077; T078 to T079.
- T081 to T083; T087 to T089; T091; T095.

## 🧬 Parallel Example: User Story 2

```text
Task: T037 Implement image identity in internal/image/identity.go (#17)
Task: T038 Implement download in internal/image/download.go (#13)
Task: T039 Implement checksums in internal/image/checksum.go (#14)
Task: T040 Implement extraction in internal/image/extract.go (#15)
```

## 🚀 Implementation Strategy

### 🎯 MVP First

1. Complete Setup and Foundational.
2. Complete US1 (host setup).
3. Complete US2 (pull and run) — this is the smallest useful journey.
4. Stop and validate SC-001 end to end on the guest.

### 🔁 Incremental Delivery

Add US3, US4, US5, US6, US7 and US8 in that order, validating each checkpoint
before moving on. Every story leaves a usable host.

### 📌 Notes

- [P] marks tasks that touch different files and have no incomplete dependency.
- Every task cites its issue; #59 was created for image listing and removal.
- Commit after each task or logical group, with the issue number in the subject.
- Do not start a dependent issue until this plan is approved and merged.

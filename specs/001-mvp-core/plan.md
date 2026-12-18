# 🗺️ Implementation Plan: Phase 1 — MVP Core

**Branch**: `hp-003/phase-1-plan` (proposed) | **Date**: 8 December 2026 |
**Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `specs/001-mvp-core/spec.md`

## 📝 Summary

Phase 1 turns the CLI scaffold into a working FreeBSD jail manager: prepare a
host, pull an official FreeBSD base image, run a jail, inspect and enter it,
publish a port, then stop and remove it without residue.

The technical approach keeps the Cobra layer thin and puts every host
interaction behind a `CommandRunner` seam:

- a pure `internal/encode` codec, versioned with `encoding_version: 1`;
- an `internal/host` probe and setup service for the FreeBSD version check,
  datasets, loopback and `pf` anchor verification;
- an `internal/state` store with four versioned JSON files, atomic replacement,
  an append-only event log and an exclusive lock;
- adapters for ZFS, jails, networking and images, each a thin wrapper over
  `CommandRunner` with no business rules;
- `internal/lifecycle` services that own the run, ps, exec, stop, rm, pull and
  reconcile orchestration.

Every package, including adapters, targets 100% statement coverage, and the
behaviour is proven twice: golden-fixture unit tests on any platform, and a
`vmactions` or bhyve E2E run on a real FreeBSD 14.5 kernel.

## 🧰 Technical Context

**Language/Version**: Go 1.27.4, as declared in `go.mod`. The release binary is
built with `CGO_ENABLED=0`, so it is pure Go, links no C library and
cross-compiles to FreeBSD without a C toolchain. Test runs enable cgo because
the race detector requires it, so "no cgo" constrains the release build only.
There is no interpreted runtime on the target host.

**Primary Dependencies**: the Go standard library, `spf13/cobra` 1.8.1 and
`spf13/viper` 1.19.0, all already present. Phase 1 adds no new module
dependency: `syscall.Flock`, `archive/tar` over the base-system `xz -dc`,
`crypto/sha256` and `encoding/json` cover locking, extraction, checksums and
state. `pf` rules are
rendered by this project, not by a library.

**Storage**: OpenZFS datasets under `zfs.dataset` (default `zroot/azkaban`) for
images and jail clones, plus JSON state under `data_dir` (default
`/var/db/harry-potter`). No database, no daemon and no cgo in the release build.

**Testing**: `go test -race` with a fake `CommandRunner`, golden fixtures under
`testdata/`, a per-package 100% coverage gate, and E2E in a FreeBSD 14.5
environment. `vmactions/freebsd-vm@v1` runs amd64 E2E per pull request,
skipping the build, guest and suite for documentation-only changes while
reporting the required check as successful; CI cross-compiles for
`freebsd/arm64` and runs unit tests on the host architecture,
with the emulated or native arm64 runtime parity validation deferred to the
Phase 2 exit (#178), where the same complete Phase 2 acceptance checklist runs
on both architectures; a bhyve guest provides isolated amd64 E2E; one direct
hardware run happens at the phase exit.

**Target Platform**: FreeBSD `14.5-RELEASE` with any `-pN` patch level on
`amd64` and `arm64`, with ZFS and `pf` enabled. The reference host runs
`14.5-RELEASE-p5`.

**Project Type**: single-project CLI, rooted at `main.go` with `command/` and
`internal/`.

**Vocabulary**: cross-cutting FreeBSD, ZFS, firewall and Go terms are defined in
[GLOSSARY.md](../../GLOSSARY.md); the sections below use them without repeating
the definitions.

**Performance Goals**: a published port is reachable within 5 seconds of `run`
returning and refused within 5 seconds of `stop` or `rm` (SC-004); the default
stop timeout is 10 seconds; `host-setup` and a repeated `pull` of the same
digest are idempotent and change nothing on the second run (SC-005).

**Constraints**: root-privileged, no daemon, a pure-Go release build
(`CGO_ENABLED=0`), no shell interpolation of untrusted values, 100% statement
coverage per package excluding `main.go`, generated code and `osExecRunner`,
British English prose, and emoji headings at levels 1 to 3. State files are
`0600` in a `0700` directory. `/etc/jail.conf` is never edited; `/etc/pf.conf`
and `/etc/devfs.rules` are edited only by `host-setup` managed blocks after the
Phase 2 #177 amendment.

**Scale/Scope**: one host, one operator, tens of jails, small state, and no
concurrent orchestration beyond the state lock. Volumes, resource limits,
structured output and a daemon are out of scope.

## 🏛️ Constitution Check

*Gate: satisfied before Phase 0 research and re-checked after Phase 1 design.*

[.specify/memory/constitution.md](../../.specify/memory/constitution.md) now
holds a ratified constitution: version 1.2.0, ratified 2026-12-09. An earlier
draft of this section recorded that no ratified gate existed; that observation
no longer applies. This plan and [tasks.md](./tasks.md) were drafted before
ratification, so the gate is applied now, with no reordering of work required.

| Principle | Result |
| :--- | :--- |
| **I. Host Safety First** | `host-setup` is idempotent, supports `--dry-run` and never edits `/etc/pf.conf` (FR-006, FR-007, FR-008; Phase 2 #177 supersedes FR-006 for `host-setup` managed blocks in `/etc/pf.conf` and `/etc/devfs.rules`); redirects are written only inside the `harry-potter` anchor and a per-jail sub-anchor (FR-043, T026, T066); `stop` and `rm` release the address and rules with bounded retries (T057–T059); privileged E2E runs only on a file-backed pool in an isolated guest (T087). |
| **II. Every Host Interaction Behind a Testable Seam** | `CommandRunner`, `ZFSManager`, `JailManager`, `NetworkManager` and `StateStore` are defined before any user-story work (T005–T010); every `zfs`, `jail`, `jexec`, `jls` and `pfctl` call sits in an adapter and passes arguments separately (FR-060). |
| **III. Evidence Over Assertion (NON-NEGOTIABLE)** | The per-package coverage gate is in place before features (T001) and audited at the end (T092); each behaviour task carries failure-case tests; adapters replay fixtures stamped with release and command (T003, T020–T022, T091); E2E, including failure injection, is the source of truth (T087–T090). |
| **IV. Specification Before Implementation** | [spec.md](./spec.md) resolves OD-1 to OD-10 and this plan precedes the task list; scope is Phase 1 only; the Phase 1 addressing simplification is recorded as `Jail.network_mode` in [data-model.md](./data-model.md), with the Phase 4 migration path. |
| **V. Deterministic and Reversible Design** | State is JSON replaced atomically under a lock (T013); image identity is canonical in the store with escaped, versioned dataset names (T015, T085); the plan adds no `cgo` dependency, database or daemon. |
| **VI. Scripts and Programs Live in Files** | Build, install, uninstall and formatting are standalone POSIX `sh` programs under `scripts/` invoked by path; the coverage gate and E2E harness follow the same pattern (T001, T002, T087). No multi-line shell commands, programs or build-file fixtures are embedded in workflows, Makefile recipes or Go source; `make check-inline-programs` enforces this. |

The detailed working rules remain in [AGENTS.md](../../AGENTS.md),
[DEVELOPMENT.md](../../DEVELOPMENT.md), [SECURITY.md](../../SECURITY.md) and
[BRD.md](../../BRD.md); the constitution governs how the work is done, and the
table above records that this plan complies with it.

No principle is violated, so no complexity exception is recorded.

## 📁 Project Structure

### 📚 Documentation (this feature)

```text
specs/001-mvp-core/
├── plan.md              # This file
├── research.md          # Phase 0 output
├── data-model.md        # Phase 1 output
├── quickstart.md        # Phase 1 output
├── contracts/
│   ├── cli.md           # Command surface, flags and exit codes
│   ├── state.md         # JSON state schemas, locking and atomic writes
│   ├── internals.md     # CommandRunner and manager interfaces
│   └── encoding.md      # Dataset-name codec contract
└── tasks.md             # Phase 2 output (/speckit-tasks — not created here)
```

### 🧱 Source Code (repository root)

```text
main.go                      # Unchanged entry point
command/                     # Cobra wiring only: flags, args, output
├── root.go                  # Existing
├── host.go                  # New: hp host-setup
├── jail.go                  # Implement run, ps, exec, stop, rm
├── image.go                 # Implement pull, images, rmi
├── shorthands.go            # Delegate to the same services
└── version.go               # Existing

internal/
├── config/                  # Existing types, plus loopback/external NIC split
├── runner/                  # CommandRunner seam, osExecRunner and fake
├── host/                    # Version probe and host-setup service
├── encode/                  # Dataset-name codec and version
├── state/                   # Store, schemas, lock, events, atomic writes
├── zfs/                     # ZFS adapter
├── jail/                    # Domain types and the jail/jls/jexec adapter
├── network/                 # Address pool, lo1 and pf anchor adapter
├── image/                   # Mirror resolution, download, checksum, extraction
└── lifecycle/               # run, ps, exec, stop, rm, pull and reconcile services

e2e/                         # End-to-end scenarios and the FreeBSD harness
scripts/                     # POSIX programs invoked by the Makefile and CI
testdata/                    # Golden fixtures with provenance, per package
```

**Structure Decision**: a single Go module with thin `command/` wiring and
domain services under `internal/`. `internal/jail` already holds the long-term
domain types, so Phase 1 extends them rather than introducing parallel types.
Each adapter package owns exactly one host tool family, and
`internal/lifecycle` owns the orchestration that spans more than one adapter.
`scripts/` holds the POSIX `sh` programs for build, install, uninstall and
checks; the Makefile and CI invoke them by path.

## 🧭 Implementation Milestones

Milestones are ordered by dependency, not by issue number. The issue column
names the tracked work; sequencing and granularity are refined in `tasks.md`.

| Milestone | Scope | Main issues | Exit criteria |
| :--- | :--- | :--- | :--- |
| **M0 Foundations** | `CommandRunner` and fake, manager interfaces, state skeleton, fixture harness, config split | #4, #5, #6, #9 | Fake-runner and state tests pass with 100% coverage; config precedence is tested. |
| **M1 Host setup** | Version probe, datasets, `lo1`, anchor check, `--dry-run`, idempotency, ZFS and `pf` adapters | #3, #10, #11, #12, #33, #36 | `host-setup` twice on a 14.5 guest changes nothing; SC-009 passes. |
| **M2 Identity and images** | Codec, `encoding_version`, user properties, reconcile rename, image records, pull pipeline | #13, #14, #15, #16, #17, #18, #19 | Round-trip and rename tests pass; `pull freebsd:14.5-RELEASE` registers an image with `@base`. |
| **M3 Runtime** | Jail parameters, clone, addressing, `run` in both modes, `ps`, reconcile | #20, #21, #22, #23, #24, #30, #31, #32 | `run -d` returns a running jail; `entry-point` records the exit code; `ps` reflects the host. |
| **M4 Inspect and teardown** | `exec`, `stop`, `rm`, residue-free removal, crash recovery | #25, #26, #27, #28, #29 | SC-002, SC-003 and SC-007 pass. |
| **M5 Ports and image hygiene** | `-p`, `pf` redirects and lifecycle, `images`, `rmi` | #34, #35 | SC-004 passes; `rmi` refuses referenced images. |
| **M6 Hardening and phase exit** | E2E harness, failure injection, CI wiring, fixture stamps, coverage audit, as-built docs | #37, #38, #39, #40, #41, #42, #43, #44 | SC-001, SC-005, SC-006, SC-008 and SC-010 pass; the hardware run is recorded. |

Phase 2 work (#45 to #48, #57) is explicitly excluded.

## 🧪 Verification Strategy

- **Unit and adapter tests.** A fake `CommandRunner` records calls and replays
  golden fixtures. Fixtures are captured on `14.5-RELEASE-p5` amd64 and carry
  the FreeBSD version and the exact command that produced them.
- **Host version fixtures.** The captured probe output plus synthetic cases for
  a pending reboot, a userland-only patch, a major upgrade, an unsupported
  release and a custom kernel.
- **Codec tests.** Round-trip, collision freedom, malformed escapes, `.` and
  `..`,
  exactly the budget and one byte over, and rename idempotency.
- **State tests.** Atomic replacement, a crash between rename and directory
  `fsync`, a corrupt file, a newer schema, lock contention and an append-only
  event log.
- **Lifecycle tests.** Rollback after a failed clone, start and destroy,
  reconciliation of a jail removed outside the CLI, and `rm` of a partial
  record.
- **E2E.** `vmactions` on 14.5 with a file-backed pool and a test anchor;
  failure injection at every lifecycle stage; teardown verified with `jls`,
  `zfs list`, `ifconfig` and `pfctl -a harry-potter -sr`.
- **Coverage.** `make coverage` plus a per-package threshold check that fails
  below 100% for any non-excluded package.
- **Phase exit.** One direct run on the pinned 14.5 host validates the real NIC
  and LAN path.

## ⚠️ Risks and Mitigations

| Risk | Impact | Mitigation |
| :--- | :--- | :--- |
| `pf` rule text is the most fragile host interface | False E2E failures when the anchor reloads | Use per-jail sub-anchors, render rules deterministically, and review `pfctl` fixtures on a release change. |
| Entry-point exit codes without a daemon | Exit status lost when the process ends | Record the status from inside the jail to a file under the jail root, then reconcile; validate in a spike (R-7). |
| `lo1` aliases do not survive reboot | Jails unreachable after a reboot | Manage `cloned_interfaces` and `ifconfig_lo1_alias0` in a block in `/etc/rc.conf.d/netif` and apply them live (R-2). |
| `base.txz` extraction safety and speed | Path escape or a slow pull | Decompress with `xz -dc`, validate every entry before writing, and keep `tar -xpf` as the fallback; measured in R-9. |
| FreeBSD-only syscalls in tests on a non-FreeBSD host | Unit tests cannot race on the developer host | Keep host access behind `CommandRunner`; guard `syscall` use with build tags and cover it in E2E. |
| 100% coverage with thin adapters | Gate pressure to add meaningless tests | Exclude only `main.go`, generated code and `osExecRunner`; test adapters through fixtures and failure paths. |
| `vmactions` cannot exercise ZFS or `pf` | E2E proves the wrong thing | Prove the runner in a spike; fall back to a self-hosted 14.5 runner. |

## 🧾 Complexity Tracking

No constitution violations are claimed. The only deliberate complexity is the
adapter seam and the state lock, both required by FR-060 and FR-058 and both
justified above; no exception table entry is needed.

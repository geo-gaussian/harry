# 🗺️ Implementation Plan: Phase 3 — Operational Parity

**Branch**: `hp-338/phase-3-plan-tasks` | **Date**: 22 December 2026 |
**Spec**: [spec.md](./spec.md)

**Input**: Reviewed Phase 3 specification, BRD FR-14 to FR-19 and approved
OD-26 to OD-35.

## 📝 Summary

Phase 3 completes the operational CLI: full jail lifecycle, no-daemon
observability, shared structured output, persistent volumes and `VOLUME`,
resource limits, jail-to-image transfer, live build feedback and safe pruning.

The approach keeps `command/` thin and adds focused service packages behind
existing seams: `internal/format` (shared table/JSON/Go-template rendering),
`internal/volume` (ZFS-backed volumes and nullfs mounts), `internal/limits`
(validation and `rctl`/jail-parameter application), `internal/observe`
(logs, stats, events, system queries) and `internal/jailimage` (commit,
diff, export and import). `internal/lifecycle`, `internal/state`, `internal/zfs`,
`internal/jail` and `internal/image` are extended without replacing Phase 1/2
contracts. No daemon, cgo, database or new third-party module is introduced.

## 🧰 Technical Context

**Language/Version**: Go 1.27.4; standard library, `spf13/cobra` 1.8.1 and
`spf13/viper` 1.19.0 already present.

**Primary Dependencies**: Go standard library only for new behaviour; no new
module, daemon, container runtime or OCI dependency.

**Storage**: versioned JSON under `data_dir` (`jails.json` v2, `images.json`
v3, `volumes.json` v1, `builds.json`/`ports.json` v1 and append-only
`events.jsonl`), per-jail log files under `log_dir`, and ZFS datasets under
`<datasetRoot>` (`volumes/`, `layers/`, `potions/`, `jails/`, `build/`).

**Testing**: focused unit/adapter tests with fake seams and golden fixtures,
existing per-package 100% statement coverage gate, race-enabled tests, E2E
extension in `e2e/`, `make check-docker-compat`, spelling, link and file-length
checks.

**Target Platform**: FreeBSD 14.5-RELEASE `amd64` and `arm64` with ZFS and
`pf`; root-privileged mutations; generic development hosts cross-compile and
run unit tests.

**Project Type**: single-project CLI (`main.go`, `command/`, `internal/`).

**Performance Goals**: one-shot observability and limit operations are
synchronous host queries; build progress is streamed before each step completes;
no operation waits for a daemon.

**Constraints**: no daemon, no cgo, 100% coverage per package excluding
`main.go`, generated code and `osExecRunner`; functional Go/scripts ≤400 lines;
tests ≤800 lines; British English and emoji headings at levels 1–3; state
files `0600` in a `0700` directory; arguments passed separately; host paths
never mutated outside managed boundaries.

**Scale/Scope**: one host, one operator, local jails/images/volumes; VNET,
registry distribution, advanced builds and out-of-horizon daemon/OCI/GUI work
remain outside Phase 3.

## 🏛️ Constitution Check

*Gate: passed before Phase 0 and re-checked after Phase 1.*

| Principle | Result |
| :--- | :--- |
| I Host Safety First | Only managed datasets, jail mounts, `/var/run`/state and configured log directories are mutated; host bind ownership and unsupported propagation are rejected; privileged work stays in isolated FreeBSD guests. |
| II Testable Seams | New packages depend on existing `CommandRunner`/state/ZFS/jail interfaces and new narrow service interfaces; all host commands stay behind adapters. |
| III Evidence Over Assertion | Every changed package targets 100% coverage; adapter/failure fixtures and E2E scenarios accompany every feature; no claim without verified evidence. |
| IV Specification Before Implementation | Reviewed `spec.md`, this plan and `tasks.md` map all work to approved OD-26 to OD-35; no Phase 4+ features are pulled forward. |
| V Deterministic and Reversible | Image/layer identities remain deterministic; state schemas are versioned with v1/v2 migrations; cleanup reconciles interrupted operations; no daemon/database. |
| VI Programs in Files | New shell programs and fixtures are standalone files under `scripts/` and `testdata/`; workflows/Make recipes stay single-line invocations. |
| VII No Ticket, No Work | Planning ticket #338 and implementation tickets under #335 map one-to-one with `tasks.md`; branches/commits/PRs cite tickets. |
| VIII–X Epics, Verification, Traceability | Product tickets are direct children of #335 in the Phase 3 milestone; risk-proportional E2E and `Spec task`/requirements/dependencies are recorded. |
| XI Clean Phase House | Phase 3 closes with an audit, clean-host evidence and maintainer-approved carry-overs only; no incomplete item is ticked. |

No violation requires a complexity exception.

## 📁 Project Structure

### Documentation and design artefacts

```text
specs/003-operational-parity/
├── spec.md          # Approved specification
├── plan.md          # This plan
├── research.md      # Phase 0 decisions R-26..R-35
├── data-model.md    # Entities, schemas, transitions and validation
├── contracts/
│   ├── cli.md, format.md, progress.md   # Command, output and build-feedback contracts
│   ├── jailfile.md                      # Runtime-directive grammar, metadata, inheritance and cache contract
│   ├── state.md, internals.md           # Persistence and package seam contracts
│   └── lifecycle.md, observability.md, volumes.md, limits.md, transfer.md
├── quickstart.md    # Runnable validation scenarios
└── tasks.md         # Dependency-ordered implementation tasks
```

### Source changes

```text
command/
├── format.go, jail_lifecycle.go, observe.go, prune.go, jail_image.go
├── jail.go, jail_shorthands.go, system.go, system_shorthands.go
├── volume.go, run.go, image.go, build.go, root.go (wire handlers/flags)
internal/
├── format/          # New: shared table/JSON/template output
├── observe/         # New: logs, stats, events, df/info host queries
├── volume/          # New: volume records, mounts, reference protection
├── limits/          # New: validation and rctl/jail-parameter limits
├── jailimage/       # New: commit, diff, export, import and tar safety
├── lifecycle/       # Extend: create/start/restart/rename/pause/kill/cp/
│                    #         wait/attach/top/prune/stop signal and signals
├── state/           # Extend: jails v2, images v3, volumes v1, validation
├── jail/            # Extend: Config/health/mount/limit/attach adapters
├── zfs/             # Extend: volume datasets and snapshot/rename helpers
├── image/           # Extend: lookup/metadata helpers for jail-to-image
└── build/           # Extend: progress events, cache/warning live reporting
e2e/                 # Phase 3 scenarios, failure injection and residue checks
scripts/             # Phase-exit/quickstart/quality-check updates
```

**Structure Decision**: a single Go module with thin Cobra handlers; new
services own domain logic, while existing state, ZFS, jail and runner seams
remain the only host boundary. New packages stay independent enough for
parallel task ownership and package-level 100% coverage.

## 🧭 Implementation Milestones

| Milestone | Scope | Exit criteria |
| :--- | :--- | :--- |
| M0 Foundation | Domain/state schemas and migrations, format, limits, volume backend and runtime-directive parser/cache support | Setup/foundational tasks pass unit coverage and fixture tests; existing Phase 2 checks stay green. |
| M1 Lifecycle and observability | P1 lifecycle commands, stop signal semantics, logs/stats/events/df/info and system prune | US1, US2 and US8-independent paths pass E2E; no residue after failure injection. |
| M2 Structured output and volumes | Shared formatter integration, volumes/mounts/`--volumes-from`/`VOLUME`, limit integration | US3, US4 and US5 pass unit/contract/E2E evidence; JSON/template output stable. |
| M3 Jail image and directives | Commit/diff/export/import, directive inheritance/reporting and compatibility updates | US6/US7 and US9 docs pass; unsafe archives and interrupted operations roll back cleanly. |
| M4 Build feedback and exit | Live progress, quiet/progress modes, prune completion and final Phase 3 verification | US10 and SC-037 pass; clean-host amd64/arm64 exit evidence and docs audit complete. |

## 🧪 Verification Strategy

- Unit tests per package with fake state/ZFS/jail/runner seams; adapter fixtures
  replay real FreeBSD command output and error classes.
- Contract tests for every command flag, stdout/stderr stream, JSON/template
  schema, exit code, state mutation and failure rollback.
- E2E in `e2e/`: create/start/attach/cp/top/wait/stop/rename/pause/kill/remove,
  limits, volumes/mounts, logs/stats/events/df/info, commit/diff/export/import,
  runtime directives, build progress modes, pruning and residue assertions.
- Clean-host phase-exit run on amd64 and arm64 with identical checklist and
  recorded environment differences.
- `make check-spelling`, `check-docs`, `check-yaml-ext`, `check-docker-compat`,
  `check-file-length`, `check-inline-programs`, `check-pr-size`, `vet`,
  `check-windows`, `coverage-gate`, cross-builds and full E2E.

## ⚠️ Risks and Mitigations

| Risk | Mitigation |
| :--- | :--- |
| State schema changes corrupt existing jails/images | Versioned migrators read v1/v2, reject newer versions, write atomically and test crash/unknown versions. |
| Host mounts/volumes leak or delete data | Validate all paths before mutation, protect in-use references, roll back clones/mounts, exclude mounts from commit/export and never chown host paths. |
| Signal/attach/cp operations race a disappearing jail | Reconcile host facts under the state lock, use per-jail validation and bounded retries, and test interruption paths. |
| Structured output breaks existing scripts | Preserve table defaults; opt-in JSON/template; invalid formats fail before mutation; contract tests cover every surface. |
| Build progress corrupts stdout/secret output | Redacted bounded summaries, explicit stream/mode contract, raw JSON line records, quiet mode and closed-stream tests. |
| Unsafe archives or commit changes mutate images | Validate traversal/links/special files before publication; pause/snapshot failure leaves source unchanged; atomic tag registration. |
| Phase 3 implementation outgrows PR limits | One task per ticket × one PR; split by story and package boundaries; track dependencies and stop for maintainer review. |

## 📌 Complexity Tracking

No constitution violations are introduced; no complexity exceptions are required.

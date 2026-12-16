# 🗺️ Implementation Plan: Phase 2 — Declarative Builds and Layer Caching

**Branch**: `hp-097/phase-2-plan` | **Date**: 16 December 2026 |
**Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `specs/002-declarative-builds/spec.md`

## 📝 Summary

Phase 2 turns pulled FreeBSD base images into reproducible custom jail images
built from a Docker-compatible `Jailfile` or `Dockerfile`, with deterministic
ZFS layer caching, safe local `ADD`/`COPY`, the full `ENTRYPOINT`/`CMD`
composition matrix, tag/history/layer lifecycle and a clean-host `host-setup`
that owns its managed `/etc/pf.conf` and `/etc/devfs.rules` blocks.

The technical approach keeps `command/` thin and extends the Phase 1 seams:

- a pure `internal/jailfile` package for deterministic discovery, Docker/BSD
  profile resolution, parsing, validation, deferred-directive classification and
  runtime metadata/composition rules;
- an `internal/build` package for build planning, canonical hashing, archive and
  copy handling, ZFS layer creation, cache lookup, ephemeral build jails and
  failure cleanup behind existing `CommandRunner`/manager seams;
- versioned JSON state for image tags, layers, metadata and transient build
  transactions, with an atomic migration from Phase 1 `images.json`, and
  reconciliation of orphaned build resources;
- `internal/host` managed-block support with backups, `pfctl -nf` validation,
  rollback and confirmation, after the separately reviewed #177 constitution
  amendment;
- compatibility-reference and phase-exit updates, including the identical
  complete `amd64`/`arm64` parity run required by OD-18.

Every package, including adapters, targets 100% statement coverage, and Phase 2
behaviour is proven by unit/fixture tests plus expanded FreeBSD 14.5 E2E and
clean-host exit runs.

## 🧰 Technical Context

**Language/Version**: Go 1.27.4, as declared in `go.mod`. The release binary is
built with `CGO_ENABLED=0`; test runs enable cgo for the race detector. The
target has no Python, Perl or interpreted runtime.

**Primary Dependencies**: the Go standard library, `spf13/cobra` 1.8.1 and
`spf13/viper` 1.19.0, all already present. Phase 2 adds no third-party module:
tar extraction uses `archive/tar`, `compress/gzip` and `compress/bzip2`;
hashing uses `crypto/sha256`; mode parsing, symbolic `chmod` handling and
Dockerfile parsing are project code. `xz`/`zstd` extraction and remote `ADD`
are Phase 6.

**Storage**: OpenZFS datasets under `zfs.dataset` (default `zroot/azkaban`),
extended with `layers/` and `build/` alongside `potions/` and `jails/`, plus
versioned JSON state under `data_dir` (default `/var/db/harry-potter`). No
database, no daemon, no cgo.

**Testing**: `go test -race` with fake `CommandRunner`, golden fixtures under
`testdata/`, a per-package 100% coverage gate, `make check-docker-compat` and
`make check-file-length`, plus FreeBSD 14.5 E2E in `vmactions`/bhyve. Phase 2
adds parser/profile tables, hash/cache/failure tests, archive-safety and
modifier tests, and the identical complete acceptance checklist on `amd64` and
`arm64` at the phase exit.

**Target Platform**: FreeBSD `14.5-RELEASE` with any `-pN` patch level on
`amd64` and `arm64`, with ZFS and `pf` enabled. The reference amd64 host runs
`14.5-RELEASE-p5`.

**Project Type**: single-project CLI, rooted at `main.go` with `command/` and
`internal/`.

**Vocabulary**: cross-cutting FreeBSD, ZFS, firewall and Go terms are defined
in [GLOSSARY.md](../../GLOSSARY.md).

**Performance Goals**: cached rebuilds execute zero build instructions and
reuse every layer (SC-014); cache invalidation is positional (SC-015); phase
exit port reachability remains within the Phase 1 5-second bounds; no
performance claim is made for emulated arm64.

**Constraints**: root-privileged, no daemon, no cgo, no host shell
interpolation of untrusted values, 100% per-package coverage excluding only
`main.go`, generated code and `osExecRunner`, functional Go/scripts at most 400
lines and test files at most 800 lines, British English with emoji headings at
levels 1–3, state files `0600` in a `0700` directory, JSON atomic replacement.
All host tools remain behind `CommandRunner`/manager seams. The #177
constitution amendment must merge before managed-block writes are implemented.

**Scale/Scope**: one host, one operator, tens of images/layers/jails and small
build contexts. Remote registries, multi-stage builds, BuildKit modifiers,
remote caches and a daemon are out of scope (Phase 6 or later).

## 🏛️ Constitution Check

*Gate: satisfied before Phase 0 research and re-checked after Phase 1 design.*

[.specify/memory/constitution.md](../../.specify/memory/constitution.md) is
version 1.6.3. The #177 amendment changes Principle I and research decision
R-11 to permit only `host-setup` managed blocks, with backups, validation,
rollback and confirmation; that reviewed amendment is the first implementation
prerequisite and is not bypassed by this plan.

| Principle | Result |
| :--- | :--- |
| **I. Host Safety First** | Managed `pf.conf`/`devfs.rules` edits happen only after the #177 amendment, through backups, `pfctl -nf` validation, atomic replacement, rollback and confirmation; all other commands never edit those files and `pf` rules stay inside the `harry-potter` anchor. Build jail and working-clone cleanup is bounded and tested; privileged E2E stays in an isolated FreeBSD environment. |
| **II. Every Host Interaction Behind a Testable Seam** | Build-file discovery, parser, hashing, copy/archive handling and host-configuration logic stay in pure Go packages/services. `zfs`, `jail`, `jexec`, `jls`, `pfctl`, `devfs` and host file operations remain behind existing or new testable seams, with arguments passed separately and no shell interpolation. |
| **III. Evidence Over Assertion (NON-NEGOTIABLE)** | Every new/changed package meets 100% statement coverage; parser, hash, cache, archive-safety, modifier and failure tests are added with the feature; E2E and clean-host exit runs are the source of truth; compatibility rows move to `Supported` only with test/E2E evidence; unverified arm64 items block phase closure. |
| **IV. Specification Before Implementation** | [spec.md](./spec.md) resolves OD-11 to OD-25 and this reviewed plan precedes `tasks.md`. Scope stays in Phase 2; the #177 constitution amendment and Phase 1 spec/plan/tasks supersession note precede managed-block implementation; Phase 3/4/5/6 work is not pulled forward. |
| **V. Deterministic and Reversible Design** | Layer hashes include parent identity, resolved mode/profile, instruction, modifiers and selected content; image digest derives deterministically from the top layer chain; state is versioned JSON with atomic replacement and migration from Phase 1; dataset names remain derived, escaped and versioned; no cgo/database/daemon. |
| **VI. Scripts and Programs Live in Files** | New shell checks or phase-exit updates are standalone POSIX `sh` programs under `scripts/`, invoked by path; workflows and Make recipes stay single-command invocations, multi-line build-file fixtures live under package `testdata/`, and `make check-inline-programs` rejects inline programs and embedded shebangs. |
| **VII. No Ticket, No Work** | HP-097 (#194) reviewed this plan in #195; HP-098 (#196) tracks the task breakdown in `tasks.md`; implementation tasks map to Phase 2 milestone/epic #179; #177 and #178 remain tracked Phase 2 children. |

No principle is violated, so no complexity exception is recorded.

## 📁 Project Structure

### 📚 Documentation (this feature)

```text
specs/002-declarative-builds/
├── spec.md              # Approved Phase 2 specification
├── plan.md              # This file
├── research.md          # Phase 0 output
├── data-model.md        # Phase 1 output
├── quickstart.md        # Phase 1 output
├── contracts/
│   ├── cli.md           # Phase 2 command, flag, output and exit contract
│   ├── jailfile.md      # Discovery, profiles, grammar, warnings and composition
│   ├── build.md         # Hash, cache, layers, cleanup and build-jail contract
│   ├── state.md         # Schema v2, layers/tags/builds, migration and reconcile
│   └── internals.md     # Seams and interfaces for parser, build engine and host setup
└── tasks.md             # Phase 2 output (/speckit-tasks — not created here)
```

### 🧱 Source Code (repository root)

```text
main.go
command/
├── init.go              # New: hp init scaffolder
├── image.go             # Implement build, history, tag; flag helpers
├── shorthands.go        # Share RunE for build/history/tag with image commands
├── host.go              # host-setup confirmation/-y/-dry-run flags and output
├── run.go               # Runtime defaults from built images
├── images.go            # Extended images/rmi rendering
└── root.go              # Existing command wiring

internal/
├── jailfile/            # New: discovery, profiles, lexer/parser, validation,
│                        #      deferred classification, composition and metadata
├── build/               # New: planner, hashing, copy/ADD, layers, cache,
│                        #      build jails, cleanup and result rendering
├── host/                # Extend: managed blocks, backups, confirm, pf/devfs edits
├── lifecycle/           # Extend: tag/history/rmi, build/reconcile integration,
│                        #         image metadata and run defaults
├── state/               # Extend: images v2, layers, tags, builds, migrations
├── image/               # Extend: image lookup by tag/digest and built metadata
├── jail/                # Extend: metadata/command types, jail config/start helper
├── network/             # Extend: build address allocation/release seam
├── zfs/                 # Existing adapter; layer/work operations through Manager
└── config/              # Existing configuration defaults

e2e/                     # Phase 2 scenarios, harness and failure injection
scripts/                 # POSIX programs, including phase-exit/check updates
testdata/                # Golden fixtures with provenance, per package
```

**Structure Decision**: a single Go module with thin `command/` wiring and
domain packages under `internal/`. `internal/jailfile` is pure (no host I/O
except directory discovery through an injected filesystem seam), so Dockerfile
and profile behaviour is fully unit-testable on any platform. `internal/build`
owns orchestration across `jailfile`, `zfs`, `jail`, `network`, `state` and
`image`; adapters keep no business rules. Each package is split into focused
files to keep every functional file within the 400-line limit and tests within
800 lines; the state/encoding contracts continue to own dataset name derivation.

## 🧭 Implementation Milestones

Milestones are dependency-ordered; exact tasks and acceptance steps are created
by `/speckit-tasks` and mapped to the Phase 2 milestone/epic #179.

| Milestone | Scope | Main tickets | Exit criteria |
| :--- | :--- | :--- | :--- |
| **M0 Prerequisite** | Reviewed constitution amendment for Principle I/R-11; record the Phase 1 FR-006 supersession and obtain approval | #177 (amendment step) | Constitution amendment merged; no managed-block write implemented before it. |
| **M1 Syntax and profiles** | Deterministic discovery, Docker/BSD profiles, parser/validator, warnings/failures, `LABEL`/`MAINTAINER`, full `ENTRYPOINT`/`CMD` metadata/composition, `hp init` scaffolding | #45, #57 + new tasks | SC-011, SC-012, SC-024, SC-025, SC-026 unit coverage; parser/profile contract tests pass. |
| **M2 State and image lifecycle** | `images.json` v2 migration, layer/tag/build state, tag/history/rmi shared-layer logic, built image lookup/listing/run metadata | #48 + new tasks | State migration and lookup tests pass; SC-013/SC-017 and reference checks covered. |
| **M3 Build engine and cache** | Build planner, canonical hash, ZFS layer datasets, working clones, cache reuse/invalidation, `--no-cache`, copy/ADD archive safety/modifiers, failure cleanup, reconcile hooks | #46, #47 + new tasks | SC-014–SC-016, SC-021 and SC-023 pass in unit/fixture tests; no residue on failure/crash. |
| **M4 Build runtime and network** | Ephemeral build jail lifecycle, `RUN` shell/JSON forms, network-dependent `RUN`, ephemeral resolver config, build address lease and cleanup, visibility rules | #46 (runtime tasks) | Network-dependent build E2E passes; build jails never appear in `ps` and leave no host data in layers. |
| **M5 Host setup ownership (#177)** | Managed-block file seam, backups, validation, rollback, devfs ruleset selection, confirmation/`--dry-run`/`-y`, clean-host flow and docs | #177 | SC-018 and clean-host E2E pass; backups/rollback/confirmation covered. |
| **M6 Compatibility, verification and exit** | Update compatibility matrix/badges as features verify; expand quickstart/runbook/phase-exit; full E2E failure injection; identical complete amd64/arm64 parity run; as-built docs | #178, #143 enabler result + new tasks | SC-019, SC-020, SC-022, SC-023, SC-025 and SC-026 verified; phase-exit report includes side-by-side amd64/arm64 evidence and clean hosts. |

### 💻 Arm64 QEMU+Vagrant Enabler — HP-081 (#143)

HP-081 is brought back into Phase 2 as an early enabler for #178. Its one-day
spike evaluates a FreeBSD 14.5 arm64 guest using QEMU virtualization managed
through the Vagrant CLI with a reusable Vagrant box and checked-in Vagrantfile,
verifies SSH/rsync/root provisioning, box provenance/reset, `scripts/test-env.sh`,
ZFS, `jail`, `pf`, `lo1` and `hp` inside the emulated guest, and records whether
the complete Phase 2 acceptance checklist is practical under emulation. The
verdict creates a follow-up implementation ticket for a reproducible arm64
QEMU+Vagrant script/box/Vagrantfile and phase-exit integration if viable;
direct QEMU without Vagrant is only a fallback if the integration is
impractical, and native arm64/Graviton is the fallback if emulation is too slow
or unavailable. HP-081 enables the environment and does not replace the
identical complete checklist or the #178 blocking evidence gate; emulation
remains functional parity only, not performance or timing. Schedule it early
enough to inform M6.

Compatibility docs already merged in Phase 2 planning (#188/#191); implementation
updates rows as each feature becomes `Supported`, keeping the README badge and
`make check-docker-compat` green with each change. File-length refactors
#186/#187 remain separate process work outside the Phase 2 milestone/epic.

## 🧪 Verification Strategy

- **Parser/profile tables.** Table-driven tests for discovery precedence,
  case-insensitive deterministic ordering without filesystem order, mode
  classification, flags, strict Docker/BSD differences and every supported
  instruction/modifier form, including warning/skip and Phase 6 failure lines.
- **Runtime composition tests.** Every row of the Docker `ENTRYPOINT`/`CMD`
  matrix, shell/exec forms, runtime arguments, inherited `CMD` reset,
  no-command error, `SHELL`, `WORKDIR`, `USER`, `ENV`, `LABEL`/`MAINTAINER`.
- **Hash/cache tests.** Canonical hash vectors per profile and instruction,
  `--exclude` stability, archive/raw-content inputs, positional invalidation,
  `--no-cache`, cache hit skipping execution, profile/skip cache separation and
  failure cleanup; golden content fixtures remain separate reviewed captures.
- **Archive/copy safety tests.** Traversal paths, escaping links, special files,
  corrupt/unsupported compression, decompression bounds, ownership/mode profiles,
  `--chown` database resolution and symbolic/octal `--chmod`.
- **Adapter/state tests.** State schema v1→v2 migration, corrupt/newer schemas,
  atomic writes, lock contention, layer/tag reference counting, build-record
  reconciliation, ZFS layer/dataset fixture replay and error classification.
- **Build-network tests.** Ephemeral resolver configuration is created for the
  build jail, never enters a layer/state and is removed on failure; a
  network-dependent `RUN` succeeds on a cache miss and is skipped on a hit.
- **Host-setup tests.** Managed-block insertion/conflict/rollback/backups,
  unused devfs ruleset number selection, `pfctl -nf` failure, devfs reload,
  prompt/decline/non-TTY/`--dry-run`/`-y`/`--yes` and clean-host behaviour.
- **E2E.** Expand the isolated FreeBSD 14.5 harness: `init`, discovery/modes,
  `build`, cache hits/invalidation, failure injection, all directives/modifiers,
  `LABEL`/`MAINTAINER`, `ENTRYPOINT`/`CMD`, warnings/failures, tags/history/rmi,
  built-image lifecycle, ports, clean-host `host-setup`, teardown and residue
  assertions.
- **Coverage and gates.** 100% per-package coverage including adapters;
  `make check-spelling`, `check-docs`, `check-yaml-ext`, `check-windows`,
  `check-docker-compat`, `check-file-length`, `vet` and race tests.
- **Phase exit.** One direct amd64 hardware run and one native/emulated arm64 run
  using the identical complete Phase 2 checklist from clean hosts, with
  side-by-side evidence and expected architecture-specific differences; any
  unverified item blocks phase closure.

## ⚠️ Risks and Mitigations

| Risk | Impact | Mitigation |
| :--- | :--- | :--- |
| ZFS clone/dependency chains for layers become hard to clean | Busy-dataset or orphan residue; shared layer deletion fails | Keep layer dataset/snapshot naming deterministic; record every layer and active build transaction; delete in dependency-aware order with bounded retries; cover crash/failure injection; reconcile orphan working clones. |
| `--no-cache` re-execution produces different filesystem output under the same instruction-based layer key | Content-addressed collision or stale layer surprise | Validate the deterministic hash contract, compare rebuilt content against an existing immutable layer before publishing, fail clearly without state mutation on divergence, and document/cover the behaviour; originals remain immutable. |
| `images.json` schema migration loses Phase 1 image state | Existing pulled images disappear or become unusable | Read v1 and v2, migrate to v2 atomically only on write/state operation with an event, preserve all old fields/datasets, test crash/unknown-version paths and fresh installs. |
| Dockerfile grammar/profile drift breaks unchanged Dockerfiles | Compatibility claims become false; users edit files | Encode supported grammar/forms and profile differences in `contracts/jailfile.md`; table-test every supported form; keep strict Docker mode exact; reject deferred syntax with phase, not silent acceptance; update compatibility matrix with evidence. |
| Build jail network/DNS leaks host resolver data into layers | Host-specific state in image or stale config | Use ephemeral build-jail configuration excluded from snapshots; verify with layer-content checks and E2E; document shared-stack reachability and Phase 6 network controls. |
| Managed `pf.conf`/`devfs.rules` edits lock out SSH or conflict with operator state | Host becomes unreachable | Only implement after #177 amendment; delimited blocks, one backup, pre-validation with `pfctl -nf`, atomic replacement, restore on failure, interactive confirmation, non-TTY refusal and isolated E2E/rollback tests. |
| Emulated arm64 run is slow or hides a parity gap | False parity claim or phase delay | HP-081 (#143) evaluates a local QEMU+Vagrant arm64 box/Vagrantfile runner early and records feasibility/time; fall back to direct QEMU only if Vagrant integration is impractical or native arm64/Graviton if emulation is unsuitable, run the identical complete checklist, record environment/expected differences and block closure on any unverified item. |
| Phase 2 scope grows beyond review/estimate capacity | Large PRs and schedule slip | Keep task/PR granularity within the size guide and file limits; update compatibility rows per feature; re-estimate after tasks and update the committed milestone date transparently. |
| Untrusted context/archives or modifiers cause host/image escapes | Path traversal, privilege bits or unexpected ownership | Validate all archive entries before writing, enforce decompression bounds, reject escaping/special entries by profile, resolve users/groups against image databases, keep host operations behind seams and never interpolate content into shells. |

## 🧾 Complexity Tracking

No constitution violations are claimed. The deliberate complexity is the
existing adapter seam plus the new pure parser/build packages, versioned state
migration and managed-block file seam; each is required by the specification
and the constitution. No exception table entry is needed.

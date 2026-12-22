# ✅ Tasks: Phase 2 — Declarative Builds and Layer Caching

**Input**: Design documents from `specs/002-declarative-builds/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md),
[research.md](./research.md), [data-model.md](./data-model.md),
[contracts/](./contracts/) and [quickstart.md](./quickstart.md).

**Tests**: every task that changes executable behaviour includes its focused
test task for new/changed behaviour and failure cases. Documentation-only work
has no test task.

**Organisation**: tasks are grouped by user story (respecting dependency order;
US8 precedes US2 because build-file selection is required before a build can
run). Every task cites the Phase 2 milestone/epic issue it implements; new
implementation issues were created while generating this list because the
expanded scope had no tickets.

**Task-breakdown ticket**: HP-098 (#196).

## 🧰 Phase 1: Setup (Shared Infrastructure)

**Purpose**: the governance prerequisite that blocks managed host-configuration
writes and the Phase 2 implementation baseline.

- [x] T001 Complete the reviewed `/speckit-constitution` amendment for
      Principle I/R-11 and record the Phase 1 FR-006 supersession in
      `.specify/memory/constitution.md`, `specs/001-mvp-core/research.md`,
      `specs/001-mvp-core/spec.md`, `specs/001-mvp-core/plan.md` and
      `specs/001-mvp-core/tasks.md` (#177)

## 🧱 Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: shared domain types, state schema, event helpers, seams and fakes
that block every user story.

**⚠️ Critical**: T001 must merge before any managed-block write; T002–T009 must
complete before story work.

- [x] T002 Extend `internal/jail/types.go` and add validation helpers with
      tests in `internal/jail/types_test.go`, citing `data-model.md`
      `CommandSpec.form`, `CommandSpec.args`, `CommandSpec.command`,
      `ImageConfig.env`, `ImageConfig.expose`, `ImageConfig.workdir`,
      `ImageConfig.user`, `ImageConfig.user_id`, `ImageConfig.group_id`,
      `ImageConfig.shell`, `ImageConfig.entrypoint`, `ImageConfig.cmd`,
      `ImageConfig.labels`, `ImageConfig.maintainer`,
      `ImageExtension.kind`, `ImageExtension.base_image`,
      `ImageExtension.layers`, `ImageExtension.config`, `Layer.identity`,
      `Layer.parent`, `Layer.mode`, `Layer.instruction`, `Layer.dataset`,
      `Layer.snapshot`, `Layer.size_bytes`, `Layer.created_at`,
      `Layer.skipped`, `Layer.skip_phase`, `BuildRecord.id`,
      `BuildRecord.source_path`, `BuildRecord.mode`, `BuildRecord.step`,
      `BuildRecord.parent`, `BuildRecord.working_dataset`,
      `BuildRecord.staging_snapshot`, `BuildRecord.jail_name`,
      `BuildRecord.jail_config_path`, `BuildRecord.address`,
      `BuildRecord.started_at` and `BuildRecord.updated_at` (#198, #199)
- [x] T003 [P] Create pure `internal/jailfile` package types, error classes,
      `Directory` seam and test stubs in `internal/jailfile/types.go`,
      `errors.go` and `types_test.go` (#45, #197)
- [x] T004 [P] Create `internal/build` package options/result types and
      `Service`, `ContextReader`, `ArchiveHandler`, `BuildJail`,
      `LayerPublisher` interfaces in `internal/build/build.go` and
      `interfaces.go`, following `contracts/internals.md` (#46, #203)
- [x] T005 Extend `internal/state` `Store`, document constants and file store
      with `images.json` v2 and `builds.json` v1 load/save/validation in
      `internal/state/store.go`, `internal/state/files.go` and
      `internal/state/filestore.go`, citing `data-model.md`
      `images.json`/`layers` rules and `contracts/state.md` (#199)
- [x] T006 Implement read-v1/write-v2 image schema migration with atomic
      replacement and `state.migrate` event in `internal/state/migrate.go` and
      tests in `internal/state/migrate_test.go`, citing `contracts/state.md`
      Migration table (#199)
- [x] T007 [P] Extend `internal/zfs` `Manager` with snapshot existence/list
      operations in `internal/zfs/zfs.go`, `internal/zfs/adapter.go`,
      `internal/zfs/zfs_test.go` and `internal/zfs/adapter_test.go`, with
      fixture replay under `testdata/zfs/` (#46, #47)
- [x] T008 [P] Add build/image/state event action constants and safe detail
      helpers in `internal/state/events.go` and `events_test.go`, citing
      `data-model.md` `events.jsonl` and `contracts/build.md` events (#199)
- [ ] T009 [P] Add reusable fakes for build, jailfile, state and ZFS seams in
      `internal/build/fake_test.go`, `internal/jailfile/fake_test.go` and
      `internal/state/fake_test.go`, covering the `contracts/internals.md`
      interfaces (#45, #199, #203)

**Checkpoint**: the state/domain model and seams compile with unit tests green;
stories can now proceed.

## 🧾 Phase 3: User Story 1 — Scaffold and validate a Jailfile (Priority: P1)

**Goal**: `hp init` writes the starter and the pure parser/validator rejects
malformed or deferred syntax before any host work.

**Independent Test**: run `hp init` in an empty directory, check content and
overwrite refusal; pass malformed/unknown/Phase 6 cases and confirm line/reason
errors without state mutation.

- [x] T010 [P] [US1] Add `hp init` tests for starter content, overwrite
      refusal, case-insensitive variants, `--force`, invalid arguments and 100%
      coverage in `command/init_test.go` and `command/shorthands_test.go` (#57)
- [x] T011 [P] [US1] Add lexer/parser table and fuzz-safe tests for every
      supported instruction/form/modifier, quoting/escaping/continuation and
      line-number errors in `internal/jailfile/parser_test.go` (#45)
- [x] T012 [US1] Implement the embedded commented starter template and
      `hp init [--force]` command in `command/init.go` and register it in
      `command/root.go`, following `contracts/cli.md` (#57)
- [x] T013 [P] [US1] Implement the UTF-8 lexer/scanner with comments, blank
      lines, continuation, case-insensitive instruction names and original
      source lines in `internal/jailfile/lexer.go` (#45)
- [x] T014 [US1] Implement parser AST/grammar for `FROM`, `RUN`, `COPY`, `ADD`,
      `ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`,
      `ENTRYPOINT`, `CMD`, modifiers and shell/JSON forms in
      `internal/jailfile/parser.go` (#45)
- [x] T015 [US1] Implement validation, line/reason errors, known deferred
      standalone warning/skip classification and structural Phase 6 rejection
      in `internal/jailfile/validate.go` and `warnings.go` (#45, #197)
- [x] T016 [US1] Add validation/failure tests for unknown instructions, bad
      argument counts, malformed JSON/labels, missing/duplicate `FROM`,
      modifiers and no-mutation guarantees in
      `internal/jailfile/validate_test.go` (#45)
- [x] T017 [US1] Verify `hp init`/parser packages meet 100% statement coverage
      with `go test -race -cover ./command ./internal/jailfile` and update
      `docs/docker-compatibility.md` init/parser evidence rows with the
      corresponding compatibility check in the same change (#57, #45)

**Checkpoint**: starter and parser/validation are independently usable and
tested.

## 🧭 Phase 4: User Story 8 — Bring a Dockerfile or choose a build profile (Priority: P2)

**Goal**: discover build files deterministically, classify Docker/BSD modes,
honour explicit mode flags and apply deferred warning/failure policy.

**Independent Test**: mixed-case/precedence directories, explicit `-f`, strict
mode flags and deferred syntax produce the exact selected path/mode and
warning/error behaviour.

**Dependency note**: US8 runs before US2 because every build selects a file and
profile; priority labels remain as in the specification.

- [x] T018 [P] [US8] Add discovery/profile/warning contract tests for
      precedence, case variants, canonical/byte-wise ordering independent of
      directory order, missing `-f`, mode suffixes, flag conflicts and deferred
      syntax in `internal/jailfile/discovery_test.go`, `profile_test.go` and
      `warnings_test.go` (#197)
- [x] T019 [P] [US8] Implement ASCII case-folding, deterministic candidate
      scanning/sorting, multiple-variant warning and selected path/mode
      reporting in `internal/jailfile/discovery.go` (#197)
- [x] T020 [US8] Implement Docker/BSD mode classification, source/destination
      profile validation helpers, ownership/permission/archive profile policy
      and extension boundary in `internal/jailfile/profile.go`, following
      `contracts/jailfile.md` (#197, #200)
- [x] T021 [US8] Integrate `--strict-docker-mode`/`--strict-bsd-mode` mutual
      exclusion, build-file selection and mode reporting into the build
      command surface in `command/image.go` and `command/shorthands.go`, with
      tests in `command/image_test.go` and `command/shorthands_test.go` (#197)
- [x] T022 [US8] Implement deferred standalone warning/skip summary versus
      structural/modifier Phase 6 failure policy integration and tests in
      `internal/jailfile/warnings.go`, `warnings_test.go`,
      `internal/build/result_test.go` and `command/build_test.go` (#197, #45)
- [ ] T023 [US8] Add profile-matrix tests proving strict Docker vs BSD path,
      ownership, permission, special-bit and archive behaviour and shared
      grammar/runtime/warning results in `internal/jailfile/profile_test.go`
      and `internal/build/profile_test.go` (#197, #200)

**Checkpoint**: discovery/profiles/flags and warning/failure classification
work independently with exact output contract.

## 🏗️ Phase 5: User Story 2 — Build and run a cached custom image (Priority: P1)

**Goal**: build deterministic ZFS layers, reuse cache hits, invalidate positional
changes, clean failures, and run built images with full metadata/composition.

**Independent Test**: build a tagged image, repeat unchanged for cache hits,
change a copied/modifier/selected file for positional rebuild, run it through
the Phase 1 lifecycle and inject failures with zero residue.

- [x] T024 [P] [US2] Add canonical hash/digest vector tests for parent/profile/
      instruction/forms/modifiers/skip/content/archive inputs and exclusions in
      `internal/build/hash_test.go` (#47)
- [x] T025 [P] [US2] Add cache/invalidation/`--no-cache` collision and failure
      cleanup tests in `internal/build/cache_test.go` and
      `internal/build/engine_test.go` (#46, #47)
- [x] T026 [P] [US2] Add metadata/composition/effective-command tests for every
      Docker `ENTRYPOINT`/`CMD` matrix row, inheritance/reset, shell and
      no-command failure in `internal/jailfile/compose_test.go` and
      `internal/jail/composition_test.go` (#198)
- [x] T027 [P] [US2] Add ZFS layer publication/working-clone/fixture replay and
      cleanup failure tests in `internal/build/layers_test.go` and
      `internal/zfs/layers_test.go` (#46, #101)
- [x] T028 [US2] Implement canonical layer hash/digest and image digest
      derivation in `internal/build/hash.go` and `internal/build/digest.go`,
      following `contracts/build.md` R-23 and `data-model.md`
      `Layer.identity`, `Layer.parent`, `Layer.mode` (#47)
- [x] T029 [US2] Implement working-clone creation, layer snapshot/rename
      publication, ZFS properties, dataset parent preparation and cleanup in
      `internal/build/layers.go` and `internal/build/cleanup.go`, citing
      `data-model.md` `Layer.dataset`, `Layer.snapshot`,
      `Layer.size_bytes`, `Layer.created_at` and `contracts/build.md` (#46, #177)
- [x] T030 [US2] Implement build planner and execution service with lock,
      parse/validate-before-mutation, metadata reconstruction on cache hits,
      image/tag registration only on success and event recording in
      `internal/build/plan.go`, `internal/build/engine.go` and
      `internal/build/events.go` (#46, #47, #199)
- [x] T031 [US2] Implement cache lookup, positional invalidation and
      `--no-cache` rebuild/compare/conflict semantics in
      `internal/build/cache.go` and `cache_test.go`, following
      `contracts/build.md` R-24 and `data-model.md` `Layer.skipped`/
      `Layer.skip_phase` (#47)
- [x] T032 [US2] Implement basic context `COPY` (files/directories/symlinks)
      into the working clone with profile path checks in
      `internal/build/context.go` and `internal/build/copy.go` (#46, #200)
- [x] T033 [US2] Implement image metadata composition and effective command
      resolution in `internal/jailfile/compose.go` and
      `internal/jail/metadata.go`, citing `data-model.md`
      `ImageConfig.entrypoint`, `ImageConfig.cmd`, `ImageConfig.shell`,
      `ImageConfig.workdir`, `ImageConfig.env`, `ImageConfig.user`,
      `ImageConfig.user_id`, `ImageConfig.group_id`, `ImageConfig.expose`,
      `ImageConfig.labels`, `ImageConfig.maintainer` (#198)
- [x] T034 [US2] Integrate build command/RunE, flags/output/root checks and
      selected-path/mode/warnings/built identity rendering in
      `command/image.go`, `command/shorthands.go` and `command/build_test.go`
      (#46, #197)
- [x] T035 [US2] Apply built-image runtime metadata and full command matrix to
      `jail.Params`, jail config/start helper and `hp run` in
      `internal/jail/config.go`, `internal/jail/manager.go`,
      `internal/lifecycle/run.go` and `command/run.go` (#198, #48)
- [x] T036 [US2] Extend `internal/jail`/`jail.Adapter` build-jail seam and
      config rendering for shell/JSON `RUN`, env/workdir/user and bounded
      output/exit handling in `internal/jail/build.go` and `internal/jail/adapter.go`
      (#203)
- [x] T037 [US2] Wire `internal/build` to the build-jail seam, layer publisher,
      copy/cache/state/events and image metadata, with unit integration tests
      and 100% package coverage in `internal/build/engine.go` and
      `internal/build/engine_test.go` (#46, #47, #198, #203)
- [x] T038 [US2] Implement `hp build` failure/interruption cleanup, completed
      layer retention and `ErrLayerConflict` paths and test them in
      `internal/build/cleanup_test.go` and `internal/build/cache_test.go`
      (#46, #47, #199)
- [ ] T039 [US2] Verify Phase 2 build/cache unit and fixture suites meet 100%
      package coverage and update `docs/docker-compatibility.md` build/cache/
      `ENTRYPOINT`/`CMD` evidence rows with `make check-docker-compat` (#47, #202)

**Checkpoint**: a tagged image builds, rebuilds from cache, invalidates
positionally, cleans failures and runs with correct runtime metadata.

## 🏷️ Phase 6: User Story 3 — Inspect, add tags and remove built images (Priority: P2)

**Goal**: tag aliases, safe history, shared-layer tag/image removal and
built-image lifecycle integration.

**Independent Test**: build/tag/history/list/remove a multi-tag image, run a
built image, share layers across images, and verify refusal/shared behaviour and
zero residue.

- [x] T040 [P] [US3] Add tag/history/rmi/lookup/shared-layer/dependent-image
      tests in `internal/lifecycle/images_test.go`, `internal/image/lookup_test.go`
      and `command/images_test.go` (#48)
- [x] T041 [P] [US3] Add built-image `run`/omitted-tag/alias lifecycle and
      `ps`/`exec`/`stop`/`rm` integration tests in
      `internal/lifecycle/run_test.go` and `command/run_test.go` (#48)
- [x] T042 [US3] Implement built-reference tag normalisation and digest/tag
      lookup in `internal/image/identity.go` and `internal/image/lookup.go` (#48)
- [x] T043 [US3] Implement `hp tag` alias creation/move/idempotence and state
      lock/root checks in `internal/lifecycle/images.go` and
      `command/image.go`/`command/shorthands.go` (#48, #199)
- [x] T044 [US3] Implement read-only redacted `hp history` ordered chain table
      in `internal/lifecycle/history.go` and `command/image.go` (#48)
- [x] T045 [US3] Implement shared tag/layer reference checks, reverse-order
      unreachable-layer removal and `rmi` refusal/error output in
      `internal/lifecycle/images.go` and `internal/build/layers.go` (#48, #199)
- [x] T046 [US3] Extend `hp images` listing and built-image display rows in
      `internal/lifecycle/images.go` and `command/images.go` (#48)
- [x] T047 [US3] Verify built-image lifecycle/tag/history/removal tests in
      `internal/lifecycle/images_test.go`, `internal/image/lookup_test.go` and
      `command/images_test.go` meet 100% package coverage and update
      compatibility evidence rows (#48, #202)

**Checkpoint**: provenance, tags, listing, removal and built-image lifecycle
work without destroying shared layers.

## 🛡️ Phase 7: User Story 4 — Prepare a clean host with one command (Priority: P2)

**Goal**: `host-setup` owns managed `/etc/pf.conf` and `/etc/devfs.rules`
blocks with backups, validation, rollback, confirmation and clean-host
readiness.

**Independent Test**: start from a clean host, run dry-run/prompt/decline/non-TTY
and `-y`, verify idempotence/backups/rollback/SSH and run full Phase 2 flow
without manual host edits.

- [x] T048 [P] [US4] Add managed-block/confirmation/devfs/pf validation/rollback
      tests in `internal/host/setup_test.go`, `internal/host/managed_test.go`,
      `internal/host/pf_test.go` and `command/host_test.go` (#177)
- [x] T049 [US4] Extend `host-setup` dataset planning/creation with idempotent
      `layers` and `build` datasets in `internal/host/setup.go` (#177)
- [x] T050 [US4] Implement the managed-file seam with delimited blocks, single
      `<path>.pre-harry-potter` backup, atomic replacement and restore-or-remove
      rollback in `internal/host/managed.go` (#177)
- [x] T051 [US4] Implement `/etc/pf.conf` managed-block plan, `pfctl -nf`
      validation, atomic write, `pfctl -f` reload and restore in
      `internal/host/pf.go` and `internal/network/pf.go` (#177)
- [x] T052 [US4] Implement `/etc/devfs.rules` `[harry-potter=N]` reuse/unused
      number selection, managed block, backup and devfs reload in
      `internal/host/devfs.go` (#177)
- [x] T053 [US4] Implement confirmation/terminal/dry-run/decline/`-y`/`--yes`
      and `--force` option handling in `internal/host/setup.go` and
      `command/host.go`, preserving `checks`/`changes`/`warnings` output (#177)
- [x] T054 [US4] Add host-setup integration coverage and update compatibility/
      operator guidance for no manual `pf`/`devfs` edits with 100% package
      coverage (#177, #202)

**Checkpoint**: clean-host preparation works idempotently with safe confirmation
and rollback, without manual host edits.

## 🚀 Phase 8: User Story 5 — Verify the Phase 2 exit on amd64 and arm64 (Priority: P2)

**Goal**: expand E2E/failure injection and prove the identical complete Phase 2
acceptance checklist on clean amd64 and arm64 environments.

**Independent Test**: run the full clean-host checklist on both architectures,
record side-by-side evidence, expected differences and zero residue; HP-081
determines the emulated arm64 runner if viable.

- [x] T055 [US5] Execute HP-081 QEMU+Vagrant arm64 spike per its updated DoD,
      record findings/verdict in [Discussion #142](https://github.com/geo-gaussian/harry-potter/discussions/142),
      archive evidence under
      `docs/spikes/hp-081.md` and protected `spike/HP-081` tag, and create the
      follow-up environment implementation ticket (#143)
- [x] T056 [P] [US5] Add Phase 2 E2E scenarios for init/discovery/modes/flags,
      build/cache/invalidation, directives/modifiers, labels, command matrix,
      deferred warnings/failures, tags/history/rmi and built-image lifecycle in
      `e2e/quickstart_test.go` and new `e2e/build_test.go` (#201)
- [x] T057 [P] [US5] Add E2E failure injection/crash recovery for working
      clones, snapshots, build jails, resolver/network, host-setup rollback and
      interrupted builds in `e2e/build_failure_test.go` and
      `e2e/failure_test.go` (#201)
- [x] T058 [US5] Implement the chosen HP-081 arm64 runner integration (standalone
      script under `scripts/`, reusable box/Vagrantfile or recorded fallback)
      and document it in `docs/test-host.md` and `DEVELOPMENT.md` (#143, #178, #201)
- [x] T059 [US5] Update `scripts/phase-exit.sh`, `docs/test-host.md` and
      `specs/001-mvp-core/quickstart.md` for the clean-host Phase 2 flow without
      manual `prepare` edits and for the identical amd64/arm64 checklist (#177,
      #178, #201)
- [x] T060 [US5] Run the identical complete Phase 2 acceptance checklist from
      clean hosts on pinned amd64 and FreeBSD 14.5 arm64 (native or HP-081
      emulated), verify expected architecture differences and record
      commands/outputs/exit codes/results side by side in
      `specs/002-declarative-builds/quickstart.md` Phase 2 exit report (#178)
- [x] T061 [US5] Update Phase 1 `OD-4`/verification text and Phase 2
      Verification Environments with the verified amd64/arm64 coverage and
      blocker status in `specs/001-mvp-core/spec.md` and
      `specs/002-declarative-builds/spec.md` (#178)
- [ ] T062 [US5] Verify every Phase 2 compatibility row has unit/E2E evidence
      and the README badge matches, run `make check-docker-compat`, and record
      arm64/amd64 evidence links in the exit report (#178, #202)

**Checkpoint**: E2E and clean-host proof are complete on both architectures; no
required item is unverified.

## 🧩 Phase 9: User Story 6 — Use familiar Docker build directives and modifiers (Priority: P2)

**Goal**: implement the extended Dockerfile directives/modifiers and profile
ownership/permission/archive semantics.

**Independent Test**: build/run a context exercising `WORKDIR`, `USER`, `SHELL`,
`LABEL`, `MAINTAINER`, local/tar `ADD`, `--chown`, octal/symbolic `--chmod` and
`--exclude`; verify metadata, metadata filesystem effects, cache exclusion,
archive safety and explicit failures.

- [ ] T063 [P] [US6] Add directive/modifier/ownership/permission/archive tests
      for `WORKDIR`/`USER`/`SHELL`/`LABEL`/`MAINTAINER` and profile semantics in
      `internal/jailfile/directives_test.go` and `internal/build/modifiers_test.go`
      (#198, #200)
- [x] T064 [P] [US6] Add archive/copy safety and failure tests for traversal,
      escaping links, special files, corrupt/over-limit archives, compression
      detection and modifier validation in `internal/build/archive_test.go` and
      `internal/build/context_test.go` (#200)
- [ ] T065 [US6] Implement `WORKDIR` directory creation/relative destination,
      `USER` image database resolution, `SHELL` metadata and `LABEL`/
      `MAINTAINER` metadata application through `internal/jailfile/compose.go`,
      `internal/jail/users.go` and `internal/build/engine.go` (#198)
- [x] T066 [US6] Implement context reader canonical digest and safe copy
      resolution including profile path rules in `internal/build/context.go`,
      `internal/build/copy.go` and `internal/build/hash.go` (#200, #47)
- [x] T067 [US6] Implement `ADD` content detection, uncompressed/gzip/bzip2
      extraction, merge/conflict rules, decompression bounds and unsafe-entry
      rejection in `internal/build/archive.go` and `internal/build/archive_test.go`
      (#200)
- [ ] T068 [US6] Implement `--chown` name/numeric resolution, octal/symbolic
      `--chmod` parser/application, repeated `filepath.Match` `--exclude`
      omission and layer-hash impact in `internal/build/modifiers.go` and
      `internal/build/modifiers_test.go` (#198, #200)
- [x] T069 [US6] Apply Docker/BSD ownership, permission, implicit setuid/setgid
      stripping and explicit special-bit warning behaviour across copy/ADD in
      `internal/build/copy.go`, `archive.go` and `internal/build/profile.go`
      (#197, #200)
- [x] T070 [US6] Wire directive/modifier behaviour into build execution, run
      jail environment/workdir/user and history redaction with integration
      tests in `internal/build/engine.go`, `internal/jail/config.go` and
      `internal/lifecycle/history.go` (#198, #200, #203)
- [x] T071 [US6] Verify all extended directive/modifier packages meet 100%
      statement coverage and update compatibility evidence rows in
      `docs/docker-compatibility.md` with `make check-docker-compat` (#198, #200)

**Checkpoint**: the extended Dockerfile subset works, is deterministic and
fails safely on invalid/unsafe input.

## 📊 Phase 10: User Story 7 — Track Docker compatibility honestly (Priority: P3)

**Goal**: keep the compatibility reference, README badges and user/developer docs
current and evidence-backed.

**Independent Test**: `docs/docker-compatibility.md` rows and README badge agree
with implemented/verified features, `make check-docker-compat` passes, quickstart
examples run, and no manual host prerequisites remain.

- [x] T072 [P] [US7] Update `docs/docker-compatibility.md` statuses/notes and
      README compatibility badge counts as each Phase 2 feature verifies, and
      run `make check-docker-compat` (#202)
- [x] T073 [P] [US7] Update `README.md`, `ARCHITECTURE.md`, `DEVELOPMENT.md`,
      `docs/index.md` and `docs/test-host.md` for the implemented Phase 2
      interface, modes, warnings and clean-host workflow (#202)
- [x] T074 [P] [US7] Update Jailfile syntax reference/CLI examples and
      quickstart validation inputs in `docs/`/`specs/002-declarative-builds/quickstart.md`
      and run documented examples through acceptance tests (#202, #49, #50, #51)
- [x] T075 [US7] Update Phase 2 exit report evidence links (issues/tags/releases,
      never expiring workflow artefacts) and ensure OD-4/verification text and
      release close-out material match verified coverage
      (`specs/002-declarative-builds/quickstart.md`, `specs/001-mvp-core/spec.md`)
      (#178, #202)
- [x] T076 [US7] Run documentation audit (links, commands, versions, claims,
      scope, process, hosts, style) and all `make check-spelling`/`make check-docs`/
      `make check-yaml-ext`/`make check-file-length`/`make check-docker-compat`
      gates (#202)

**Checkpoint**: compatibility and documentation claims are fully backed by
evidence and checks pass.

## 🧹 Final Phase: Polish and Cross-Cutting Concerns

**Purpose**: final verification across all stories, compatibility, safety and
the Phase 2 exit.

- [ ] T077 [P] Run full repository gates (`make check-fmt`, `make vet`,
      `make test`, `make coverage-gate`, `make check-windows`,
      `make check-spelling`, `make check-docs`, `make check-yaml-ext`,
      `make check-file-length`, `make check-docker-compat`) and split/refactor any
      new file exceeding the file-length limits without extending the baseline
      (#196, #179)
- [ ] T078 [P] Perform final security/safety review of untrusted Jailfile/
      context/archive paths, host managed blocks, build-jail network/resolver
      cleanliness and secret/ENV redaction across `internal/`, `command/`,
      `scripts/` and `docs/` (#177, #197, #200, #203)
- [ ] T079 Run the complete `quickstart.md` Phase 2 scenarios and the identical
      amd64/arm64 clean-host exit checklist, confirm zero residue, verify
      `make audit-tickets`, and update issue/PR evidence before phase review
      (#178, #201, #202)
- [ ] T080 Verify every Phase 2 milestone issue is under epic #179 in
      `scripts/quality-checks/ticket-audit.sh`, all implementation tickets cite their tasks,
      compatibility rows have evidence and the Phase 2 exit checklist in
      `specs/002-declarative-builds/tasks.md` is complete; hand remaining
      follow-ups to tickets rather than reopening closed ones (#179, #196)

---

## 🔗 Dependencies & Execution Order

### 🧱 Phase Dependencies

- **Setup (Phase 1, T001)**: blocks managed-block implementation; complete and
  merge the #177 constitution amendment first.
- **Foundational (Phase 2, T002–T009)**: blocks all user stories.
- **US1 (T010–T017)**: starts after Foundational; parser/init prerequisite for
  US8/US2.
- **US8 (T018–T023)**: starts after US1; build-file selection/profile/flags
  prerequisite for US2. It is placed before US2 for dependency clarity even
  though its story priority is P2.
- **US2 (T024–T039)**: starts after US1 + US8 + foundational state/seams; core
  build/cache/run slice.
- **US3 (T040–T047)**: starts after US2; tag/history/removal lifecycle.
- **US4 (T048–T054)**: starts after T001 (constitution amendment) and host/
  state seams; independent of build-engine stories after foundational.
- **US5 (T055–T062)**: HP-081 spike can start after planning; exit checklist
  tasks start after US2/US3/US4/US6 + appropriate E2E expansions.
- **US6 (T063–T071)**: starts after US2 engine/parser/copy scaffolding; extends
  directives/modifiers/profile behaviour.
- **US7 (T072–T076)**: updates compatibility/docs as features verify and before
  exit; final audit after all stories.
- **Polish (T077–T080)**: after all desired stories and exit tasks.

### 🧩 Story Dependencies

- **US1**: only Foundational; delivers `init` and parser/validator.
- **US8**: depends on US1 parser and Foundational; delivers discovery/profiles/
  flags/warnings; enables US2.
- **US2**: depends on US1 + US8 + Foundational state/ZFS/build seams; delivers
  build engine/cache/run; prerequisite for US3/US6 integration and US5 E2E.
- **US3**: depends on US2 state/image/build layer services; independently
  testable with a built image.
- **US4**: depends on T001 and host/state seams; independently testable on a
  clean FreeBSD host.
- **US5**: depends on US2/US3/US4/US6 for complete coverage; HP-081 is an early
  enabler; #178 remains blocking on both architecture runs.
- **US6**: depends on US1 parser/US2 engine; independently testable via the
  extended directive/modifier context.
- **US7**: depends on feature evidence from preceding stories; its checks are
  re-run after every change.

### ⚡ Parallel Opportunities

- T003/T004/T007/T008/T009 foundational tasks use separate files and can run
  in parallel after T002.
- T010/T011 tests and T013 lexer creation are able to run in parallel within US1;
  T018/T019/T023 discovery/profile tests and implementation are able to run in parallel
  with non-overlapping files.
- T024–T027 tests can run in parallel before T028–T038 implementation; T032,
  T033, T036, T037 touch separate files where marked `[P]`.
- T040/T041 tests are parallel; T048/T049 tests and T051/T052 managed-file
  pieces can run in parallel after T050.
- T056/T057 E2E tests, T063/T064 directive/archive tests, and T072–T075 doc
  tasks are able to run in parallel with separate files.
- T077/T078 final gates/security review are independent.

## 🧪 Parallel Example: User Story 2

```text
Task: "Add canonical hash/digest vector tests in internal/build/hash_test.go"
Task: "Add cache/invalidation/--no-cache tests in internal/build/cache_test.go"
Task: "Add metadata/composition tests in internal/jailfile/compose_test.go"
Task: "Add ZFS layer publication/fixture tests in internal/build/layers_test.go"
```

## 🧱 Implementation Strategy

### 🥇 MVP / First Increment

1. Complete T001–T009 (constitution amendment, types, state schema/seams,
   migration, ZFS/state/build fakes).
2. Implement US1 (T010–T017) and US8 (T018–T023) to establish `hp init`,
   discovery/profile selection and parser validation.
3. Implement US2 (T024–T039) core build/cache/run slice; validate independently
   with unit/fixture tests, then E2E (T056).
4. Add US3 tag/history/removal and US6 extended directives/modifiers to
   complete the Docker-compatible build surface.
5. Implement US4 clean-host `host-setup` after T001, then US5 full E2E and
   amd64/arm64 parity exit (with HP-081 result), and US7 documentation/
   compatibility closure.
6. Run Polish gates T077–T080; stop before implementation if any required
   evidence or test gate fails.

### 📦 Incremental Delivery Rules

- Split PRs by task/ticket and keep each within the repository size/line
  guidelines; never mix fixture captures with behaviour changes.
- Add focused tests with each executable behaviour and preserve 100%
  per-package coverage.
- Update compatibility evidence and docs only for verified behaviour; never mark
  a row `Supported` without unit/E2E/hardware evidence.
- Preserve existing Phase 1 behaviour, state and host safety throughout.

# ✅ Tasks: Phase 3 — Operational Parity

**Input**: Design documents from `specs/003-operational-parity/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/) and [quickstart.md](./quickstart.md).

**Tests**: every executable task includes focused unit/adapter tests and relevant failure cases; documentation-only work has no test task.

**Organisation**: tasks follow dependency order by user story. One task maps to exactly one ticket; implementation tickets are #339 to #372 under parent epic #335. Planning ticket: HP-338 (#338).

## Phase 1: Setup (Shared Infrastructure)

**Goal**: Project structure, schema, formatter and limit foundations.

- [x] T001 Extend Phase 3 domain types and state schema migrations — files: internal/jail/types.go, internal/state/files.go, internal/state/store.go, internal/state/migrate.go and package tests; requirements: FR-133, FR-135, FR-136, FR-137, FR-138, FR-139, FR-153, FR-156; ticket: #339; depends on: none
- [x] T002 [P] Add the volumes state schema and validation wiring — files: internal/state/volumes.go, internal/state/store.go, internal/state/files.go and package tests; requirements: FR-148, FR-149, FR-151, FR-172; ticket: #340; depends on: T001
- [x] T003 [P] Add the shared structured-output formatter — files: internal/format/ and package tests; requirements: FR-163, FR-164, FR-165, FR-166, FR-167; ticket: #341; depends on: none
- [x] T004 [P] Add the resource-limit validation and controller adapter — files: internal/limits/ and package tests; requirements: FR-153, FR-154, FR-155, FR-156; ticket: #342; depends on: T001

## Phase 2: Foundational (Blocking Prerequisites)

**Goal**: Runtime-directive parser/hash support that blocks volume and directive stories.

- [x] T005 [P] Extend Jailfile parsing metadata and hashing for runtime directives — files: internal/jailfile/, internal/build/hash.go, internal/build/cache.go and package tests; requirements: FR-135, FR-136, FR-137, FR-138, FR-139; ticket: #343; depends on: T001

## Phase 3: User Story 1 — Manage the complete jail lifecycle (Priority: P1)

**Goal**: US1 creates, controls, copies, attaches, waits, stops, prunes and removes jails with STOPSIGNAL support.

- [x] T006 Implement shared create/run provisioning and create start restart lifecycle operations — files: internal/lifecycle/create.go, internal/lifecycle/start.go, internal/lifecycle/run.go, command/jail_lifecycle.go, command/run.go, command/jail.go, command/jail_shorthands.go and tests; requirements: FR-122, FR-123, FR-124, FR-134, US1; ticket: #344; depends on: T001
- [x] T007 Implement rename pause unpause kill and wait operations — files: internal/lifecycle/rename.go, internal/lifecycle/pause.go, internal/lifecycle/kill.go, internal/lifecycle/wait.go, command/jail_lifecycle.go and tests; requirements: FR-125, FR-126, FR-127, FR-129, FR-134, US1; ticket: #345; depends on: T001, T006
- [x] T008 Implement cp attach and top jail operations — files: internal/lifecycle/copy.go, internal/lifecycle/attach.go, internal/lifecycle/top.go, internal/jail/ and command/jail_lifecycle.go with tests; requirements: FR-128, FR-130, FR-131, FR-134, US1; ticket: #346; depends on: T001, T006
- [x] T009 Implement stop signals timeouts and jail pruning — files: internal/lifecycle/stop.go, internal/lifecycle/prune.go, internal/jail/config.go, command/jail_lifecycle.go and tests; requirements: FR-132, FR-133, FR-134, FR-136, US1; ticket: #347; depends on: T001, T005, T006
- [x] T010 Add lifecycle E2E failure and residue coverage — files: e2e/lifecycle_test.go, e2e/harness_test.go and test fixtures; requirements: FR-122, FR-123, FR-124, FR-125, FR-126, FR-127, FR-128, FR-129, FR-130, FR-131, FR-132, FR-133, FR-134, FR-168, SC-027, SC-028, US1; ticket: #348; depends on: T006, T007, T008, T009

## Phase 4: User Story 2 — Observe jails and the host without a daemon (Priority: P1)

**Goal**: US2 delivers logs, stats, events, df/info and synchronous host-query failure handling.

- [x] T011 Implement jail log capture and the logs command — files: internal/observe/logs.go, internal/jail/logs.go, internal/state/logs.go, command/observe.go and tests; requirements: FR-140, FR-141, FR-147, US2; ticket: #349; depends on: T001, T003
- [x] T012 Implement stats and system events queries — files: internal/observe/stats.go, internal/observe/events.go, command/observe.go, command/system.go and tests; requirements: FR-142, FR-143, FR-147, US2; ticket: #350; depends on: T001, T003
- [x] T013 Implement system df and system info queries — files: internal/observe/system.go, internal/zfs/, command/observe.go, command/system.go and tests; requirements: FR-144, FR-145, FR-147, US2; ticket: #351; depends on: T001, T003
- [x] T014 Add observability E2E and host-query failure coverage — files: e2e/observe_test.go and fixtures; requirements: FR-140, FR-141, FR-142, FR-143, FR-144, FR-145, FR-146, FR-147, FR-168, SC-029, US2; ticket: #352; depends on: T011, T012, T013

## Phase 5: User Story 3 — Consume consistent structured output (Priority: P1)

**Goal**: US3 integrates shared table/JSON/Go-template output and verifies image metadata exposure.

- [x] T015 Integrate structured output across listing, inspection and port-listing commands — files: command/format.go, command/jail.go, command/ps.go, command/images.go, command/image.go, command/system.go, command/system_shorthands.go, command/volume.go and tests; requirements: FR-139, FR-163, FR-164, FR-165, FR-166, FR-167, US3; ticket: #353; depends on: T003
- [ ] T016 Add structured-output contract and E2E coverage — files: command/format_test.go, e2e/format_test.go and fixtures; requirements: FR-139, FR-163, FR-164, FR-165, FR-166, FR-167, FR-168, SC-030, US3; ticket: #354; depends on: T015

## Phase 6: User Story 4 — Use persistent volumes and VOLUME declarations (Priority: P1)

**Goal**: US4 delivers volume lifecycle, mounts, `--volumes-from`, image `VOLUME`, reference protection and cleanup.

- [ ] T017 Implement volume CRUD and management commands — files: internal/volume/, internal/zfs/, command/volume.go, command/volume_shorthands.go and tests; requirements: FR-148, FR-149, FR-152, FR-172, US4; ticket: #355; depends on: T002, T003
- [ ] T018 Implement volume cleanup pruning and reference protection — files: internal/volume/prune.go, internal/volume/references.go, command/volume.go and tests; requirements: FR-151, FR-152, US4; ticket: #356; depends on: T017
- [ ] T019 Implement volume mounts --volumes-from and image VOLUME application — files: internal/volume/mounts.go, internal/build/execute.go, internal/lifecycle/run.go, command/run.go and tests; requirements: FR-135, FR-150, FR-152, FR-172, US4; ticket: #357; depends on: T005, T006, T017
- [ ] T020 Add volume and mount E2E failure cleanup coverage — files: e2e/volumes_test.go and fixtures; requirements: FR-135, FR-148, FR-149, FR-150, FR-151, FR-152, FR-172, FR-168, SC-031, US4; ticket: #358; depends on: T017, T018, T019

## Phase 7: User Story 5 — Enforce and update resource limits (Priority: P2)

**Goal**: US5 validates, applies, updates and reports CPU/memory/process limits and clears them cleanly.

- [ ] T021 Apply resource limits in create run and update — files: internal/lifecycle/limits.go, internal/limits/, command/jail_lifecycle.go, command/run.go, command/jail.go and tests; requirements: FR-153, FR-154, FR-155, FR-156, US5; ticket: #359; depends on: T001, T004, T006
- [ ] T022 Add limit inspection and failure coverage — files: command/format.go, internal/lifecycle/ps.go, e2e/limits_test.go and tests; requirements: FR-153, FR-154, FR-155, FR-156, FR-168, SC-032, US5; ticket: #360; depends on: T015, T021

## Phase 8: User Story 6 — Turn jail state into images and back (Priority: P2)

**Goal**: US6 delivers commit, diff, export and safe archive import with the Phase 2 identity model.

- [ ] T023 Implement commit and diff jail-to-image operations — files: internal/jailimage/commit.go, internal/jailimage/diff.go, command/jail_image.go and tests; requirements: FR-157, FR-158, FR-159, FR-162, US6; ticket: #361; depends on: T001, T005, T015
- [ ] T024 Implement export and import with safe archive handling — files: internal/jailimage/export.go, internal/jailimage/import.go, command/jail_image.go and tests; requirements: FR-158, FR-160, FR-161, FR-162, US6; ticket: #362; depends on: T001, T005, T023
- [ ] T025 Add jail-to-image E2E and failure coverage — files: e2e/jail_image_test.go and fixtures; requirements: FR-157, FR-158, FR-159, FR-160, FR-161, FR-162, FR-168, SC-033, US6; ticket: #363; depends on: T023, T024

## Phase 9: User Story 7 — Report healthcheck metadata without a daemon (Priority: P2)

**Goal**: US7 delivers runtime-directive inheritance, reporting and validation for VOLUME/STOPSIGNAL/HEALTHCHECK.

- [ ] T026 Integrate runtime-directive metadata inheritance and inspection — files: internal/jailfile/compose.go, internal/jail/metadata.go, command/image.go, command/format.go and tests; requirements: FR-135, FR-136, FR-137, FR-138, FR-139, FR-166, US7; ticket: #364; depends on: T005, T015
- [ ] T027 Add runtime-directive E2E and compatibility coverage — files: e2e/directives_test.go, docs/docker-compatibility.md and tests; requirements: FR-135, FR-136, FR-137, FR-138, FR-139, FR-168, SC-034, US7; ticket: #365; depends on: T026

## Phase 10: User Story 8 — Reclaim unused resources safely (Priority: P2)

**Goal**: US8 delivers image/system prune, filters, confirmation and in-use protection across resource types.

- [ ] T028 Implement image and system combined prune commands — files: internal/observe/prune.go, internal/lifecycle/prune.go, command/prune.go, command/image.go, command/system.go and tests; requirements: FR-146, FR-147, FR-151, US8; ticket: #366; depends on: T009, T013, T018
- [ ] T029 Add prune E2E and protection failure coverage — files: e2e/prune_test.go and fixtures; requirements: FR-146, FR-147, FR-151, FR-168, SC-035, US8; ticket: #367; depends on: T028

## Phase 11: User Story 10 — Follow build progress live (Priority: P2)

**Goal**: US10 delivers Docker-style live build progress, cache/warning feedback, quiet and all progress modes.

- [ ] T030 Stream live build progress cache decisions and warnings — files: internal/build/progress.go, internal/build/session.go, internal/build/execute.go, command/build.go and tests; requirements: FR-173, FR-174, FR-177, US10; ticket: #368; depends on: T005
- [ ] T031 Implement quiet and progress output modes — files: command/build.go, internal/build/progress.go, internal/build/render.go and tests; requirements: FR-175, FR-176, FR-177, US10; ticket: #369; depends on: T030
- [ ] T032 Add build-progress E2E and output contract coverage — files: command/build_test.go, e2e/build_output_test.go and tests; requirements: FR-173, FR-174, FR-175, FR-176, FR-177, FR-168, SC-037, US10; ticket: #370; depends on: T030, T031

## Phase 12: User Story 9 — Verify the Phase 3 exit (Priority: P3)

**Goal**: US9 delivers compatibility/user documentation and identical clean-host Phase 3 exit evidence.

- [ ] T033 Update Phase 3 compatibility and user documentation — files: docs/docker-compatibility.md, README.md, docs/cli-reference.md, docs/test-host.md, specs/003-operational-parity/quickstart.md; requirements: FR-170, US9; ticket: #371; depends on: T010, T014, T016, T020, T022, T025, T027, T029, T032
- [ ] T034 Add Phase 3 exit verification and clean-host evidence — files: e2e/, docs/test-host.md, scripts/phase-exit.sh and specs/003-operational-parity/quickstart.md; requirements: FR-171, FR-168, FR-169, SC-036, US9; ticket: #372; depends on: T033

## 🔗 Dependencies and Execution Order

- **Setup (Phase 1)** can start immediately; T002, T004 and T005 depend on T001; T003 is independent. After T001, T002–T005 may run in parallel.
- **Foundational (Phase 2)**: T005 blocks US4/US7 directive and volume cache work; complete it before T019/T023/T026/T030.
- **US1 (T006–T010)**, **US2 (T011–T014)** and **US3 (T015–T016)** can proceed once their setup/foundational dependencies pass; they are independent of each other apart from shared format/state foundations.
- **US4 (T017–T020)** depends on T002/T003/T005/T006; **US5 (T021–T022)** depends on T001/T004/T006 and T015 for inspection; **US6 (T023–T025)** depends on T001/T005/T015 and T023 before T024.
- **US7 (T026–T027)** depends on T005/T015; **US8 (T028–T029)** depends on T009/T013/T018; **US10 (T030–T032)** depends on T005 and T030 before T031.
- **US9 (T033–T034)** depends on all implementation stories; T034 requires T033 and records final Phase 3 exit evidence.

## ⚡ Parallel Opportunities

- T002–T005 can run in parallel after T001 as their files are separate.
- T011, T012 and T013 touch separate observe files and can proceed in parallel after T001/T003, subject to shared command-file coordination.
- Test tasks T010, T014, T016, T020, T022, T025, T027, T029 and T032 can be scheduled as soon as their story implementations are available, and cannot run in parallel with each other when sharing e2e fixtures.

## 🧭 Implementation Strategy

1. Complete Setup and Foundational tasks, with unit/adapter coverage green and existing Phase 2 checks unchanged.
2. Deliver P1 stories US1–US4 as independent vertical increments; run their E2E scenarios and re-check compatibility docs after each merge.
3. Deliver P2 stories US5–US8 and US10, then complete US9 documentation and the identical amd64/arm64 clean-host Phase 3 exit verification.
4. Never tick an unfinished task or close a ticket early; keep each PR within review limits and cite its ticket and requirements.

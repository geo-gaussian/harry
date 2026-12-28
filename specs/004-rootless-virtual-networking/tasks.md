# ✅ Tasks: Phase 4 — Rootless Privilege Separation and Virtual Networking

<!-- cspell:ignore Xucred -->

**Input**: Design documents from `specs/004-rootless-virtual-networking/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/) and [quickstart.md](./quickstart.md).

**Tests**: every executable task includes focused unit/contract tests and relevant failure cases; documentation-only and governance tasks have no unit test task.

**Organisation**: tasks are grouped by user story and dependency order. One task maps to exactly one ticket; implementation tickets are **#553–#590**, **#626–#627** and existing **#532** for T032 under parent epic **#528**. Planning ticket: HP-551 (#551); Phase 4 typed jail capability amendment: HP-625 (#625).

## Phase 1: Setup (Shared Infrastructure)

**Goal**: Establish helper protocol and configuration foundations.

- [x] T001 Implement typed helper protocol frames, strict request/response envelopes, stream/cancel frames, bounds and stable error mapping, citing data-model.md Frame, Request.kind, Request.protocol, Request.id, Request.operation, Request.params, Response.kind, Response.protocol, Response.id, Response.ok, Response.result, Response.error, StreamFrame.kind, StreamFrame.protocol, StreamFrame.id, StreamFrame.stream, StreamFrame.channel, StreamFrame.seq, StreamFrame.data, StreamFrame.eof, CancelFrame.kind, CancelFrame.protocol, CancelFrame.id and CancelFrame.stream — files: internal/helper/protocol/, package tests; requirements: FR-180, FR-181, OD-41, SC-039; ticket: #553; depends on: none
- [x] T002 [P] Implement the nested kebab-case configuration schema, defaults, strict YAML map parsing, HARRY_* underscore overrides and validation for data-model.md UserConfig.paths.state, UserConfig.paths.log, UserConfig.zfs.dataset, UserConfig.network.jail.interface, UserConfig.network.jail.cidr, UserConfig.network.published-interface, UserConfig.stop.timeout and UserConfig.images.mirror, retaining temporary Go-only aliases until command cutover — files: internal/config/, package tests; requirements: FR-187, FR-188, US2, SC-040; ticket: #554; depends on: none

## Phase 2: Foundational (Blocking Prerequisites)

**Goal**: Build the helper core required by all user stories.

- [x] T003 [P] Implement strict root-only helper policy loading, account/path validation and defaults for data-model.md HelperPolicy.version, HelperPolicy.socket.path, HelperPolicy.socket.group, HelperPolicy.socket.mode, HelperPolicy.state.dir, HelperPolicy.state.audit_log, HelperPolicy.state.max_audit_bytes, HelperPolicy.policy.allowed_users, HelperPolicy.policy.allowed_groups, HelperPolicy.managed.datasets, HelperPolicy.managed.host_files, HelperPolicy.managed.runtime_dirs, HelperPolicy.managed.network_cidrs, HelperPolicy.managed.published_interfaces, HelperPolicy.limits.max_connections, HelperPolicy.limits.max_control_bytes, HelperPolicy.limits.max_stream_bytes, HelperPolicy.limits.unary_timeout and HelperPolicy.limits.stream_idle_timeout, with the embedded policy template — files: internal/helper/policy.go, internal/helper/templates/potter.yaml.in, tests; requirements: FR-179, FR-181, FR-182, FR-186, OD-36, OD-41; ticket: #555; depends on: none
- [x] T004 Read FreeBSD peer credentials with GetsockoptXucred and authorise callers against the root-owned allowlist and socket policy — files: internal/helper/auth.go, tests; requirements: FR-179, FR-186, OD-36, SC-039; ticket: #556; depends on: T003
- [x] T005 Implement os.Root/openat managed-root confinement, path/symlink/special-file rejection and the credential-dropped bind/copy source probe — files: internal/helper/confine.go, internal/helper/probe.go, tests; requirements: FR-181, FR-182, FR-186, OD-41, SC-039; ticket: #557; depends on: T003
- [x] T006 Implement atomic locked helper state and validation for data-model.md OwnershipRecord.id, OwnershipRecord.kind, OwnershipRecord.name, OwnershipRecord.owner_uid, OwnershipRecord.parent_id, OwnershipRecord.state, OwnershipRecord.created_at, OwnershipRecord.updated_at, AddressLease.network_id, AddressLease.address, AddressLease.prefix_len, AddressLease.owner_uid, AddressLease.resource_kind, AddressLease.resource_id, AddressLease.allocated_at, PortLease.host_ip, PortLease.host_port, PortLease.protocol, PortLease.jail_ip, PortLease.jail_port, PortLease.owner_uid, PortLease.jail_id, PortLease.allocated_at, OperationJournal.id, OperationJournal.operation, OperationJournal.owner_uid, OperationJournal.resource_id, OperationJournal.phase, OperationJournal.sentinels, OperationJournal.started_at, OperationJournal.updated_at, AuditRecord.schema_version, AuditRecord.timestamp, AuditRecord.request_id, AuditRecord.peer_uid, AuditRecord.peer_gid, AuditRecord.operation, AuditRecord.outcome, AuditRecord.error_code, AuditRecord.resource_id, AuditRecord.detail, plus bounded rotation and recovery primitives — files: internal/helper/state.go, internal/helper/leases.go, internal/helper/journal.go, internal/helper/audit.go, tests; requirements: FR-184, FR-186, FR-197, US6, SC-039, SC-043; ticket: #558; depends on: T003
- [ ] T007 Implement the root helper Unix-socket server, active/stale-socket checks, connection limits, peer authentication, strict dispatch, deadlines and cancellation — files: internal/helper/server.go, internal/helper/dispatch.go, tests; requirements: FR-178, FR-180, FR-185, FR-186, OD-36, OD-41, SC-038; ticket: #559; depends on: T001, T003, T004, T006
- [ ] T008 Implement the CLI helper client for unary requests, bounded streams, cancellation, fail-closed socket/version errors and verified descriptor passing — files: internal/helper/client.go, internal/helper/stream.go, tests; requirements: FR-178, FR-180, FR-185, OD-36, OD-41, SC-038; ticket: #560; depends on: T001, T007
- [ ] T009 Implement the closed typed operation registry and shared ownership, lease, journal, lock and stream framing helpers for domain handlers — files: internal/helper/ops/framework.go, internal/helper/ops/registry.go, tests; requirements: FR-181, FR-183, FR-184, FR-197, OD-41; ticket: #561; depends on: T004, T005, T006, T007

## Phase 3: User Story 1 — Bootstrap the helper and operate harry without root (Priority: P1)

**Goal**: US1 delivers potter bootstrap, rootless CLI operation and fail-closed helper execution for Phases 1–3.

- [ ] T010 [US1] Implement root-only harry helper setup, the hidden foreground serve entry point, embedded potter rc.d/policy installation, state/runtime directory creation, service lifecycle and safe recovery — files: command/helper.go, main.go, internal/helper/bootstrap.go, internal/helper/service.go, internal/helper/templates/, tests; requirements: FR-178, FR-185, FR-186, US1, OD-36, SC-038; ticket: #562; depends on: T003, T007, T008
- [ ] T011 [US1] Implement typed host.probe/setup and ZFS operations with helper-owned path confinement plus helper-backed host and ZFS adapters — files: internal/helper/ops/host.go, internal/helper/ops/zfs.go, internal/helper/client_host.go, internal/helper/client_zfs.go, tests; requirements: FR-181, FR-182, FR-183, FR-186, US1, SC-038; ticket: #563; depends on: T005, T006, T009
- [ ] T012 [US1] Implement typed image.materialize/remove/commit/diff/export/import operations with confined archive streams and helper-backed image/jailimage clients — files: internal/helper/ops/image.go, internal/helper/client_image.go, internal/image/, internal/jailimage/, tests; requirements: FR-181, FR-182, FR-183, FR-186, US1, SC-038; ticket: #564; depends on: T008, T009, T011
- [ ] T013 [US1] Implement typed build.prepare/apply operations and helper-backed working-tree/context/apply seams for confined build data streams — files: internal/helper/ops/build.go, internal/helper/client_build.go, internal/build/, tests; requirements: FR-181, FR-182, FR-183, FR-186, US1, SC-038; ticket: #565; depends on: T008, T009, T011
- [ ] T014 [US1] Implement typed build.run/publish/cleanup operations, helper runtime build-jail config and resolver handling, and helper-backed build session cleanup — files: internal/helper/ops/build_jail.go, internal/helper/client_build_jail.go, internal/build/, internal/jail/, tests; requirements: FR-181, FR-183, FR-186, FR-191, US1, SC-038; ticket: #566; depends on: T013
- [ ] T015 [US1] Implement typed jail.list/start/stop/remove/exec/attach/copy/top/rename/pause/unpause/wait/prune operations, helper-owned jail config and log descriptors, and helper-backed jail/lifecycle seams — files: internal/helper/ops/jail.go, internal/helper/client_jail.go, internal/jail/, internal/lifecycle/, tests; requirements: FR-181, FR-182, FR-183, FR-186, FR-197, US1, SC-038; ticket: #567; depends on: T008, T009, T011
- [ ] T016 [US1] Implement typed volume, mount, limits and synchronous observe operations with helper-backed clients and explicit read-only unavailable errors — files: internal/helper/ops/volume.go, internal/helper/ops/limits.go, internal/helper/ops/observe.go, internal/helper/client_volume.go, internal/helper/client_limits.go, internal/helper/client_observe.go, tests; requirements: FR-181, FR-182, FR-183, FR-186, FR-198, US1, SC-038; ticket: #568; depends on: T008, T009, T011
- [ ] T017 [US1] Wire host-setup, pull, image, image shorthand and jail-image commands to helper-backed factories and typed operations, removing direct privileged adapter use in those commands — files: command/host.go, command/pull.go, command/image.go, command/image_shorthands.go, command/jail_image.go, related tests; requirements: FR-178, FR-183, FR-185, US1, SC-038; ticket: #569; depends on: T010, T011, T012
- [ ] T018 [US1] Wire build, run, create/start/stop/restart/rename/pause/kill/rm/exec/attach/cp/top/wait/update and jail prune commands to helper-backed factories and typed operations — files: command/build.go, command/run.go, command/jail_lifecycle.go, command/stop.go, command/remove.go, command/jail_clipboard.go, command/jail_prune.go, command/jail_shorthands.go, related tests; requirements: FR-178, FR-183, FR-185, US1, SC-038; ticket: #570; depends on: T010, T013, T014, T015
- [ ] T019 [US1] Wire volume, limits, observe/system, prune and reconcile commands to helper-backed clients and remove root-only privilege checks from the shared pre-run path in favour of fail-closed helper availability errors — files: command/volume.go, command/volume_crud.go, command/observe.go, command/system.go, command/port.go, command/reconcile.go, command/prune.go, command/root.go, related tests; requirements: FR-178, FR-183, FR-185, FR-198, US1, SC-038; ticket: #571; depends on: T011, T015, T016, T017, T018
- [ ] T020 [US1] Add FreeBSD E2E coverage for potter setup, allowed unprivileged workflows, no privileged CLI path, stopped/restarted/stale helper, protocol probe rejection and fail-closed behaviour — files: e2e/helper_test.go, e2e/harness_test.go, test fixtures; requirements: FR-178, FR-183, FR-185, FR-186, SC-038, US1; ticket: #572; depends on: T010, T019

## Phase 4: User Story 2 — Adopt the refreshed configuration schema (Priority: P1)

**Goal**: US2 delivers migration diagnostics and user-private paths for the clean-break configuration refresh.

- [ ] T021 [US2] Add legacy v0.2.0 config/env/state rejection with named replacements, user-private paths.state/paths.log permissions and migration status diagnostics, citing data-model.md MigrationStatus legacy keys/env, loopback jails, root-owned v0.2.0 paths, legacy anchors/interfaces and manual steps — files: internal/config/, internal/state/filestore.go, tests; requirements: FR-187, FR-188, FR-189, US2, SC-040, SC-043; ticket: #573; depends on: T002

## Phase 5: User Story 3 — Create and manage virtual networks (Priority: P1)

**Goal**: US3 delivers managed bridge-backed networks, IPAM and network lifecycle commands.

- [ ] T022 [P] [US3] Implement the vnet domain model, validation, overlap checks and deterministic IPAM for data-model.md NetworkRecord.id, NetworkRecord.name, NetworkRecord.driver, NetworkRecord.subnet, NetworkRecord.gateway, NetworkRecord.ip_range, NetworkRecord.internal, NetworkRecord.labels, NetworkRecord.owner_uid, NetworkRecord.bridge, NetworkRecord.memberships[], NetworkRecord.created_at, NetworkRecord.ipv6, NetworkMembership.id, NetworkMembership.network_id, NetworkMembership.jail_id, NetworkMembership.owner_uid, NetworkMembership.ip_address, NetworkMembership.aliases[], NetworkMembership.epair_host, NetworkMembership.epair_jail, NetworkMembership.state, NetworkMembership.created_at, AddressLease.network_id, AddressLease.address, AddressLease.prefix_len, AddressLease.owner_uid, AddressLease.resource_kind, AddressLease.resource_id and AddressLease.allocated_at — files: internal/vnet/, tests; requirements: FR-192, FR-197, US3, SC-042; ticket: #574; depends on: none
- [ ] T023 [P] [US3] Extend internal/network and host-setup for bridge/epair/VNET attachment, per-network NAT/pass anchors, nat-anchor blocks, forwarding and cleanup — files: internal/network/, internal/host/, tests; requirements: FR-192, FR-193, FR-195, US3, US4, SC-042; ticket: #575; depends on: none
- [ ] T024 [US3] Implement typed network.create/connect/disconnect/inspect/list/remove/prune operations with authoritative ownership, leases, journals and helper clients — files: internal/helper/ops/network.go, internal/helper/client_network.go, tests; requirements: FR-192, FR-193, FR-194, FR-197, US3, SC-042; ticket: #576; depends on: T006, T009, T022, T023
- [ ] T025 [US3] Implement network create/ls/inspect/rm/prune commands with shared table/JSON/template output, validation, confirmation/force behaviour and unsupported option rejection — files: command/network.go, command/format.go, related tests; requirements: FR-192, FR-193, FR-194, US3, SC-042; ticket: #577; depends on: T019, T024
- [ ] T026 [US3] Add FreeBSD E2E coverage for network create/inspect/ls/connect/disconnect/rm/prune, deterministic IPAM, overlap and unsupported options, ownership denial and zero interface/anchor/lease residue — files: e2e/network_test.go, e2e/harness_test.go, fixtures; requirements: FR-192, FR-193, FR-194, FR-197, SC-042, US3; ticket: #578; depends on: T020, T025

## Phase 6: User Story 4 — Run VNET jails and preserve port publishing (Priority: P1)

**Goal**: US4 delivers VNET jail networking, legacy loopback gating and pf publishing compatibility.

- [ ] T027 [US4] Bump jails.json to v3 with VNET endpoints and validation, implement v2 in-memory migration and reject legacy loopback-alias start/connect paths with explicit migration errors, citing data-model.md jails.json v3 network_id, network_name, epair_host, epair_jail, ip_address, aliases[] and network_mode — files: internal/jail/types.go, internal/jail/config.go, internal/state/files.go, internal/state/migrate.go, tests; requirements: FR-195, FR-196, US4, SC-043; ticket: #579; depends on: T002, T021
- [ ] T028 [US4] Integrate VNET endpoints and epair/bridge membership into jail start/stop/run/connect/disconnect, primary-network pf redirects, internal publishing rejection and rollback — files: internal/lifecycle/, internal/jail/config.go, internal/helper/ops/jail.go, internal/helper/ops/network.go, internal/network/pf_redirects.go, tests; requirements: FR-195, FR-196, FR-197, US4, SC-042, SC-043; ticket: #580; depends on: T015, T023, T024, T027
- [ ] T029 [US4] Add repeatable --network, --ip and --network-alias handling to run/create and network connect/disconnect CLI paths, including default network, static IP and internal-network rules — files: command/run.go, command/jail_lifecycle.go, command/network.go, related tests; requirements: FR-195, FR-196, US4, SC-042; ticket: #581; depends on: T025, T028
- [ ] T030 [US4] Add FreeBSD E2E coverage for VNET jail network stacks, connect/disconnect, default network, pf publishing/NAT, internal-network rejection, legacy loopback gating and cleanup residue — files: e2e/vnet_test.go, e2e/harness_test.go, fixtures; requirements: FR-193, FR-195, FR-196, FR-197, FR-198, SC-042, SC-043, US4; ticket: #582; depends on: T020, T029

## Phase 7: User Story 5 — Build images with automatic package bootstrap (Priority: P2)

**Goal**: US5 delivers build-jail VNET execution and non-interactive package bootstrap.

- [ ] T031 [US5] Integrate ephemeral build-jail VNET membership, resolver handling and failure cleanup through helper/VNET operations and typed build streams — files: internal/build/, internal/helper/ops/build_jail.go, internal/jail/build.go, tests; requirements: FR-191, US5, SC-041; ticket: #583; depends on: T014, T023, T028
- [ ] T032 [US5] Inject transient build-jail-only ASSUME_ALWAYS_YES=yes unless explicitly set, preserve overrides and cache identity, and add unit/E2E/Jailfile documentation coverage citing data-model.md BuildBootstrapContext.image_env, BuildBootstrapContext.runtime_env, BuildBootstrapContext.default_applied, explicit override source and step outcome — files: internal/build/, internal/jail/build.go, e2e/build_bootstrap_test.go, docs/jailfile-reference.md, tests; requirements: FR-11, FR-190, FR-191, US5, SC-041; ticket: #532; depends on: T031

## Phase 8: User Story 6 — Keep ownership, state and credentials separated (Priority: P2)

**Goal**: US6 delivers root repair, ownership/visibility enforcement, redaction and failure recovery.

- [ ] T033 [US6] Implement root-only harry helper repair to reconcile ownership, leases, journals, datasets, interfaces, bridges and anchors and perform explicit audited ownership transfers — files: internal/helper/repair.go, command/helper.go, tests; requirements: FR-184, FR-185, FR-197, US6, SC-043; ticket: #584; depends on: T010, T011, T016, T024
- [ ] T034 [US6] Enforce owner filtering and explicit unavailable states for read-only helper paths and redact secrets, credentials and environment values from outputs, events and audit records — files: internal/helper/ops/observe.go, internal/observe/, internal/state/events.go, tests; requirements: FR-183, FR-197, FR-198, US6, SC-039; ticket: #585; depends on: T016, T019, T033
- [ ] T035 [US6] Add FreeBSD E2E coverage for kernel peer denial, path escapes, unreadable bind/copy sources, malformed/oversize frames, cross-owner denial, root repair, crash recovery, audit redaction and residue cleanup — files: e2e/helper_security_test.go, e2e/helper_recovery_test.go, e2e/ownership_test.go, e2e/harness_test.go, fixtures; requirements: FR-179, FR-181, FR-184, FR-197, FR-198, SC-039, SC-043, US6; ticket: #586; depends on: T020, T033, T034

## Phase 9: User Story 7 — Verify and document the Phase 4 architecture and exit (Priority: P3)

**Goal**: US7 delivers constitution/docs/diagram updates and clean-host Phase 4 exit evidence.

- [ ] T036 [P] [US7] Amend .specify/memory/constitution.md through /speckit-constitution with maintainer review to permit only the narrow potter privilege helper, retain no-general-purpose-daemon and synchronous-observability constraints, remove blanket no-daemon wording and update version/amendment metadata — files: .specify/memory/constitution.md; requirements: none (governance); ticket: #587; depends on: none
- [ ] T037 [US7] Update README, generated CLI/config/network/capability reference, Docker compatibility table/badge, test-host runbook/config and add the v0.2.0 migration guide with qualified potter daemon wording, typed capability usage/security guidance and verified Phase 4 evidence — files: README.md, docs/cli-reference.md, docs/docker-compatibility.md, docs/migration-v0.2-to-v0.3.md, docs/test-host.md, docs/test-host-config.yaml; requirements: FR-189, FR-200, FR-26, US7, SC-044; ticket: #588; depends on: T026, T030, T032, T035, T036, T040, T041
- [ ] T038 [US7] Update ARCHITECTURE.md Mermaid diagrams and prose for the implemented potter helper boundary, state ownership, config migration, typed capability policy/render flow, VNET/NAT/pf flows and build/OCI boundaries — files: ARCHITECTURE.md; requirements: FR-200, FR-26, US7, SC-044; ticket: #589; depends on: T028, T032, T035, T036, T040
- [ ] T039 [US7] Extend scripts/phase-exit.sh and its helpers for potter bootstrap, rootless, typed capability, VNET, package-bootstrap and exit checks; run identical clean-host amd64/arm64 evidence and record the Phase 4 exit report — files: e2e/, scripts/phase-exit.sh, scripts/phase-exit/, specs/004-rootless-virtual-networking/quickstart.md; requirements: FR-199, FR-200, FR-26, SC-044, SC-045, US7; ticket: #590; depends on: T026, T030, T032, T035, T037, T038, T040, T041

## Phase 10: User Story 8 — Typed private-namespace jail capabilities (Priority: P2)

**Goal**: US8 delivers the closed typed jail capability contract for private System V IPC workloads through the Phase 4 helper boundary.

- [ ] T040 [US8] Implement typed allowlisted jail capabilities: canonical `sysvshm`/`sysvsem`/`sysvmsg` mapping to `new`, CLI `sysvipc` aggregate expansion, repeatable/comma-separated `--cap-add`/`--cap-drop` on `run`/`create` and shorthand commands, strict validation before mutation, typed config rendering separate from boolean `Params.Allow`, root `potter.yaml` `policy.allowed_capabilities`, typed `jail.start` fields/authorisation/audit, additive `jails.json` v3 `capabilities` extension after T027 with validation/migration/start/restart persistence, structured inspect output and security guidance — files: internal/jail/types.go, internal/jail/config.go, internal/state/files.go, internal/state/migrate.go, internal/helper/policy.go, internal/helper/policy_validate.go, internal/helper/ops/jail.go, internal/lifecycle/create.go, internal/lifecycle/start.go, internal/lifecycle/restart.go, internal/lifecycle/runtime.go, command/jail.go, command/run.go, command/jail_lifecycle.go, tests; requirements: FR-26, FR-201, FR-202, FR-203, FR-204, US8, SC-046; ticket: #626; depends on: T015, T018, T027
- [ ] T041 [US8] Add FreeBSD 14.5 E2E coverage for typed private-namespace System V IPC capabilities through the helper path: deterministic default-jail failure and capability success, namespace isolation from host/other jails, policy/invalid-input rejection before mutation, inspect/restart persistence, helper audit/ownership and zero residue, with PostgreSQL 16/PostGIS clean-host or pinned-package evidence kept separate from network-dependent CI — files: e2e/capabilities_test.go, e2e/harness_test.go, fixtures; requirements: FR-26, FR-205, US8, SC-046, SC-045; ticket: #627; depends on: T020, T027, T040

## 🔗 Dependencies and Execution Order

- **Setup/Foundational (T001–T009)** blocks all stories; T002 can run beside T001, and T003 can start independently.
- **US1 (T010–T020)** depends on helper core; T017–T019 complete command cutover before rootless E2E.
- **US2 (T021)** depends on T002 and can run beside helper cutover; US3 (T022–T026) depends on helper state/ops and network adapters.
- **US4 (T027–T030)** depends on helper jail ops, network operations/adapters, config/state migration and cutover.
- **US5 (T031–T032)** depends on build helper ops and VNET integration; #532 is T032.
- **US6 (T033–T035)** depends on helper core, cutover and network operations; **US7 (T036–T039)** closes documentation, constitution, diagrams and clean-host exit evidence.
- **US8 (T040–T041)** depends on helper jail operations/cutover (T015, T018), rootless E2E (T020) and the baseline jails v3 schema (T027). T040 extends jails v3 additively after T027 and is serialised with T028 because both change jail start/restart/config and helper jail operations; T041 follows T040 and feeds T037/T038/T039 documentation and exit evidence.

## ⚡ Parallel Opportunities

- T001/T002/T003/T022/T023/T036 touch independent files and can proceed in parallel when unblocked.
- Domain helper operations and their tests can proceed in parallel across host/ZFS, image, build, jail, volume and network packages once the helper core is available.
- E2E suites can be developed independently after their implementation dependencies but share harness files, so coordinate edits to `e2e/harness_test.go`.
- T040 and T028 both change jail start/restart config and helper jail operations; keep them sequential rather than parallel.

## 🧭 Implementation Strategy

1. Complete setup and foundational helper core, then land US1 rootless cutover and rootless E2E.
2. Deliver US2 migration diagnostics and US3 network management, then US4 VNET jail/pf integration and the serialised US8 typed capability implementation (T040 after T027, before or after T028 without overlapping edits) and capability E2E (T041).
3. Deliver US5 build VNET/package bootstrap and US6 ownership/repair/security coverage.
4. Complete constitution/docs/diagrams, including typed capability documentation, and the identical clean-host amd64/arm64 Phase 4 exit evidence. Never tick a task before its ticket is complete.

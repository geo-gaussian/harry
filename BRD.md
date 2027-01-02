# 📋 Business Requirements

**Project:** harry (binary `harry`, alias `hp`)
**Document version:** 2.8 (v0.3.0 release)
**Status:** Phases 1–4 delivered as v0.3.0; Phase 5 and Phase 6 planned
**Date:** 2 January 2027

## 🚧 Status and Scope of This Document

This document consolidates the project's original business requirements and its
MVP draft into a single phased baseline. It records the delivered MVP baseline
and the route to the remaining intent; it supersedes the MVP draft, which was
never an approved document either.

The v0.1.0 MVP release delivered Phase 1 and Phase 2: `host-setup`, base image
`pull`, `init`, `build`, `tag`, `history`, `run`, `ps`, `exec`, `stop`, `rm`,
`images` and `rmi`, together with dual runtime modes, `pf` port publishing,
durable JSON state, declarative `Jailfile` builds and ZFS layer caching.

v0.2.0 adds Phase 3 operational parity and the clean-break rename from
`harry-potter` to `harry`: full jail lifecycle control, no-daemon
observability, shared structured output, ZFS-backed volumes and mounts,
resource limits, jail-to-image transfer, runtime directives, safe pruning and
live build progress.

v0.3.0 adds Phase 4 rootless privilege separation and virtual networking: the
unprivileged operator CLI backed by the narrow root-owned `potter` helper
service, nested configuration and operator-private state, managed
`epair(4)`/`bridge(4)` VNET networks and jails, typed private-namespace System V
IPC capabilities, transient build package bootstrap and live `RUN` build
output. Registry distribution and advanced build operations remain planned for
later phases; do not treat their command scaffolds or descriptions as evidence
of working behaviour.

The Phase 4 and Phase 5 scopes were expanded on 26 December 2026: Phase 4
delivers rootless privilege separation before virtual networking, and Phase 5
targets generic OCI image distribution. Phase 4 was extended on 28 December
2026 with a closed, typed jail capability surface for private-namespace System
V IPC workloads such as PostgreSQL/PostGIS, live progressive streaming of `RUN`
build-step output with ephemeral terminal retention and an opt-in scrollback
flag. Phase 4 is delivered in v0.3.0; Phase 5 and Phase 6 remain subject to
reviewed specifications before implementation.

The **final goal** is a single Go binary that offers a Docker-like command-line
experience for FreeBSD jails backed by OpenZFS, covering jail lifecycle,
images, virtual networks, volumes and system inspection. **The v0.1.0 MVP
release (Phases 1 and 2) was a deliberate, smaller slice of that goal**, not a
separate product: every part of it survives into the final product, and Phase 3
adds the operational parity surface in v0.2.0. Where the MVP simplifies a
long-term design decision, this document records both the simplification and
the migration path, so that the simplification is reversible rather than
silent.

**Naming:** the project is `harry`, installed as the canonical `harry` binary
with the `hp` shorthand alias. Identifiers use the product name or the
configured paths: `/var/db/harry` for state, `/var/log/harry` for logs,
`harry/*` for the `pf` anchor, and the configured dataset root (`zroot/harry`
by default) for storage, with image datasets under `images/`.

## 🎯 Intended Outcome

Help FreeBSD operators manage jails through a familiar command-line interface.
The end state provides:

- jail lifecycle management, from creation to removal, including inspection,
  logs, statistics and process control;
- declarative, reproducible image builds from a `Jailfile`, with cached layers;
- virtual networking backed by `epair(4)` and `bridge(4)`, with port forwarding
  through `pf(4)`;
- persistent volumes through `nullfs` mounts or ZFS datasets;
- resource limits through `rctl(8)`;
- structured output (table, JSON, Go template) and system-wide inspection,
  events and pruning.

Phase 1 delivers only the subset needed to prove the concept end to end:
host setup, base image acquisition, jail lifecycle, `pf` port mapping and
durable state.

## 🧭 Business Objectives

| ID | Objective | Measure of success |
| :--- | :--- | :--- |
| **BO-1** | **Developer ergonomics.** Provide an intuitive CLI (`pull`, `build`, `run`, `ps`, `exec`, `stop`, `rm`) for operators accustomed to Docker. | An operator who knows Docker can complete the quickstart without reading internals. |
| **BO-2** | **Immutable, cached builds.** Use ZFS snapshots as content-addressable layers so that repeated builds reuse work and produce identical results. | An unchanged `Jailfile` rebuild completes without repeating any step. |
| **BO-3** | **Dual execution model.** Support both full FreeBSD userland service startup (`/etc/rc`) and single-process foreground applications (`ENTRYPOINT`/`CMD`). | Both modes pass E2E acceptance tests. |
| **BO-4** | **Lifecycle parity.** Reach the full jail command surface described in the README, not a partial subset. | Every documented command either works or is explicitly marked deferred. |
| **BO-5** | **Engineering excellence.** Achieve high, enforced test coverage, automated E2E acceptance tests on isolated ZFS pools, and version-controlled documentation. | CI enforces coverage and E2E; documentation is generated or validated. |
| **BO-6** | **Host safety.** Never leave the host in a broken state: no firewall lockout, no orphaned datasets, no leaked IP allocations. | E2E runs in ephemeral environments; teardown is verified after failure injection. |

## 👥 Target Audience

- **Primary users:** FreeBSD system administrators, DevOps engineers and
  backend developers seeking reproducible application deployment without Linux
  virtual-machine overhead.
- **Secondary users:** infrastructure engineers building internal platforms or
  CI/CD runners on FreeBSD hosts.

## 🗺️ Phased Delivery

Phases are cumulative. Phase 1 and Phase 2 constituted the v0.1.0 MVP release,
Phase 3 is delivered in v0.2.0, Phase 4 is delivered in v0.3.0, and later phases
are indicative and each requires its own reviewed specification. The scopes of
Phase 4 and Phase 5 were amended on 26 December 2026 as recorded in this
document.

| Phase | Outcome | Exit criteria |
| :--- | :--- | :--- |
| **Phase 1 — MVP core** | `host-setup`, base image `pull`, `run`/`ps`/`exec`/`stop`/`rm`, `images`/`rmi`, dual runtime modes, `pf` port mapping, durable state. | A jail can be pulled, run, inspected, executed into and removed on a clean FreeBSD host; state survives restart. |
| **Phase 2 — Builds** | `init` Jailfile scaffolding, case-insensitive deterministic build-file discovery (`Jailfile`/`Potfile`/`Dockerfile`, `-f` override), strict Docker and BSD modes with explicit mode flags, `Jailfile` parsing with `WORKDIR`, bounded `ADD`, `USER`, `SHELL`, `LABEL`, deprecated `MAINTAINER` and `COPY`/`ADD` modifiers (`--chown`, octal/symbolic `--chmod`, `--exclude`), deferred-directive warnings, content-addressable ZFS layer caching, tags/history and clean-host `host-setup` ownership. | An unchanged `Jailfile` rebuild reuses every layer; a changed `COPY` invalidates only the affected layers; a clean host on `amd64` and `arm64` passes the Phase 2 exit. |
| **Phase 3 — Operational parity** | Remaining jail lifecycle commands, logs, statistics, events, structured output, named/anonymous volumes with image `VOLUME` and `--volumes-from`, `rctl` limits, jail-to-image operations, live build progress and output controls, system inspection and pruning, and runtime directives `STOPSIGNAL` and `HEALTHCHECK`. | The README command surface is implemented or explicitly deferred, including the Phase 3 volume and runtime directives. |
| **Phase 4 — Rootless privilege separation and virtual networking** | An unprivileged CLI backed by a narrow root-owned local helper service for privileged host operations, with user-private state and typed host-operation interfaces; a configuration schema refresh; `epair(4)`/`bridge(4)` virtual networks and VNET jails built on those interfaces, replacing Phase 1 address aliasing; closed, typed jail capabilities for private-namespace System V IPC workloads such as PostgreSQL/PostGIS; and live progressive `RUN` build output with ephemeral terminal retention. Phase 4's timeline is extended to deliver both workstreams; build-time `RUN --network` modifiers remain Phase 6. | A non-root operator can complete the supported jail, volume, inspection and network workflows through the helper without the CLI itself running as root; jails have their own network stack, `pf` mapping still works, approved capabilities such as private-namespace System V IPC can be enabled through the helper without raw jail parameters, and `RUN` output streams progressively without being persisted in image state or logs. |
| **Phase 5 — OCI image distribution** | OCI-compatible registry `pull`/`push`/`login`/`logout`/`search` (where the registry exposes a compatible search API), OCI Image Layout `save`/`load`, remote `import`, and distribution of image metadata for `freebsd/amd64` and `freebsd/arm64` images, including multi-platform indexes. Generic OCI Distribution-compatible registries are supported; GHCR and Codeberg Packages are interoperability examples rather than hard-coded dependencies. OCI runtime execution and Linux images remain out of scope. | Images and metadata can be moved between hosts through any supported OCI-compatible registry or OCI Image Layout archive using digest-based identity; local registry conformance and reference-registry interoperability checks pass; unsupported platforms, media types or search APIs fail explicitly. |
| **Phase 6 — Advanced builds** | `ARG`, `ONBUILD`, `RUN` heredocs, `RUN --mount`, `RUN --network` and similar BuildKit modifiers, `COPY --link`, remote/Git `ADD` sources, `xz`/`zstd` local tar formats, `ADD --unpack`, wildcard/JSON source forms, instruction environment substitution, multi-stage `FROM … AS`, `--target`, `COPY --from`, stage caching and cleanup, and remaining Dockerfile compatibility. | Advanced Dockerfile and BuildKit syntax is implemented with deterministic caching and clean failure semantics, and the compatibility matrix records the resulting coverage. |

Every phase also requires a clean phase house at exit: the product exit criteria above are verified, `make audit-tickets` and `make audit-phase-exit PHASE=<n>` pass, active documentation and required checks are current, and every phase ticket is closed with its definition of done met or carries a narrow, phase-specific maintainer-approved carry-over. Product delivery is primary, but keeping the product healthy is a standing non-functional requirement; carry-over rules and the approval record are defined in [CONTRIBUTING.md](./CONTRIBUTING.md#-phase-exit-and-carry-overs).

## 📋 Functional Requirements

### 🧱 Phase 1 — Host Setup, Base Images and Jail Lifecycle

| ID | Requirement | Description |
| :--- | :--- | :--- |
| **FR-01** | **Host initialisation** | `host-setup` must create the dataset hierarchy beneath the configured dataset root, create and verify the loopback interface used for jail addressing, verify that the `harry` `pf` anchor is included in the active ruleset, and own the delimited managed blocks in `/etc/pf.conf` and `/etc/devfs.rules` with backups, validation, rollback and interactive confirmation as amended for #177. It must be idempotent, report what it would change before changing it, and all other commands must not edit those files. |
| **FR-02** | **Base image acquisition** | `pull` must download an official FreeBSD release archive (`base.txz`), verify its SHA256 checksum, extract it into a dataset, and create a read-only `@base` snapshot. Images must be registered with a `repository:tag` identity, a digest and a source, not only a dataset name. |
| **FR-03** | **Jail lifecycle** | `run` must create a writable ZFS clone of the image snapshot, start the jail, and support detached (`-d`) and interactive (`-it`) execution. `ps` must list jails, `exec` must run commands inside a running jail through `jexec(8)`, `stop` must halt a jail cleanly, and `rm` must remove it. |
| **FR-04** | **Dual runtime modes** | Jails must support `run-control` (`rc`, `run-commands`) mode (booting `/etc/rc`) and `entry-point` (`ep`) mode (executing a single foreground process and stopping the jail when it exits). The selected mode must be recorded in jail state. |
| **FR-05** | **Port mapping** | `-p <host_port>:<jail_port>` must inject a `rdr` rule into the `harry` `pf` anchor and remove it automatically on `stop` or `rm`. Rules must never be written outside the anchor. |
| **FR-06** | **State inspection** | `ps` must display jail identifier, name, image, IP address, mapped ports and status, and `-a` must include stopped jails. Output must be derived from persisted state reconciled against the host, not from persisted state alone. |
| **FR-07** | **Clean teardown** | `rm` must destroy the cloned dataset, release the allocated address, purge associated metadata and remove the jail's `pf` rules. Teardown must tolerate partially created jails and busy datasets through bounded retries. |
| **FR-08** | **Image listing and removal** | `images` must list locally available images with identity, size and age, and `rmi` must remove an image and its snapshots when no jail references it. |
| **FR-09** | **State persistence and reconciliation** | Jail metadata, port allocations and image identities must be persisted durably under the configured data directory. On startup, the store must reconcile with actual jail and dataset state, marking jails that no longer exist as stopped or error rather than reporting them as running. |
| **FR-10** | **Image identity model** | Images must be identified by `repository:tag`, digest and source in state. Dataset names must encode that identity through a documented, reversible escaping scheme, and must record the encoding version; the dataset name must not be the primary key. |

### 🏗️ Phase 2 — Declarative Builds and Layer Caching

| ID | Requirement | Description |
| :--- | :--- | :--- |
| **FR-11** | **Jailfile scaffolder, discovery and parser** | `init` must write a commented starter `Jailfile` in the current directory, refuse to overwrite an existing file (including case-insensitive `Jailfile` variants) unless forced, and explain the next step. Build-file selection follows `-f`/`--file`, then case-insensitive deterministic discovery of `Jailfile`, `Potfile` and `Dockerfile` without relying on filesystem order; `Dockerfile`, `*.docker`, `*.dockerfiles` and `*.dockerfile` select strict Docker mode, while `Jailfile`, `Potfile`, BSD suffixes and unknown names/extensions select BSD mode; `--strict-docker-mode` and `--strict-bsd-mode` override filename classification and fail when combined. The parser must support `FROM`, `RUN`, `COPY`, `ADD`, `ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`, `ENTRYPOINT` and `CMD`, validating syntax before any execution begins. `COPY` and `ADD` support Docker-style `--chown`, octal and symbolic `--chmod`, and repeatable `filepath.Match` `--exclude`; Phase 2 `ADD` supports local context files and content-detected uncompressed, gzip and bzip2 tar extraction. Remote/Git `ADD`, `xz`/`zstd`, `--unpack`, wildcard/JSON source forms, instruction environment substitution, heredocs and BuildKit modifiers are deferred to Phase 6. Strict Docker mode matches Docker syntax and semantics for supported features; BSD mode applies the documented stricter safety profile and is the only extension surface. Unknown or malformed syntax must fail; known deferred standalone directives (`VOLUME`, `STOPSIGNAL`, `HEALTHCHECK`) must warn and skip with a final summary, while structural Phase 6 syntax must fail naming its owning phase. Parse errors must identify the line and the reason. |
| **FR-12** | **Layer caching** | During `build`, the engine must compute a SHA256 hash of the parent layer identity, the resolved build mode/profile, the normalised instruction and modifiers, skipped-directive classification, and the contents of copied or added files; excluded paths must not invalidate the cache. If a matching cached layer exists, the step must be skipped and reused; otherwise a working clone must be created, the step applied, a layer snapshot taken and the working clone destroyed. Failed steps must not leave orphaned clones or snapshots. |
| **FR-13** | **Image tagging and history** | `build -t`, `tag` and `history` must record and display the layer chain, so that an image's provenance and cache reuse are inspectable. |

### ⚙️ Phase 3 — Operational Parity

| ID | Requirement | Description |
| :--- | :--- | :--- |
| **FR-14** | **Full jail lifecycle** | `create`, `start`, `restart`, `rename`, `pause`, `unpause`, `kill`, `cp`, `wait`, `attach`, `top` and `prune` must behave as documented in the README, and `stop` must honour image `STOPSIGNAL` metadata. |
| **FR-15** | **Observability** | `logs`, `stats`, `system events`, `system df` and `system info` must report jail and host behaviour without a background daemon, using an append-only event log and host queries; image `HEALTHCHECK` metadata must be executed or reported through an explicit no-daemon model defined in the Phase 3 specification. |
| **FR-16** | **Structured output** | Every listing and inspection surface must support table, JSON and Go template output through a shared formatting layer, exposing Phase 2 image metadata including `LABEL` and `MAINTAINER`, so that machine-readable output is consistent across commands. |
| **FR-17** | **Volumes** | `volume create`, `inspect`, `ls`, `rm` and `prune` must manage named storage through `nullfs` mounts or ZFS datasets and mount it into jails. `run` and `create` must accept named and bind mounts and `--volumes-from` inheritance, and image `VOLUME` declarations must be recorded and applied as anonymous managed volumes when not overridden. |
| **FR-18** | **Resource limits** | CPU and memory limits must be applied through `rctl(8)` or jail parameters, and `update` must change limits on a running jail. |
| **FR-19** | **Jail-to-image operations** | `commit`, `diff`, `export` and `import` must create or transfer images from jail state, using the same layer and identity model as builds. |

### 🔐 Phase 4 — Rootless Privilege Separation and Virtual Networking

Phase 4 has two coordinated primary deliverables within one phase: the
privilege-separation foundation is specified and implemented first, and virtual
networking is built on its typed host-operation boundary rather than direct
privileged CLI calls. Phase 4 also provides a closed, typed jail capability
surface for private-namespace System V IPC workloads through that same helper
boundary and live progressive streaming of `RUN` output with ephemeral
terminal retention. A timeboxed design spike must resolve the helper transport, caller
authentication, state ownership and failure model before the Phase 4
specification is finalised. The phase exit covers both deliverables and the
capability surface.

| ID | Requirement | Description |
| :--- | :--- | :--- |
| **FR-20** | **Virtual networks** | `network create`, `connect`, `disconnect`, `inspect`, `ls`, `rm` and `prune` must manage `epair(4)`/`bridge(4)` networks and VNET jails with their own network stack, replacing Phase 1 address aliasing without changing the `pf` port-mapping behaviour, through the Phase 4 privilege-separated host-operation interfaces. |
| **FR-23** | **Rootless privilege separation** | Normal operation must use an unprivileged CLI and a narrow root-owned local helper service for privileged host operations. The helper must authenticate local callers, accept only typed, validated operations scoped to configured managed roots, and reject arbitrary host command execution and path escapes. All mutating command families from Phases 1–3 and Phase 4 virtual networking must operate through these interfaces, with user-private state, configuration, log and credential paths. The CLI must never be setuid or setgid; an explicit privileged bootstrap or repair mode remains available only where documented. |
| **FR-25** | **Configuration schema refresh** | The Phase 4 configuration schema must use nested, unabbreviated kebab-case keys: `paths.state`, `paths.log`, `zfs.dataset`, `network.jail.interface`, `network.jail.cidr`, `network.published-interface`, `stop.timeout` as a duration string and `images.mirror`. Unused schema-only keys are removed; the phase defines a clean-break migration from v0.2.0 configuration and environment variables, and validates paths, CIDR, duration and HTTPS mirror values before mutation. |
| **FR-26** | **Typed jail capabilities** | `run` and `create` must accept a closed, validated jail capability set through `--cap-add`/`--cap-drop` and the Phase 4 helper boundary, starting with private-namespace System V IPC parameters (`sysvshm`, `sysvsem` and `sysvmsg` set to `new`, with `sysvipc` expanding to those canonical capabilities). Deprecated `allow.sysvipc`, `inherit` exposure, raw jail parameters, wildcards and undefined capabilities must be rejected before mutation, capabilities must persist across start/restart, root helper policy must gate their use, and structured inspection must report them. |
| **FR-27** | **Live build `RUN` output** | `build` must stream `RUN` command stdout and stderr progressively while the step executes through the Phase 4 helper boundary. Terminal-oriented modes show a bounded rolling live tail and clear/collapse successful output by default while failed output is always retained bounded and redacted; `--keep-run-output` retains successful output in terminal scrollback only; `plain`, `rawjson` and `--quiet` modes follow the documented progress contract. Output must be redacted, sanitised and bounded, never persisted in state, events, image history/metadata/cache or logs, and cancellation/write failure must clean up build resources without residue. |

### 📦 Phase 5 — OCI Image Distribution

| ID | Requirement | Description |
| :--- | :--- | :--- |
| **FR-21** | **OCI registry distribution** | `pull` (extended from Phase 1 base images), `push`, `login`, `logout`, `search`, `save`, `load` and remote `import` must move FreeBSD images and their metadata between hosts through OCI-compatible registries and OCI Image Layout archives using the digest-based identity established in Phase 1. Authentication must support registry bearer-token and basic flows without exposing credentials. Any OCI Distribution-compatible registry is supported; GHCR and Codeberg Packages are verified interoperability examples rather than hard-coded dependencies. `search` must fail explicitly when a registry does not expose a compatible search API, because OCI Distribution does not standardise search. |
| **FR-24** | **OCI image format and interoperability** | The external image format must follow pinned OCI Image Specification and OCI Distribution Specification versions recorded in the Phase 5 specification: OCI manifests, configs, layers and multi-platform image indexes for `freebsd/amd64` and `freebsd/arm64`, with deterministic, verifiable layer transfer and metadata round-tripping through `save`/`load`. ZFS snapshots and clones remain the internal storage model. Untrusted manifests, layers and registry responses must be validated for digest, platform, media type, path safety and bounded size before mutation. OCI Runtime Specification execution, Linux and Windows OCI images, Linuxulator and Docker Engine or containerd execution compatibility remain out of scope; registries may store FreeBSD images without those toolchains being able to execute or fully recognise them. |

### 🧰 Phase 6 — Advanced Builds

| ID | Requirement | Description |
| :--- | :--- | :--- |
| **FR-22** | **Advanced build language and multi-stage builds** | `ARG` and `ONBUILD`; `RUN` heredocs; `RUN --mount`, `RUN --network` and similar BuildKit modifiers; `COPY --link`; remote/Git `ADD` sources; `xz`/`zstd` local tar extraction; `ADD --unpack`; wildcard and JSON source forms; instruction environment substitution; multiple `FROM … AS <stage>` stages; `--target` and `COPY --from`; stage caching and cleanup; and any remaining Dockerfile compatibility tracked in the compatibility matrix must be specified and implemented in Phase 6. |

### 🛡️ Architecture and Security Non-Goals

The following are excluded by the current product architecture and security model. Adopting any of them requires an explicit later revision of this document, a reviewed specification and, where relevant, a constitution amendment:

- OCI Runtime Specification execution, Linux and Windows OCI image compatibility, Docker Engine or containerd execution, OCI runtime bundles and Linuxulator integration; OCI image format and registry distribution for FreeBSD images are in scope in Phase 5;
- a general-purpose background daemon with a REST or gRPC API; Phase 4's narrow root-owned local privilege helper service is in scope, while the CLI itself remains unprivileged and must not be installed setuid or setgid;
- raw and security-sensitive jail parameters are not exposed as operator capabilities, including arbitrary `allow.*` parameters, broad `--privileged` semantics, `allow.mount`/`allow.mount.*`, `allow.routing`, `allow.suser`, `allow.unprivileged_parent_tampering`, `allow.unprivileged_proc_debug`, `allow.read_msgbuf`, `allow.socket_af`, `allow.nfsd`, `allow.vmm`, `allow.quotas`, deprecated `allow.sysvipc` and `inherit` System V IPC modes; internal allowances such as `reserved_ports` and `mount.devfs` remain helper-internal rather than user-facing capabilities.

### 🔭 Future Candidates (Not Yet Scheduled)

The following are possible future work, but have no milestone, ticket or commitment. Adopting any of them requires a reviewed BRD amendment and specification:

- additional jail capabilities beyond the closed Phase 4 FR-26 allowlist; optional candidates such as `mlock`, `raw_sockets` and `chflags` have no scheduled task and, if adopted, require a future reviewed specification amendment, closed canonical mapping, root helper-policy gate and unit/FreeBSD E2E coverage;
- multi-container orchestration through a compose-like YAML file;
- a graphical interface;
- other proposals that do not conflict with the architecture and security non-goals above.

### ⚠️ Known Phase 1 Limitations

These are recorded so that they are not mistaken for defects or final design:

- Phase 1 jails shared the host network stack; v0.3.0 Phase 4 replaces this
  with managed `epair(4)`/`bridge(4)` VNET networking;
- ZFS is required, not recommended, because layering depends on snapshots and
  clones;
- resource limits and volumes were unavailable until Phase 3; both are delivered in v0.2.0;
- base images come only from official FreeBSD mirrors until Phase 5 adds OCI registry distribution;
- one host only; no clustering or scheduling.

## 🧪 Non-Functional Requirements

### ✅ Testing and Code Quality

- All OS-level interactions (`zfs`, `jail`, `jexec`, `jls`, `pfctl`) must sit
  behind interfaces, with a `CommandRunner` seam beneath the adapters, so that
  every adapter is testable without executing a host command.
- **100% statement coverage per package, including adapters.** Only `main.go`,
  generated code and the thin `osExecRunner` wrapper are excluded; the wrapper
  is exercised with real harmless commands rather than mocks.
- Go reports statement coverage only, so "branch coverage" is enforced through
  review and explicit failure-case tests rather than a tool flag. CI must
  enforce the per-package threshold, not a single repository-wide percentage.
- Adapter tests replay golden fixtures recorded from a real FreeBSD host and
  stored under `testdata/`. Each fixture set records the FreeBSD version and
  the command that produced it, and fixtures are refreshed only as a reviewed
  change after a version change.
- Prefer machine-readable output (`zfs -H -p`, `jls --libxo json`) to reduce
  fixture fragility; `pfctl` text output is the exception and needs the most
  care.
- Keep functional Go files and project-owned scripts within the documented
  reviewable-size limit of 400 lines and test files within 800 lines; enforce
  the limits in CI with an explicit baseline for existing debt.
- An automated E2E suite must run in a real FreeBSD environment — the
  `vmactions` CI VM or a bhyve guest on the test host — using memory-backed or
  file-backed pools (`mdconfig` plus `zpool create`), exercising real dataset
  cloning, jail isolation and `pf` routing without risking the host.
- E2E must include teardown verification and at least one failure-injection
  case, so that partial failure does not leave orphaned state. A unit test that
  passes while E2E fails is treated as a defect in the unit test.
- CI must run a FreeBSD E2E job from Phase 1 using `vmactions`. Development on
  non-FreeBSD hosts uses mocks and cross-compilation, and any behaviour not
  verified there must be reported as such.
- Privileged or destructive tests must never run on a developer's host or
  against a production pool. Use a bhyve guest or the dedicated test host with
  a dedicated pool and dataset root.
- Builds must be deterministic: identical inputs must produce identical layer
  hashes.
- Phase 5 OCI tests must cover a local test registry in ordinary CI and
  registry-parameterised interoperability checks against reference registries
  (for example GHCR and Codeberg Packages) without exposing credentials;
  save/load round-trips, digest failures, malformed layers, platform rejection
  and authentication failures are covered.

### 📚 Documentation

- CLI reference and `man` pages generated from the command definitions.
- A `Jailfile` syntax reference and an architecture overview covering the
  dataset layout, `pf` anchor and state store.
- A Docker-compatibility reference grouped by domain with `Supported`,
  `Partial`, `Planned` and `Out of scope` states, updated with every verified
  feature, and documenting build-file discovery, Docker/BSD profiles, mode
  flags and deferred-directive policy; the README displays a percentage badge
  kept in sync with the documented counts.
- README badges reflect the repository licence (BSD-3-Clause) and link to their
  source documents.
- Quickstart and example commands validated in the acceptance pipeline, so
  that documentation cannot drift from behaviour.
- Documentation updated when verified behaviour changes; no capability claimed
  without evidence.
- OCI compatibility documentation records the supported image format and
  distribution scope, generic OCI registry support, example reference registries,
  credential handling, and explicit limits for runtime execution, platform
  metadata and registry-specific search APIs.
- Project prose in British English, checked by the existing spelling gate.
- Every project-authored Markdown heading at levels 1 to 3 starts with a
  relevant emoji, including issue bodies and pull request descriptions.

### 🔐 Security and Isolation

- Prevent launching a jail whose FreeBSD userland version exceeds the host
  kernel version. The comparison mechanism must be verified against the target
  release before it is specified; do not assume a particular `uname` flag
  provides a comparable value.
- Only `host-setup` may manage delimited blocks in `/etc/pf.conf` and
  `/etc/devfs.rules`, with backups, validation, rollback and confirmation; all
  other commands must never modify those files. Manage `pf` rules only inside
  the dedicated `harry` anchor, and fail clearly when the anchor is not
  included.
- Treat image content, `Jailfile` content and user arguments as untrusted: pass
  command arguments separately, never interpolate into a shell, and verify
  downloaded archives against recorded checksums.
- Document the privilege model: normal operation uses an unprivileged CLI and
  a narrow root-owned local helper service for privileged host operations; the
  CLI must never be installed setuid or setgid. State,
  credential and log files must remain user-private or helper-private and must
  not be world-readable. The helper must authenticate local callers, validate
  typed requests against configured managed roots, and reject arbitrary host
  commands or path escapes; an explicit root bootstrap or repair mode remains
  allowed only where documented.
- Treat OCI manifests, layer archives and registry responses as untrusted:
  verify content digests before use, enforce bounded download and decompression
  sizes, reject path traversal and escaping symlinks, use TLS by default, and
  never log registry credentials or tokens. Reject unsupported platforms and
  media types before local state or ZFS mutation.
- Keep secrets and host-specific data out of source, logs, examples, fixtures
  and state.

### 🧱 Dependencies and Portability

- A single compiled binary must run on a base FreeBSD installation without
  Python, Perl or third-party packages.
- CI must cross-compile for FreeBSD on `amd64` and `arm64`.
- State must be stored as JSON files rather than in an embedded database, to
  avoid a runtime or cgo dependency. This decision may be revisited only with
  evidence that JSON is insufficient.
- OCI registry and archive support must remain within the single compiled
  FreeBSD binary without cgo; any new Go module is subject to dependency review.

## 🏗️ Technical Architecture Overview

### 🗂️ ZFS Dataset Layout

The dataset root comes from configuration (`zfs.dataset`, default
`zroot/harry`):

```text
<dataset>/
├── images/
│   ├── freebsd_3A14.5-RELEASE_40sha256_3A…@base   # Base OS snapshot
│   └── <encoded-image>@layer-<hash>               # Cached build layers
└── jails/
    └── <jail_id>/                                 # Writable clone
```

Image identity is canonical in the state store; the dataset path is a derived,
escaped representation of it. The escaping is a byte-wise whitelist, and each
image dataset records the canonical identity and encoding version as ZFS user
properties, so the scheme can be revised and reconciled without losing the
mapping. Jails are writable clones of the layer snapshot they were created
from.

### 🔁 Layer Lifecycle

A build step takes the parent layer snapshot, clones it to a working dataset,
applies the instruction inside a jail, snapshots the result as the new layer and
destroys the working clone. A failed step destroys the working clone before
returning. Cache lookup is by hash of parent identity, instruction and copied
file contents, so a matching layer is reused without executing the step.

### 📦 OCI Image Distribution Model

ZFS snapshots and clones remain the internal image and layer model. Phase 5
adds an OCI external representation: OCI manifests, configs, layers and
multi-platform indexes are generated from and imported into the existing
image/layer records with digest verification. OCI Image Layout archives are the
canonical `save`/`load` form. Multi-platform indexes target `freebsd/amd64` and
`freebsd/arm64`, and unsupported platforms, media types or runtime features fail
explicitly.

OCI Distribution-compatible registries are the network transport; generic OCI
registries are supported, with GHCR and Codeberg Packages as reference
interoperability examples rather than hard-coded dependencies. OCI Distribution
does not standardise search, so `search` uses a compatible registry API where
available and fails explicitly otherwise. Registry credentials remain in
user-private client storage and are never sent to the Phase 4 helper service.
The helper handles only privileged local storage materialisation, while the
unprivileged CLI performs registry network operations.

### 🌐 Network Model and Migration Path

Phase 1 assigned each jail an address on a dedicated loopback interface and
configured it to use that address. Jails shared the host network stack. Phase 4,
delivered in v0.3.0, replaces this with `epair(4)`/`bridge(4)` and VNET jails
through the privilege-separated host-operation boundary.

To keep that migration contained:

- jail state records a `network_mode` field from Phase 1;
- address allocation, attachment and detachment sit behind `NetworkManager`;
- `pf` mapping logic is independent of the addressing mode.

### 🧩 System Abstraction Interfaces

Core logic must not call host tools directly. The following boundaries are
required:

- `ZFSManager`: dataset creation, cloning, snapshot management and destruction;
- `JailManager`: jail creation, execution, status polling and teardown;
- `NetworkManager`: address allocation, interface attachment and `pf` anchor
  updates;
- `StateStore`: jail, image and port-allocation metadata plus an
  append-only event log;
- `CommandRunner`: executes a host command with separate arguments and returns
  stdout, stderr and an exit code, so that adapters never call `os/exec`
  directly and can be tested against a fake runner.
- Privileged helper boundary: an authenticated local protocol of typed
  host-operation requests for jails, ZFS, mounts, networks, `pf`, limits and
  devfs. The root-owned helper validates each request against configured
  managed roots and never accepts arbitrary host commands or path escapes;
  adapters implement the same typed interfaces on the unprivileged client side.

The Phase 4 specification must define the helper protocol, caller
authentication, state ownership and failure model before implementation, using
the design-spike verdict.

The existing `internal/jail` types already model mounts, resources, network
endpoints and repository/tag/digest image identity. Phase 1 must populate these
fields rather than bypass them, so that later phases extend the model instead
of replacing it.

### 🧠 State and Recovery

State lives under the configured data directory. On startup the store reconciles
with `jls` and `zfs list`, correcting jails that were stopped, removed or
partially created while the CLI was not running. Dataset destruction uses a
bounded retry loop with backoff to tolerate `dataset is busy`, and teardown
removes `devfs` and `nullfs` mounts first.

### 🖥️ Execution Model

harry is a direct CLI with no general-purpose daemon. Normal commands run as an
unprivileged operator and delegate privileged host operations to the narrow
root-owned local `potter` helper service through a typed local protocol. The
helper owns or validates only configured managed resources and never exposes
arbitrary command execution or general network access. Observability remains
direct and daemon-free where host permissions allow; missing permissions fail
explicitly rather than silently degrading.

## 🗓️ Milestones

Effort assumes one engineer working 40 hours a week with agentic coding
assistance, basic-to-medium FreeBSD experience, and a home FreeBSD server used
as the test host. The estimate is roughly 55 attended engineer-days, scheduled
over 14 weeks with a final buffer week.

| Week | Dates | Scope |
| :--- | :--- | :--- |
| 1 | 7–13 Dec 2026 | Safety setup, `CommandRunner`, interfaces, CI coverage gate, state skeleton, Phase 1 spec |
| 2 | 14–20 Dec | `host-setup` and the ZFS adapter |
| 3 | 21–27 Dec | `pull`: download, checksum, extraction |
| 4 | 28 Dec–3 Jan | Image identity, escaping, state store, reconciliation |
| 5 | 4–10 Jan 2027 | Jail adapter, `run`, `ps` |
| 6 | 11–17 Jan | `exec`, `stop`, `rm`, teardown, crash recovery |
| 7 | 18–24 Jan | Dual runtime modes and interactive `-it` |
| 8 | 25–31 Jan | `pfctl` adapter and port mapping |
| 9 | 1–7 Feb | E2E harness, fixtures, failure injection |
| 10 | 8–14 Feb | Phase 1 hardening and coverage audit; Phase 1 complete |
| 11 | 15–21 Feb | `Jailfile` parser |
| 12 | 22–28 Feb | Build engine and layer caching |
| 13 | 1–7 Mar | Cache invalidation, `tag`, `history`; Phase 2 complete |
| 14 | 8–14 Mar | Documentation, CLI reference, example validation, audit |
| 15 | 15–21 Mar | Buffer and MVP release |

Issue tracking groups these weeks into three milestones: Phase 1 (weeks 1–10),
Phase 2 (weeks 11–13) and MVP release (weeks 14–15). Work is tracked in GitHub
issues and the `harry CLI` project board.

Phase 2 scope was expanded on 16 December 2026 with additional
Docker-compatible directives, modifiers and the compatibility reference; the
expanded scope and Phase 2 exit were delivered in v0.1.0. Phase 3 was
specified, implemented and exited in v0.2.0, which also performs the clean-break
rename to `harry`. Phase 4 was expanded to deliver rootless privilege separation
before virtual networking and was specified, implemented and exited in v0.3.0.
Phase 5 is scoped to generic OCI image distribution and Phase 6 covers advanced
build syntax; both remain subject to reviewed specifications.

## ⚠️ Risks and Mitigations

| Risk | Mitigation |
| :--- | :--- |
| `pf` rule errors lock out host SSH access. | Isolate all rules in the `harry` anchor, test against a dedicated pool and anchor, and keep console access before any privileged run. |
| `dataset is busy` when destroying recently stopped jails. | Unmount `devfs` and `nullfs` deterministically, then retry with bounded backoff. |
| The 100% coverage ambition slows iteration or distorts design towards over-mocking. | Enforce the gate per package from day 1, keep adapters thin, replay golden fixtures captured from a real host, and treat E2E as the source of truth. |
| Adapter fixtures drift from real FreeBSD output after an upgrade. | Stamp each fixture set with the FreeBSD version and command, pin the supported release, and refresh fixtures only as a reviewed change. |
| Characterisation tests assert what the code does rather than what it should do. | Pair every adapter test with E2E coverage of the same behaviour and review error-classification tables by hand. |
| Phase 1 address aliasing becomes permanent because the migration path is ignored. | Record `network_mode`, keep `NetworkManager` abstract and schedule Phase 4 explicitly. |
| A privileged helper becomes a root escalation path or blocks existing workflows. | Keep the protocol local, typed and capability-scoped; authenticate callers; validate paths and managed roots; cover authorization, path escape and helper-unavailable failures in unit and unprivileged E2E tests; keep admin bootstrap explicit. |
| A jail capability exposes host IPC or becomes a raw jail-parameter escape. | Expose only canonical granular `sysvshm`, `sysvsem` and `sysvmsg` capabilities mapped to private `new` namespaces; reject deprecated `allow.sysvipc`, `inherit`, raw `allow.*`, wildcards and unknown values before mutation; gate requests through root helper policy and cover isolation in E2E. |
| Build `RUN` output leaks secrets, floods terminals or becomes durable state. | Stream only redacted, sanitised, bounded lines through the helper boundary; clear successful TTY output by default and always retain bounded failure output; keep `--keep-run-output` terminal-scrollback-only and never persist output in state, events, image metadata/history/cache or logs; cover cancellation and write-failure cleanup in E2E. |
| Phase 4 expanded scope delays virtual networking or skips privilege checks. | Deliver the privilege-separation foundation first within Phase 4, build VNET networking on it, and treat both workstreams as required for the Phase 4 exit. |
| State drifts from reality after crashes or manual changes. | Reconcile against `jls` and `zfs list` on startup; verify teardown after failure injection. |
| Base image archives are corrupted or tampered with. | Verify SHA256 against published checksums, pin mirrors and fail closed. |
| Development happens on a non-FreeBSD host while all behaviour is FreeBSD-only. | Mock OS boundaries locally, cross-compile in CI and verify real behaviour only in a FreeBSD environment; report unverified areas. |
| Documentation promises commands that do not work. | Mark deferred capabilities explicitly in the README and validate documented examples in acceptance tests. |
| Docker compatibility becomes an open-ended promise. | Record the bounded compatibility matrix and phase subset, reject unsupported syntax clearly and defer advanced syntax to Phase 6. |
| OCI interoperability is promised beyond what registries or runtimes support. | Scope OCI to FreeBSD image format and distribution across generic OCI registries; verify a local test registry and reference interoperability examples (for example GHCR and Codeberg Packages); store platform metadata and fail explicitly on unsupported media, platforms or search APIs; do not claim Docker or containerd execution. |
| OCI layer export or import corrupts data or breaks ZFS identity. | Generate deterministic layers, verify digests and paths before mutation, bound decompression, and cover save/load round-trips and failure injection in E2E; keep the ZFS layer model canonical. |
| Healthcheck execution conflicts with the no-daemon CLI. | Resolved in Phase 3: `HEALTHCHECK` metadata is reported without a probe daemon. |
| Large files slow review and hide complexity. | Enforce the documented line limits in CI with a baseline ratchet and split existing offenders through follow-up refactors. |

## 🤝 Requirements Process

Describe the users, host and privilege assumptions, expected behaviour, failure
handling and verifiable acceptance criteria for each substantial feature before
implementation. Review the resulting specification and plan, including security
and operational risks, before creating implementation tasks.

Each phase above requires its own specification under `specs/`, using
`/speckit-specify`, `/speckit-plan`, `/speckit-tasks` and
`/speckit-implement` as appropriate. This document expresses intent; the
specifications and their reviewed plans are the authority for behaviour. The
constitution in `.specify/memory/constitution.md` governs how the work is done
and is amended only through a reviewed change.

## ❓ Assumptions and Open Decisions

- **Host baseline:** FreeBSD `14.5-RELEASE` and its patch levels on `amd64` or
  `arm64`, with ZFS required and `pf` enabled. The reference host runs
  `14.5-RELEASE-p5`. Older releases, including `14.4-RELEASE`, are unsupported
  and are not tested.
- **Test host:** a home FreeBSD server with a boot environment, a bhyve guest
  for isolated E2E, a dedicated file-backed test pool and console access.
  Production datasets and the live `pf` ruleset are never used for testing.
- **Kernel-version check:** `freebsd-version -k`, `-r` and `-u` are
  authoritative, because `uname` honours `UNAME_*` environment variables;
  `uname -K`, `-U` and `-m` are cross-checks. Patch levels are accepted, a
  release mismatch between the running kernel and the installed userland is an
  error, and an installed kernel with a newer patch level is a reboot-pending
  warning.
- **FreeBSD CI:** `vmactions/freebsd-vm@v1` provides the per-PR E2E job; a
  bhyve guest on the home server provides the isolated phase-exit run.
- **Phase 5 to 6 contents:** indicative only; each needs its own specification
  and may be re-sequenced. Phase 6 is unscheduled until its specification is
  reviewed.
- **Phase 4 scope and sequencing (delivered in v0.3.0):** Phase 4 combined
  rootless privilege separation and virtual networking in one numbered phase
  with one exit covering both deliverables. The privilege-separation foundation
  was delivered first within Phase 4 and virtual networking was built on its
  typed host-operation boundary. Phase 4 also added typed allowlisted jail
  capabilities limited to private `new` System V IPC namespaces; deprecated
  `allow.sysvipc`, inherited host IPC namespaces and raw jail parameters remain
  out of scope. Phase 4 also streams `RUN` build output progressively with
  ephemeral terminal retention and an opt-in scrollback flag, without durable
  build logs or persisted output. A timeboxed design spike resolved the helper
  transport, authentication, state ownership and failure model before the
  specification was finalised. Phase 4 default path ownership and the v0.2.0
  migration are defined in that specification and migration guide.
- **Phase 5 OCI scope:** Phase 5 adopts the OCI Image Specification and OCI
  Distribution Specification for FreeBSD image storage and transfer, with OCI
  Image Layout as the canonical archive format. Any OCI Distribution-compatible
  registry is supported; GHCR and Codeberg Packages are interoperability examples
  rather than hard-coded dependencies. Exact specification versions and
  registry search semantics are recorded in the reviewed Phase 5 specification.
  OCI Runtime Specification execution, Linux and Windows images, Docker Engine
  or containerd execution compatibility and Linuxulator remain out of scope.
- **Long-term first-party hub:** a first-party OCI registry or image hub
  (working name "Harry Hub") is a possible long-term direction after Phase 6;
  it is not scheduled, and Phase 5 remains generic OCI client distribution and
  interoperability.
- **Docker compatibility:** Dockerfile and CLI compatibility is incremental and
  bounded by the compatibility matrix; Phase 2 covers the FR-11 subset in
  strict Docker mode and the documented BSD profile, and Phase 6 covers
  advanced syntax, remaining Dockerfile forms, BuildKit modifiers and
  multi-stage builds.
- **Dataset name encoding:** identities are encoded byte-wise with a `_XX`
  escape, versioned as `encoding_version: 1` on the record and in a ZFS user
  property. A later encoder bumps the version and reconciliation renames the
  dataset idempotently, so the scheme can improve without losing data.
- **Canonical repository:** GitHub `geo-gaussian/harry` for v0.3.0 and
  planned releases, and the Go module path matches it. A move to Codeberg may
  follow after v0.3.0; the module path and import paths change in the same
  change if that move happens.

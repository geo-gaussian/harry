# 🧭 harry Constitution

<!-- cspell:ignore doas -->

## 🧱 Core Principles

### 🛡️ I. Safety First

The host is never left broken. The project MUST protect the FreeBSD host, its firewall, jails, datasets, state and sensitive configuration from destructive, irreversible, leaking or unsafe behaviour. All `pf` rules MUST be written only inside the `harry` anchor. Only `host-setup` MAY modify `/etc/pf.conf` and `/etc/devfs.rules`, and then only to manage tightly scoped, delimited `harry` blocks that preserve unrelated lines; every other command MUST NOT edit either file.

`host-setup` MUST create one retained `<path>.pre-harry` backup before its first change, validate a candidate `/etc/pf.conf` with `pfctl -nf` before atomic replacement, reload `pfctl` or `devfs` only after validation, restore or roll back on validation or reload failure, and never write files under `--dry-run`. It MUST report the exact planned changes and obtain interactive confirmation even under `--dry-run`, and MUST refuse non-TTY input without `-y`/`--yes`. Commands that change host state MUST be idempotent where the operation permits it and MUST report what they would change before changing it.

Teardown MUST release every resource that start-up allocated — clone, address and rules — and MUST tolerate partially created resources through bounded retries. Privileged or destructive tests MUST NOT run on a developer's host, against production datasets or against the live ruleset; they run only in an isolated FreeBSD environment. Secrets and host-specific details MUST NOT appear in source, logs, examples, fixtures, state or documentation.

### 🧩 II. Testable Seams

Business logic MUST NOT invoke host tools directly. `zfs`, `jail`, `jexec`, `jls` and `pfctl` are reached only through the `ZFSManager`, `JailManager`, `NetworkManager` and `StateStore` interfaces, over a `CommandRunner` that receives separate arguments and returns stdout, stderr and an exit code. Commands MUST stay thin: parse, validate, delegate, render. User input, image content and `Jailfile` content MUST NOT be interpolated into a shell. Host adapters MUST remain testable through fakes, golden fixtures and controlled seams so real behaviour can be verified without depending on a production host.

### ✅ III. Evidence Over Assertion (NON-NEGOTIABLE)

Every package, including adapters, MUST meet 100% statement coverage; only `main.go`, generated code and the thin `osExecRunner` wrapper are excluded. New or changed executable behaviour MUST come with focused tests, including failure cases. Adapter tests MUST replay golden fixtures captured from a real FreeBSD host, each stamp recording the release and the generating command.

E2E is the source of truth: a unit test that passes while E2E fails is a defect in the unit test. No capability may be documented, claimed or closed as complete without verification, and unverified platform gaps MUST be reported rather than implied.

### 📐 IV. Deterministic and Reversible Design

Identical inputs MUST produce identical outputs and identical build-layer hashes. Canonical identity MUST live in the state store; on-disk names are derived, escaped representations that record their encoding version so that the mapping can be migrated without losing data. State MUST be JSON written atomically, and a database or `cgo` dependency MUST NOT be introduced without evidence that JSON is insufficient. State-changing operations MUST be idempotent where the operation permits, atomic or able to resume after interruption, and reversible or accompanied by a rollback and migration path. Version persisted data and interfaces so compatibility and changes can be reviewed.

### ⚙️ V. Technology and Platform Constraints

The deliverable is a single Go binary (Go 1.27 or later) that runs on a base FreeBSD `14.5-RELEASE` installation on `amd64` or `arm64` without Python, Perl or third-party packages. CI MUST cross-compile both architectures and run a FreeBSD E2E job. The runtime target is FreeBSD; a developer's operating system MUST NOT be presented as a supported runtime or test platform, and documentation MUST describe the development host generically.

Normal CLI operation runs as an unprivileged operator and delegates privileged host operations to the single narrow root-owned local helper service (`potter`) over a Unix-domain socket with kernel-verified peer credentials and a closed typed operation allowlist. The helper is the only persistent harry service permitted: it may run as a foreground `harry helper serve` process started by rc.d using base FreeBSD tooling, and MUST NOT be a general-purpose daemon, scheduler, background observability collector, log daemon, remote HTTP/gRPC API or task queue; observability remains synchronous. Normal commands MUST fail closed when the helper is unavailable or denies a request and MUST NOT fall back to direct privileged execution, `sudo`, `doas`, setuid/setgid binaries or automatic privilege escalation. Root-only bootstrap and repair commands MUST remain explicit and separate from normal operation. Neither the CLI nor the helper MUST be installed setuid or setgid, and state files MUST NOT be world-readable. Downloaded archives MUST be verified against recorded checksums and MUST fail closed. Prefer simple, explicit designs and native capabilities; no unnecessary dependency or abstraction without a foreseeable second implementation should be introduced without evidence.

### ♻️ VI. DRY (Don't Repeat Yourself)

Every authoritative rule, check, template, fixture and implementation MUST have one canonical home. Shared checks and skills belong to capability modules or `sdd-template`, not copied into harry; reuse existing harnesses, fixtures and scripts instead of duplicating them. A local repetition MAY be retained only when sharing would create worse coupling or a less clear abstraction, and the reason MUST be recorded.

### 🧭 VII. KISS (Keep It Simple and Straightforward)

Prefer the simplest design that satisfies verified requirements. Avoid unnecessary layers, daemons, abstractions or custom machinery when a direct implementation or native capability is sufficient. The required FreeBSD isolation, safety, evidence and compatibility obligations still apply; complexity MUST have a present need, an explicit trade-off and a maintenance owner.

### 🌱 VIII. YAGNI (You Aren't Gonna Need It)

Build only what the reviewed phase requirements require. Do not add speculative abstractions, options, features or compatibility layers for hypothetical future phases. Future ideas stay in `BRD.md`, specifications or tickets until a real requirement and evidence exist.

## ⚖️ Governance and Amendment Rules

This constitution governs how work is done in this repository; `BRD.md` and the reviewed specifications govern what behaviour is required. Where the two appear to conflict, the specification decides behaviour and this constitution decides process, and the conflict MUST be raised rather than silently resolved. `AGENTS.md`, `CONTRIBUTING.md` and `DEVELOPMENT.md` carry day-to-day guidance and MUST stay consistent with this document. Generic SDD ticket, phase, pull-request, style and quality-check procedures live in those guidance documents and the `sdd-template` conventions rather than being duplicated here.

Merge authority rests with the maintainer. Agents and automation MUST open a pull request and stop there: passing checks make a pull request ready for review, not complete. An agent MUST NOT merge, squash, rebase or otherwise land a pull request, and MUST NOT push to the default branch, even when a session asks it to.

Amendments MUST be proposed by pull request against `.specify/memory/constitution.md`, reviewed by a maintainer, and carry an updated version line. The version follows semantic versioning: MAJOR for a removed or redefined principle, MINOR for a new principle or materially expanded guidance, and PATCH for clarifications that change no obligation. Every pull request MUST state its compliance with these principles and justify any deviation; unresolved violations block merge.

**Version**: 4.0.0 | **Ratified**: 2026-12-09 | **Last Amended**: 2026-12-31

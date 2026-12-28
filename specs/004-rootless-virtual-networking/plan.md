# 🗺️ Implementation Plan: Phase 4 — Rootless Privilege Separation and Virtual Networking

<!-- cspell:ignore Xucred doas PEERCRED rcvar -->

**Branch**: `hp-551/phase-4-plan-tasks` | **Date**: 27 December 2026 |
**Spec**: [spec.md](./spec.md)

**Input**: Reviewed Phase 4 specification (#540, amended by #625 and #629),
BRD FR-11, FR-20, FR-23, FR-25, FR-26 and FR-27, approved OD-36 to OD-44 and
the HP-531 spike verdict.

## 📝 Summary

Phase 4 replaces the root-privileged CLI with an unprivileged operator CLI
backed by one narrow root-owned helper service. The same binary provides an
internal root service entry point, an authenticated local Unix-socket
protocol, typed domain operations, managed-root confinement, separate
user/helper state and explicit root bootstrap/repair. All Phase 1–3 mutations
and new VNET operations cross that boundary.

The phase then delivers the clean-break configuration schema, managed
`epair(4)`/`bridge(4)` networks and VNET jails, a closed typed jail capability
surface for private-namespace System V IPC workloads, live progressive
streaming of `RUN` build output with ephemeral terminal retention,
non-interactive build-jail package bootstrap, architecture diagrams, migration
documentation and clean-host verification. Privilege separation, configuration
and helper state are foundational; virtual networking, typed capabilities and
streamed build output are built on top of them.

## 🧰 Technical Context

**Language/Version**: Go 1.27.4; existing `cobra`, `viper`, `pflag` and
`golang.org/x/sys` v0.51.0. No new module, cgo, database or third-party
service dependency. `x/sys/unix.GetsockoptXucred` provides FreeBSD peer
credentials.

**Primary Dependencies**: Go standard library/existing modules; OS tools `zfs`,
`jail`, `jexec`, `jls`, `ifconfig`, `pfctl`, `devfs`, `rctl`, `cpuset`,
`netstat`, `sysctl`, `pw`, `service`, `epair(4)` and `bridge(4)`.

**Storage**: User-private config/state/logs (`~/.harry/config.yaml`,
`paths.state` default `~/.harry/state`, `paths.log` default `~/.harry/logs`,
`0700` dirs/`0600` files); root helper policy
`/usr/local/etc/harry/potter.yaml` with `policy.allowed_capabilities`; root
helper state `/var/db/potter/`; socket `/var/run/harry/potter.sock`
(`root:harry`, `0660`); rc.d service `potter`
(`/usr/local/etc/rc.d/potter`, with `potter_enable="YES"` in
`/etc/rc.conf.d/potter`). Versioned JSON (including additive capability state
in `jails.json` v3) and append-only event/audit logs remain; ZFS remains the
image/layer/volume store.

**Testing**: focused unit tests with fakes, golden FreeBSD fixtures, helper
protocol/security/failure matrix, 100% per-package coverage, race tests,
FreeBSD 14.5 E2E and clean-host `amd64`/`arm64` exit evidence.

**Target Platform**: FreeBSD `14.5-RELEASE` `amd64`/`arm64`; dev hosts
cross-compile and run unit tests only.

**Project Type**: single Go CLI binary with an internal root service mode.

**Performance/Scale**: local Unix-socket control operations avoid polling and
background observers; 64 KiB control frames, 32 KiB stream payloads, 32
connections, 30s unary deadlines/5m stream idle timeouts, cancellable; one
host, one helper, multiple local operators, named IPv4 networks and VNET jails;
no IPv6, overlay, multi-host, remote API, general daemon or OCI support.

**Constraints**: short state locks plus ordered per-resource locks; no
privileged host command from normal CLI paths; no inline generated scripts;
jail capabilities default empty, accept only canonical private-namespace
values and never render deprecated `allow.sysvipc` or `inherit`; `RUN` output
is stream-only, redacted/sanitised/bounded and never persisted; 100% coverage
per package; British English and emoji headings; one-ticket PRs within 20
files/800 added lines.

**Execution model**: Phase 4 introduces one persistent root-owned local helper
service (`potter`) started by rc.d; it is a daemon in the process-model
sense, so Phase 4 MUST NOT claim to have no background processes. The helper is
a foreground `harry helper serve` process that rc.d backgrounds using base
FreeBSD tooling, with no third-party supervisor dependency. harry retains no
general-purpose daemon, container runtime, scheduler, background observability
collector or log daemon, HTTP/gRPC API or task queue, and observability stays
synchronous. Phase 4 documentation MUST use qualified wording and
`.specify/memory/constitution.md` Principle V MUST be amended through
`/speckit-constitution` with maintainer review to record the narrow helper
exception and remove blanket no-daemon wording.

## 🏛️ Constitution Check

*Gate: passed before Phase 0 and re-checked after Phase 1 design.*

| Principle | Result |
| :--- | :--- |
| I Host Safety First | Mutations stay within root-owned policy roots, helper state, managed datasets and delimited host blocks; privileged tests use isolated FreeBSD guests. |
| II Testable Seams | Protocol, policy, confinement, state and operations sit behind narrow interfaces with fakes; fixed binaries and separate arguments. |
| III Evidence Over Assertion | Every changed package targets 100%; security/VNET/package-bootstrap claims require E2E and clean-host evidence. |
| IV Specification Before Implementation | Work maps to reviewed FR-11/20/23/25/26/27 and OD-36 to OD-44; no Phase 5/6 scope is pulled forward. |
| V Deterministic and Reversible | Versioned JSON, atomic writes, journals, reconciliation and deterministic identities; migrations are explicit and reversible. |
| VI Programs in Files | Embedded rc.d/policy/generator templates live as files; scripts and fixtures stay in standalone files. |
| VII No Ticket, No Work | Planning ticket #551 owns these artefacts; one concrete ticket maps to each `TNNN` task under #528. |
| VIII–X Epics, Verification, Traceability | Tickets are direct children of #528 in the Phase 4 milestone; risk-proportional checks and traceability fields are recorded. |
| XI Clean Phase House | Phase 4 closes only after audit, documentation, migration, coverage and identical clean-host evidence; nothing incomplete is ticked. |

No violation requires a complexity exception.

## 📁 Project Structure

### Documentation and Design Artefacts

```text
specs/004-rootless-virtual-networking/
├── spec.md                 # Approved specification
├── plan.md                 # This plan
├── research.md             # Phase 0 implementation decisions R-43..R-53
├── data-model.md           # Entities, schemas, validation and transitions
├── contracts/
│   ├── build-output.md     # Live RUN stream frames, progress modes, redaction and bounds
│   ├── capabilities.md     # Typed jail capability allowlist, CLI, state and policy
│   ├── helper.md           # Protocol, policy, service and operation catalogue
│   ├── configuration.md    # User config schema, overrides and migration
│   └── networking.md       # Network/VNET CLI, IPAM, interfaces and pf rules
├── quickstart.md           # Runnable validation scenarios
└── tasks.md                # Generated after plan review (/speckit-tasks)
```

### Source and Operational Changes

```text
main.go                     # Internal helper mode routing; normal CLI entry
command/                    # helper, network, root/factories, command wiring
internal/helper/            # protocol/, policy/auth, confine/probe, state/leases,
                            # server/client, bootstrap/service, ops/ typed handlers
internal/config/            # Nested schema, strict validation/env, migration errors
internal/state/             # jails v3, legacy loopback validation, private paths
internal/vnet/              # Networks, IPAM, membership, bridge/epair lifecycle
internal/network/           # Bridge/epair, endpoints, pf/NAT adapters
internal/jail/              # VNET and typed capability config rendering, build-jail VNET
internal/build/             # Helper-backed apply/run/publish and package bootstrap
internal/lifecycle/, volume/, limits/, image/, jailimage/, observe/ # helper-backed seams
e2e/                        # Rootless helper, security, migration, VNET, bootstrap
scripts/, docs/             # Embedded templates, checks, phase-exit, migration/runbooks
```

**Structure Decision**: keep one Go CLI and thin command layer. The helper
server owns privileged adapters and typed operation handlers; the CLI uses
helper-backed implementations of existing host seams plus typed network
operations. Shared service logic stays behind injectable interfaces, so unit
tests use fakes and E2E exercises helper/VNET paths as root plus unprivileged
operators.

## 🧭 Implementation Milestones

| Milestone | Scope | Exit criteria |
| :--- | :--- | :--- |
| M0 Helper core | Protocol framing/strict schemas, peer auth, policy, confinement, helper state/journals/audit, service lifecycle, bootstrap/repair | Unit and FreeBSD E2E prove identity, denial, path/bounds rejection, stale-socket recovery and fail-closed behaviour. |
| M1 Config and rootless cutover | Nested schema/migration errors; helper-backed client seams and typed operations for Phase 1–3; ownership/state reconciliation | Representative rootless workflows pass with no privileged CLI path; legacy errors are actionable. |
| M2 Virtual networks and typed capabilities | Authoritative network/IPAM/membership state, bridge/epair/NAT/pf adapters, `network` commands, VNET lifecycle and legacy gating; typed capability policy/render/CLI/state after jails v3 | Contract, failure injection, capability isolation/restart and residue E2E pass; `pf` publishing remains functional. |
| M3 Build bootstrap, output and exit | Build-jail VNET and `ASSUME_ALWAYS_YES=yes`, live `RUN` output streaming with `--keep-run-output`, helper-backed build/copy/transfer, docs/diagrams/migration, constitution wording amendment, clean-host exit | Bootstrap/cache/override and live-output mode/redaction/cleanup tests, compatibility docs, constitution amendment and identical amd64/arm64 exit evidence complete. |

## 🧪 Verification Strategy

- Unit/fake tests: protocol bounds/strict decode, auth/policy, confinement,
  state/journals/audit, IPAM, bridge/epair commands, VNET config, typed
  capability validation/rendering/policy, live `RUN` line assembly/redaction
  across chunks/modes/bounds/write failures, package-bootstrap precedence and
  rollback.
- Contract tests: stable error codes, streaming ordering/cancel/EOF, descriptor
  validation, ownership denial, capability add/drop/inspect semantics, live
  output `log` record schema and quiet/keep precedence, config schema/env/legacy
  failures.
- FreeBSD 14.5 E2E: root helper plus unprivileged operators covering
  bootstrap/repair, allowed/forbidden callers, malformed/oversize frames, path
  escapes, unreadable bind/copy sources, stopped/restarted/stale helper,
  interrupted operations, config/state migration, private SysV IPC capability
  isolation/restart, live `RUN` progressive output/retention/redaction/cancel
  cleanup, VNET connectivity, `pf` publishing/NAT, package bootstrap and
  residue.
- Repository checks and clean-host `scripts/phase-exit.sh` extended for Phase 4,
  run identically on `amd64` and `arm64`; no unverified item is claimed.

## ⚠️ Risks and Mitigations

| Risk | Mitigation |
| :--- | :--- |
| Protocol or authorization weakness | Closed allowlists, bounded strict JSON, kernel peer credentials, default-deny policy, os.Root confinement, credential-dropped source probe and adversarial E2E. |
| Wide migration exceeds PR limits | One task per ticket/PR; helper core before domain groups; verified GitHub native stack for dependent layers. |
| User/helper state drift or cross-user leak | Helper-authoritative ownership/leases/journals; private user state never proves ownership; lock order, atomic writes, recovery and audited root repair. |
| VNET residue, subnet overlap or broken pf | Preflight validation, deterministic IPAM, journals, ordered rollback, reconcile/prune and interface/rule residue assertions. |
| Silent legacy conversion | Explicit legacy errors/migration guide; remove/recreate only; repair requires explicit action. |
| Package bootstrap leaks env/cache | Ephemeral runtime env copy only; exclude from metadata/hash/state/logs; override/cache-hit/failure tests. |
| SysV IPC capability exposes host IPC or becomes a raw parameter escape | Canonical granular `sysvshm`/`sysvsem`/`sysvmsg` mapped only to private `new` namespaces; reject `allow.sysvipc`, `inherit`, raw parameters and wildcards before mutation; gate by root helper policy and verify isolation in E2E. |
| Live `RUN` output leaks secrets, floods terminals or becomes persistent state | Stream bounded frames to the owning client, redact image ENV values across chunks/lines, sanitise control/ANSI bytes, bound per-line/tail memory, clear successful TTY tail by default, always retain bounded failure tail, keep `--keep-run-output` scrollback-only and never persist payload data; test cancellation and write failures in E2E. |
| Stale blanket no-daemon claims or helper naming drift | Use `potter` service/`potter_enable` rcvar, describe it only as the narrow privilege helper without franchise branding or affiliation claims, and publish qualified daemon wording plus the `/speckit-constitution` amendment before Phase 4 exit. |
| Privileged E2E unavailable locally | Unit/contract tests locally; privileged runs only in isolated FreeBSD 14.5 amd64/arm64 guests; report gaps. |

## 📌 Complexity Tracking

No constitution violations are introduced; no complexity exceptions are
required.

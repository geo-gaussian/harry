# 🔬 Phase 0 Research: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md)

**Recorded**: 22 December 2026, resolving implementation design for approved
OD-26 to OD-35. These are design decisions, not changes to the specification.

## 🧱 Storage and State

### R-26 — Versioned state and domain extension

**Decision**: keep JSON storage and extend `jail.Jail` with stop signal/timeout,
mounts, applied resource values and volume references, and
`jail.ImageConfig` with `StopSignal`, `Healthcheck`, `HealthcheckCleared` and
`Volumes`. Bump `jails.json` to v2 and `images.json` to v3; add `volumes.json`
v1. Existing v1/v2 readers migrate on read/write through atomic replacement and
schema validation; `ports.json`, `builds.json` and events remain v1. Every
mutation uses the existing lock and reconcile hook.

**Rationale**: preserves Phase 1/2 state and tooling, keeps recovery fields
explicit and avoids a database/daemon.

**Alternatives considered**: unversioned additive fields (rejected: no drift
detection); per-feature files (rejected: cross-record invariants become hard);
database (rejected by constitution).

**Verification**: migration fixtures for v1/v2, corrupt/newer schema errors,
round-trip fields, atomic write interruption and concurrent lock tests.

### R-27 — Log and observability persistence

**Decision**: capture each jail's combined workload stream under
`log_dir/logs/<jail-id>.log` with bounded metadata in state; logs survive
`stop` and remain until jail removal. `logs` reads file offsets with follow,
tail, since/until and timestamp options; `stats` and `system df/info` query
host facts through `runner`; `system events` reads `events.jsonl` using existing
append-only schema. Every query returns explicit unavailable fields on failure.
No background process or rotation daemon is introduced.

**Rationale**: simple durable logs, synchronous host facts and same event log
as Phase 1/2; no daemon.

**Alternatives considered**: journald/syslog capture (platform coupling and
permissions); in-memory buffers (loss on restart); background collector
(violates no-daemon).

**Verification**: fake log files with truncation/rotation, follow interruption,
event filter/time bounds, fake host command outputs/errors and JSON/template
rendering.

## 🗂️ Volumes, Mounts and Limits

### R-28 — Volume backend and mount semantics

**Decision**: named volumes are ZFS datasets under `<datasetRoot>/volumes/`
with records in `volumes.json`; mountpoints derive from an encoded name and
records carry ownership/labels/anonymous flag. Anonymous volumes receive
generated IDs for image `VOLUME` paths. Explicit bind mounts remain host paths
and never change ownership/propagation. Mount precedence is explicit target
mount > `--volumes-from` inherited mount > image `VOLUME`; duplicate inherited
targets fail unless identical. `--volumes-from` copies mount references from
existing source jails and keeps shared volumes protected while either jail
references them. `rm -v` and default `volume prune` remove only unreferenced
anonymous volumes; named volumes require explicit `volume rm` or
`volume prune -a`. Commit/export exclude mounted volumes.

**Rationale**: uses existing ZFS backend, gives deterministic ownership and
data safety, and implements Docker-like behaviour without host mutation.

**Alternatives considered**: directories under `data_dir` only (weaker space
control); automatic host `chown`/propagation (unsafe); copy mounts (loses
persistence and shared state).

**Verification**: fake ZFS/state tests for create/mount/detach/remove, path
escape/conflict/precedence, `--volumes-from` references, mount failure rollback,
volume prune/rm and persistence across jail removal.

### R-29 — Resource limits

**Decision**: validate and normalize supported CPU, CPU-set, memory, swap and
process-count values before mutation; apply through `rctl(8)` where the host
provides the resource, falling back to jail parameters only for values the jail
configuration supports. Store requested and applied values in the jail record;
`update` validates all values first and applies per-jail changes with rollback
to previous values on failure; removal clears limits. Unsupported host controls
fail explicitly.

**Rationale**: meets FR-18 without silently ignoring limits and keeps state
reconcilable.

**Alternatives considered**: permissive partial application (state drift);
shell interpolation of limit strings (unsafe); ignoring unsupported limits
(dishonest capability claims).

**Verification**: adapter table tests, invalid/unsupported values, partial update
rollback, running-jail update E2E and cleanup assertions.

## 🚦 Lifecycle and Jail-to-Image

### R-30 — Lifecycle operations and host tools

**Decision**: extend `internal/lifecycle` with validated state transitions:
`create` builds a stopped jail clone; `start`/`restart` reuse existing launch
config; `rename` updates state and jail name atomically; `pause`/`unpause` use
supported jail controls; `kill` validates signals; `attach` proxies stdio with
detach handling; `cp` uses safe host↔jail copy helpers with archive/symlink and
path-escape checks; `top` runs process listing through `jexec`/`ps` with
arguments separated; `wait` reads persisted exit codes and waits on host state;
`prune` operates only on stopped eligible jails. Every command reconciles and
records events.

**Rationale**: reuses Phase 1 launch adapters and safety rules; no host shell
interpolation; operations are independently testable with fake runner.

**Alternatives considered**: direct shell scripts (violates seam/file rules);
separate service per command (duplication); relying solely on `jls` state
(reconciles state drift poorly).

**Verification**: table-driven state-machine tests, fake signal/copy host
outputs, path/symlink attacks, interrupted cleanup, and E2E lifecycle journeys.

### R-31 — Jail-to-image transfer

**Decision**: implement `commit`/`diff`/`export`/`import` in
`internal/jailimage`. `diff` compares the jail cloned dataset with its image
snapshot; `commit` pauses or snapshots the jail filesystem, creates a new
immutable layer through existing build publication/digest helpers, applies only
validated metadata `--change` directives, and leaves the source unchanged on
failure. `export` streams a normalized safe tar excluding mounted volumes and
virtual filesystems; `import` validates archive bounds, traversal, symlink and
special-file policy before publishing a single-layer image. Tags inherit
Phase 2 duplicate-tag semantics.

**Rationale**: reuses deterministic layer identity and safe archive rules
without coupling to build context parsing.

**Alternatives considered**: flattening to a tar-only image without layers
(breaks history/digest); raw filesystem copy without snapshot (race risk);
allowing file-mutating `--change` (hidden side effects).

**Verification**: fixture trees for diff kinds, commit round-trip and metadata
changes, unsafe archive cases, read/write interruption, E2E commit/run/export/
import and residue checks.

## 🧩 Runtime Directives, Output and Build Feedback

### R-32 — Runtime directives and cache identity

**Decision**: extend `internal/jailfile` parser/validator for `VOLUME`,
`STOPSIGNAL` and `HEALTHCHECK` (`--interval`, `--timeout`, `--start-period`,
`--retries`, `CMD`/`NONE`), remove those three directives from the deferred
warning/skip policy, and include normalized directive values with the persisted
cleared marker in metadata and canonical layer hashes. `VOLUME` is cumulative;
`STOPSIGNAL` is last-value-wins and normalized to a valid signal; `HEALTHCHECK`
last-definition-wins with `NONE` clearing inherited metadata and recording
`healthcheck_cleared`. `harry inspect` and `history` expose normalized metadata
without secrets; no recognized standalone directive remains skipped after
Phase 3, while the warning channel remains for future deferred syntax and
existing modifier warnings.

**Rationale**: deterministic builds require directive handling in cache
identity; inherited metadata must be observable and testable.

**Alternatives considered**: metadata outside cache hash (stale layers);
runtime-only validation (parser errors late); executing healthchecks
(background daemon/behaviour outside Phase 3 model).

**Verification**: parser/validator tables, hash vectors/invalidation, metadata
inheritance/NONE tests, compatibility updates and E2E inspection.

### R-33 — Shared structured output

**Decision**: `internal/format` defines typed result records and renders table,
JSON and Go-template modes through one path. `--format` accepts `table`,
`json` or a Go template; `-q/--quiet` only affects commands that document it.
Renderers escape data, fail before mutation on invalid templates/formats and
keep table output stable. Listing/inspection handlers pass typed records, not
preformatted strings.

**Rationale**: one contract prevents per-command JSON inconsistency; templates
share the JSON data model.

**Alternatives considered**: per-command serializers (drift); template engine
over internal structs (accidental field exposure); JSON-only output (breaks
existing table UX).

**Verification**: contract tests for every record type and format, unknown
field/malformed template, encoding/write errors and table snapshots.

### R-34 — Build progress and `--progress` modes

**Decision**: `internal/build` emits typed progress records for plan/step start,
cache decision, warning, step completion/failure and final result through
`Options.Progress`; `command/build.go` writes them to stdout in normal mode,
errors remain stderr, and existing final result is preserved. `--quiet`/`-q`
suppresses progress/selection/warnings and writes only the final image
identity/digest on success. `--progress` accepts `auto`, `plain`, `tty` and
`rawjson`; `auto` selects terminal presentation on a terminal and plain
otherwise; `tty` falls back to plain when redirected; `rawjson` emits
newline-delimited JSON records for the full stream with no human text on
stdout. Skip/deferred warnings emit live when planning/execution determines
them. Redaction/bounded summarization is mandatory.

**Rationale**: satisfies the user's Docker-like feedback decision without
changing build semantics; record types make all modes testable and safe.

**Alternatives considered**: writing directly to a global stdout (couples
service/test); only final output (current UX defect); buffering progress until
completion (fails live requirement).

**Verification**: fake progress writer and CLI stdout/stderr tests for cache
hit/miss/no-cache, warnings, failures, quiet, all modes, invalid values,
closed stdout, raw JSON schema and secret redaction.

### R-35 — Integration, compatibility and phase exit

**Decision**: wire every new command/flag in `command/` with shared validation
and output helpers; update `docs/docker-compatibility.md`, README, CLI
reference, quickstart and phase-exit runbook; record every compatibility claim
with test/E2E evidence. Prune operations follow interactive confirmation/`-f`
rules and report failures per item. Phase 3 exit uses the identical clean-host
checklist and E2E evidence on amd64/arm64, with no unverified gaps claimed.

**Rationale**: keeps compatibility honest and ties implementation to the
constitution's evidence and file rules.

**Alternatives considered**: docs updates after all code (drift risk); ad hoc
phase verification (not reproducible).

**Verification**: `make check-docker-compat`, spelling/docs/YAML/length checks,
full E2E, `make audit-tickets`/phase-exit audit and recorded exit report.

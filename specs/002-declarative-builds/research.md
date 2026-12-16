# 🔬 Phase 0 Research: Phase 2 — Declarative Builds and Layer Caching

**Feature**: `002-declarative-builds` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md)

**Recorded**: 16 December 2026, resolving the implementation-design decisions
left open by the resolved OD-11 to OD-25 choices in the specification. Each
entry records the adopted decision, rationale, alternatives and the verification
that implementation must provide. No new third-party module is required.

## 🧱 Platform and Tooling

### 🧭 R-18 — Build-file discovery and profile resolution

**Decision**: `-f`/`--file` names one explicit path, resolved relative to the
process working directory, with no fallback if it is missing. Without `-f`, the
build service scans the build-context directory once and selects a regular file
whose basename matches a logical name in fixed order: `Jailfile`, `Potfile`,
`Potionfile`, `Dockerfile`. Matching is ASCII case-insensitive; comparison uses
a small ASCII-folding helper over raw filename bytes, never locale data.
Candidates within a logical name group are ordered by exact canonical spelling
first, then byte-wise lexicographic order; filesystem enumeration order is never
used. Multiple case variants produce a warning naming all matches and the
selected file. The selected path and resolved mode are reported for every build.

Mode classification uses the ASCII-folded basename: strict Docker mode for
`dockerfile`, suffixes `.docker`, `.dockerfiles` and `.dockerfile`; BSD mode for
`jailfile`, `potfile`, `potionfile`, suffixes `.jail`, `.pot`, `.potion`,
`.jailfile`, `.potfile`, `.potionfile` and every unknown name/extension.
`--strict-docker-mode` and `--strict-bsd-mode` override filename classification,
are mutually exclusive and fail before reading the file or taking the state lock.
`hp init` checks all case-insensitive `Jailfile` variants in the current
directory for overwrite protection.

**Rationale**: the order is deterministic across filesystems, keeps `Jailfile`
primary while allowing a Dockerfile to run unchanged, and makes explicit flags
unambiguous.

**Alternatives considered**: relying on `readdir` order (rejected: filesystem
dependent); case-sensitive matching (rejected by maintainer decision: typo-like
variations should still be recognised, with canonical tie-break); picking a mode
from file contents (rejected: surprising and ambiguous).

**Verification**: table tests for every basename/suffix, mixed-case variants,
canonical/lexical tie-breaks, no-match/missing-`-f`, flag conflict and precedence;
the directory-listing seam returns unsorted entries to prove order independence.

### 🧰 R-19 — Jailfile grammar, validation and deferred-syntax detection

**Decision**: a pure `internal/jailfile` lexer/parser reads UTF-8 build files
with Docker-compatible line handling for the supported subset: blank lines,
`#` comments and parser directives (`# syntax=`, `# check=`) are ignored;
instruction names are handled case-insensitively; default `\` line continuation,
quoting/escaping needed by supported arguments, shell strings and JSON arrays
are parsed without executing anything. Unsupported `# escape=` syntax fails as
Phase 6 rather than silently parsing incorrectly. The parser produces typed instructions
with original line numbers, normalised arguments, modifiers, source/destination
parts, shell/exec form and enough information to render deterministic metadata.
`COPY`/`ADD` support JSON-free argument forms only in Phase 2; JSON source forms
and wildcard source patterns, `ADD` remote/Git sources, `xz`/`zstd`, `--unpack`,
`ARG`, `ONBUILD`, heredocs, multiple `FROM`/stages, `COPY --from`,
`RUN --mount`/`--network`, `COPY --link` and unsupported modifiers are detected
and rejected with the line, reason and owning phase before host mutation.
Builder-side environment substitution (`$VAR`/`${VAR}`) is detected in
instructions where Docker performs it and rejected naming Phase 6; shell-form
`RUN`/`CMD`/`ENTRYPOINT` keep `$` for the jail shell.

Supported Phase 2 instructions are `FROM`, `RUN`, `COPY`, `ADD`, `ENV`,
`EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`, `ENTRYPOINT` and
`CMD`. Modifier parsing accepts `--chown=user[:group]`, `--chmod=<octal|symbolic>`
and repeated `--exclude=pattern` on `COPY`/`ADD` only. `ENV`, `LABEL` and
`MAINTAINER` keep last-value-wins semantics; `SHELL` requires a non-empty JSON
array. Unknown directives or malformed forms always fail with line and reason.

**Rationale**: a pure parser gives exhaustive tests and prevents any
host/resource work before validation. Explicit phase classification makes
unsupported constructs honest instead of silently literal.

**Alternatives considered**: a generic line splitter (rejected: cannot validate
quoting/JSON/line continuation reliably); executing Dockerfile parsing through
host tools (rejected: non-portable and violates the pure-meaningful-seam
principle); treating deferred syntax as comments (rejected: produces silently
wrong images).

**Verification**: table-driven parser tests using verbatim Dockerfile snippets,
line-number/error assertions, warning-vs-failure tables for every deferred
construct, quoting/escaping/continuation cases and fuzz inputs without panics.

### 🧾 R-20 — Strict Docker and BSD profile separation

**Decision**: one parser and metadata model serve both profiles; the resolved
profile is carried through validation, copy/archive application, hashing and
cache identity. Strict Docker mode matches Docker semantics for supported
syntax, including source-path normalisation and ownership/permission defaults.
BSD mode shares grammar/runtime/warning behaviour but applies the resolved
superiority differences: rejects absolute and `..` source paths; rejects path
expressions escaping above the image root; defaults copied/extracted ownership
to `root:root`, ignores implicit tar UID/GID and uses `--chown` as the only
ownership override; preserves ordinary permission bits while stripping implicit
setuid/setgid with a warning; honours explicit `--chmod` special bits with a
warning; applies stricter archive validation and decompression/resource bounds.
BSD mode is the only surface for future non-Docker extensions; no Phase 2
extensions beyond these rules are added. `--chmod` accepts Docker octal and
symbolic syntax in both modes. Simplicity alone never justifies a profile
difference.

**Rationale**: a single grammar avoids two parsers and mode-specific syntax
drift, while an explicit profile contract makes every intentional divergence
testable and documented.

**Alternatives considered**: separate BSD parser/dialect (rejected: duplicate
maintenance and rename confusion); making BSD mode merely an alias of Docker
mode (rejected: does not provide the requested superior FreeBSD-first policy).

**Verification**: a profile matrix test suite covering every differing path,
ownership, permission, special-bit and archive case, plus shared cases proving
identical grammar/runtime/warning results.

### 🧩 R-21 — Image metadata, `ENTRYPOINT`/`CMD` composition and jail application

**Decision**: add immutable `CommandSpec` values (`Form` exec/shell plus value
list/string) and an `ImageConfig` value to the image domain types, carrying
`Env`, `Expose`, `WorkDir`, `User` (raw and resolved numeric identities),
`Shell`, `Entrypoint`, `Cmd`, `Labels` and `Maintainer`. Every metadata
instruction updates the in-memory config in instruction order; child
`ENTRYPOINT` resets inherited `CMD`; only the last definition of each command
takes effect. Effective command resolution implements the complete Docker matrix
in `contracts/jailfile.md`: exec `ENTRYPOINT` appends runtime args and replaces
`CMD`; no `ENTRYPOINT` replaces `CMD` with runtime args as an exec array;
shell-form `ENTRYPOINT` ignores `CMD` and runtime args; shell forms use the
image `SHELL` (default `/bin/sh -c`); no `ENTRYPOINT`, `CMD` or runtime command
is a clear error at `hp run`. `USER` names are resolved against the image's
`/etc/passwd` and `/etc/group` during the build step and stored numerically for
runtime; `--chown` uses the same resolution. `LABEL` supports Docker key/value
quoting, escaping, multiple pairs and last-value-wins; `MAINTAINER` stores the
deprecated author string. `ENV` values are never printed in history, logs,
events or errors.

The jail adapter receives resolved command, environment, working directory and
user through extended `jail.Params` and renders them into the per-jail config or
an internal start helper using FreeBSD 14.5 jail(8) behaviour verified by tests;
no untrusted value is interpolated into a host shell. Build `RUN` and `hp run`
share the same command/form rendering rules.

**Rationale**: storing the form as well as the values is necessary for exact
composition; resolving names during the build matches Docker and prevents
runtime guest lookups from changing behaviour.

**Alternatives considered**: storing only a flattened argv (rejected: loses
shell-form behaviour and `CMD` reset semantics); resolving image users on the
host at `hp run` (rejected: can disagree with image `/etc/passwd` and is a host
lookup risk); shelling out to `sh -c` on the host (rejected).

**Verification**: table tests for every matrix row, inherited/overridden
metadata, shell/exec forms, user/group resolution and missing-command errors;
jail configuration fixtures; E2E runs through the real jail adapter.

## 🏗️ Build Engine and Storage

### 🗂️ R-22 — ZFS layer layout and working-clone lifecycle

**Decision**: `host-setup` extends the dataset hierarchy beneath the configured
root with `layers` and `build` (keeping `potions` and `jails`). Each persistent
layer is a read-only snapshot named `@layer` on a dataset
`<root>/layers/<layer-id>`, where `<layer-id>` is the 64 lowercase hex digits of
the SHA256 layer hash. Layer datasets carry user properties naming the layer
hash, parent identity and resolved mode for recovery. A pulled base image keeps
`<root>/potions/<encoded-image>@base` as its root snapshot. A cache-miss step
creates working clone `<root>/build/<build-id>`, applies the instruction, takes
`<working>@layer`, renames the working dataset to the final `layers/<layer-id>`
path (so the working clone path is gone and no separate destroy is possible if a
clone dependency has attached), and records its state; any failure destroys the
working dataset recursively including any staging snapshot. Working clones are
mounted only while a step needs filesystem access (copy/ADD/modifier/user
resolution/RUN) and unmounted before publication/cleanup with bounded retries.
Shared layer datasets and their ZFS clone dependencies are destroyed in reverse
dependent order only when no image, tag, jail or dependent layer references
them. Built images point at their top layer dataset/snapshot for `hp run`.

**Rationale**: explicit `layers/` and `build/` prefixes make reconciliation and
orphan cleanup deterministic; hash-based dataset names avoid identity/path
overloads and work with the existing ZFS adapter; renaming a successful working
clone avoids fragile clone/promote re-parenting while still removing the
temporary working path.

**Alternatives considered**: storing layers under a per-image path (rejected:
duplicates shared layers and complicates tag removal); using a database/index
for layers (rejected: JSON state and ZFS properties suffice); `zfs promote`
re-parenting (rejected: unnecessary complexity and more failure points).

**Verification**: adapter call-sequence tests, ZFS fixture replay, missing/busy
dataset classification, injection at clone/apply/snapshot/rename/mount/unmount
points proving no orphan working clone or snapshot and retained completed
layers.

### 🔢 R-23 — Canonical layer hash and built-image digest

**Decision**: layer identity is `sha256:<hex>` over a domain-separated,
length-prefixed canonical byte encoding (`harry-potter-layer-v1`) containing:
parent layer identity (base image digest for the first step; previous layer
identity afterward); resolved profile (`docker` or `bsd`); instruction kind and
form; normalised arguments; sorted modifier names/values; skipped-directive
classification; and, for `COPY`/`ADD`, a canonical sorted tree digest of selected
relative paths, entry types, permission/ownership attributes and modifiers,
symlink targets, and file content or raw archive bytes. File/directory traversal
never includes timestamps, host paths, UID/GID from the build host, excluded
paths, unrelated environment, or secret values; `ENV` values are included in the
hash input only through their encoded value fields and are never surfaced.
Length prefixes and domain tags avoid concatenation ambiguity. The canonical
encoding is specified in `contracts/build.md` and shared by cache lookup,
history and tests.

A pulled base image's layer identity is its canonical image digest (archive
SHA256). A built image's digest is its top layer identity; ordered layers are
base-to-top and tags resolve to that digest without copying layers. Changing the
resolved profile or skipped-directive handling therefore changes downstream
layer identities and prevents cross-profile cache reuse.

**Rationale**: an unambiguous byte encoding makes identical inputs produce
identical hashes on every host and architecture; profile/skip inclusion prevents
silent collisions between Docker/BSD behaviour or skipped versus implemented
directives.

**Alternatives considered**: JSON marshalling with default map order (rejected:
ordering and field-evolution ambiguity); hashing only the final filesystem tree
(rejected: loses instruction/parent/modifier cache semantics); excluding
modifiers (rejected: `--chmod`/`--chown` changes must invalidate).

**Verification**: fixed hash vectors for every instruction/form/profile/modifier,
length-prefix/collision boundary cases, excluded-file stability, archive/plain
file cases, metadata preservation of redaction and profile-change invalidation.

### ♻️ R-24 — Cache lookup, `--no-cache`, lock and failure semantics

**Decision**: `hp build` acquires the state lock before parsing or any mutation
and holds it for the build. Cache lookup for a computed layer identity requires
both a matching layer record and the corresponding `layers/<id>@layer` snapshot;
a hit additionally validates the ZFS property and reuses the snapshot without
creating a working clone or build jail (metadata is recomputed from the
instruction plan). A miss creates a working clone and applies the step in
instruction order. `--no-cache` bypasses cache lookup and executes every step in
a fresh working clone; if the resulting layer identity already exists, the
engine compares the rebuilt tree/attributes against the immutable layer and, if
they differ, fails with an explicit immutable-layer conflict naming the layer
and leaves state/images unchanged rather than overwriting content-addressed
data; identical results reuse the existing immutable snapshot. On any failure,
the active build transaction and working clone/snapshot, build jail,
temporary config and ephemeral address are cleaned and a failure event is
appended; cached completed layers and their records remain reusable and no
image/tag is registered. Build interruption is covered by the same cleanup path
and next-command reconciliation.

**Rationale**: deterministic instruction-based keys are required by FR-080;
comparing before overwrite protects shared immutable layers and makes
`--no-cache` behaviour honest for cache collisions.

**Alternatives considered**: blindly overwriting a layer snapshot (rejected:
breaks shared tags/jails and content addressing); silently reusing without
executing `--no-cache` (rejected: violates FR-086); hashing external package
mirror state (rejected by spec cache locality and would make builds
non-deterministic).

**Verification**: cache-hit no-execution tests, `--no-cache` execution and
collision paths, lock contention, failure injection at each step, interrupted
build reconciliation and event recording; E2E cache hash reuse/invalidation.

### 🗃️ R-25 — Phase 2 state schema and migration

**Decision**: extend `images.json` to `schema_version: 2` with:
- tag/image records that preserve Phase 1 `jail.Image` fields and add
  `kind` (`pulled`/`built`), `layers` (ordered layer identities), `base_image`
  (digest/identity for built records), `config` (`ImageConfig` metadata) and
  format/instruction data needed by `history`;
- top-level `layers` records (hash/identity, parent, profile, instruction
  summary, dataset, snapshot, size, created time, skipped/phase markers); tag
  aliases remain one `jail.Image` record per tag identity sharing the digest,
  layer chain, metadata and dataset references.

Add `builds.json` (`schema_version: 1`) for active build transactions: build
ID, selected path/profile, current step/parent, working dataset, staging
snapshot, build jail name/config path, ephemeral address, timestamps. Keep
`jails.json`, `ports.json`, `events.jsonl` at schema version 1. `state.Store`
gains load/save methods for the new/updated documents and typed errors.
`LoadImages` accepts v1 and v2; readers construct the v2 in-memory form for v1
without writing. The first mutating image/state operation rewrites v1 atomically
as v2 and appends a `state.migrate` event; unknown/newer versions are refused
without writing, corrupt files are never overwritten. All files remain `0600`
under `0700`, use atomic temp/fsync/rename, and layer/tag updates happen under
the same state lock as the build transaction.

**Rationale**: a versioned schema makes tag aliases, shared layers and built
metadata explicit while preserving Phase 1 pulled images without a separate
database; `builds.json` gives deterministic crash cleanup.

**Alternatives considered**: keeping schema version 1 with optional fields
(rejected: old binaries could rewrite away aliases/layers and migration is
unversioned); separate SQLite/embedded store (rejected by constitution V);
storing active build state only by naming conventions (rejected: ephemeral
addresses/config/busy cleanup are harder to reconstruct safely).

**Verification**: migration from representative v1 images/state, read-only v1
loading, atomic crash points, newer/corrupt refusal, lock/event tests and
reconcile of stale `builds.json` entries.

### 🏷️ R-26 — Tags, history, shared-layer removal and reconciliation

**Decision**: `tag SOURCE TARGET` resolves source by tag or digest, creates or
moves `TARGET` as an alias to the source digest/layer chain, leaves layers
untouched and is idempotent for an identical target. `history IMAGE` renders the
ordered base-to-top chain with each layer identity, instruction summary and
metadata form summary, is read-only and redacts `ENV` values/secrets; it works
without root. `images` lists pulled and built records (one row per tagged
reference, with digest/size/age); `rmi REPO:TAG` removes only that tag when
another tag, jail or dependent built image references the digest, refuses
naming references when the last tag or a shared layer is still in use, and
destroys unreachable layer datasets in reverse dependency order when the last
reference disappears. Reconciliation validates active build records, removes
orphan working clones/staging snapshots/build configs/ephemeral jails/address
leases, repairs/records image references, preserves completed layers and reports
unresolvable layer datasets; interruptions never delete completed cached
layers.

**Rationale**: tags as aliases satisfy OD-13 and shared provenance, while
dependency-aware removal and reconcile prevent destroying shared snapshots or
leaking build resources.

**Alternatives considered**: copying datasets on adding a tag (rejected: expensive and
breaks shared-layer identity); deleting layers eagerly on failed builds
(rejected: loses cache progress required by FR-090/FR-091).

**Verification**: tag move/idempotence, history redaction, reference-count and
dependent-image matrices, reverse-order destroy failures, reconcile orphan
cleanup and E2E shared-layer teardown.

## 🚀 Build Runtime

### 🪄 R-27 — Ephemeral build jail execution and visibility

**Decision**: a cache-miss `RUN` creates a temporary jail named
`hp-build-<build-id>` (10-hex ID) with a generated config file under
`<data_dir>/build/<build-id>.conf` mode `0600`, using the Phase 1 jail adapter
through a dedicated build-jail seam. The seam renders/executes shell-form or
exec-form commands with the image `SHELL`/environment/workdir/user, passes
arguments separately, captures bounded stdout/stderr and the exit code, and
tears the jail/config down after the step. Build jails are not written to
`jails.json`, never appear in `hp ps`, do not publish ports and are removed on
failure or interruption; next-command reconcile cleans any named build jail
left by a crash. `RUN` failures name the instruction and bounded stderr and
prevent any image/tag registration.

**Rationale**: isolating builds in a real jail while keeping them out of user
state preserves Phase 1 safety and ensures build output cannot leak into
`ps`/state while still allowing package installation.

**Alternatives considered**: running host commands directly with `chroot`
(rejected: host-safety and isolation failure); marking build jails as user
jails (rejected: visibility and cleanup semantics); retaining a persistent
build daemon (rejected: no-daemon constitution).

**Verification**: fake jail seam tests for args/shell/env/workdir/user and
failure cleanup, adapter fixtures for generated config/start/stop, E2E proving
hidden visibility, exit propagation and no orphan after failure.

### 🌐 R-28 — Build network, address lease and ephemeral resolver

**Decision**: network-dependent `RUN` steps use the Phase 1 shared host network
stack. Each active build uses an ephemeral address lease recorded in
`builds.json` (selected from the configured loopback subnet while excluding
recorded user addresses and existing host aliases), added/removed through the
loopback address seam and released during failure/cleanup/reconcile. The build
jail receives temporary resolver configuration from a host file seam (normally
`/etc/resolv.conf`) for the step; the config is injected only into the working
clone for the jail, is excluded from or removed before the layer snapshot and
working-clone cleanup, and never appears in image layers, state, events or
logs. If an image already carries resolver configuration, the builder preserves
it intact and still removes any temporary host-supplied override before
snapshot. Package installation commands receive the FreeBSD image's configured
repositories and run inside the jail; failures/timing out clean the step as in
R-24. Shared-stack reachability limits are documented; `RUN --network` and
isolated network modes remain Phase 6, with VNET migration in Phase 4.

**Rationale**: this is the only way to make real Dockerfile `pkg install`
steps work in Phase 2 while keeping Phase 1 networking and not leaking
host-specific data into immutable layers.

**Alternatives considered**: disabling build network (rejected: common
Dockerfiles fail); waiting for Phase 4 VNET (rejected: outside phase);
copying host `resolv.conf` permanently (rejected: host data in layers); giving
build jails user-visible allocations (rejected: leaks into `ps`/state).

**Verification**: unit seams for address lease/resolver injection/cleanup,
layer content assertions proving no resolv.conf or host data, failure/timeout
cleanup, E2E network-dependent `RUN` and reconcile of crashed build leases.

## 🔐 Host Configuration and Verification

### 🛡️ R-29 — Managed host configuration and #177 sequencing

**Decision**: implementation starts with the separately reviewed
`/speckit-constitution` amendment to Principle I and research decision R-11,
updating Phase 1 spec/plan/tasks to record the FR-006 supersession. Then
`host-setup` uses a pure-ish managed-file seam for `/etc/pf.conf` and
`/etc/devfs.rules` with delimited `harry-potter` blocks, preserves unrelated
lines, creates one timestamped/backup file only on first change, validates a
candidate `/etc/pf.conf` with `pfctl -nf` before atomic replacement, reloads
with `pfctl -f`, and restores the backup on validation/reload failure. For
`/etc/devfs.rules`, it reuses an existing `[harry-potter=N]` ruleset or
chooses the lowest unused number, writes the managed block and reloads `devfs`.
By default it reports checks/planned changes and asks for confirmation even
under `--dry-run`; non-TTY input without `-y`/`--yes` refuses with no changes,
`-y`/`--yes` skips prompts, and `--dry-run` never writes files. Decline exits
non-zero with no changes. Existing `--force` keeps dataset-root semantics.
Rollback instructions and clean-host E2E/runbook updates are part of the same
work. The file seam, prompt/terminal seam and command reload seam are testable
without touching a developer host.

**Rationale**: separating reviewed permission from implementation satisfies
constitution governance and gives host-setup a single safe owner for clean-host
preparation while preserving operator firewall lines and SSH access.

**Alternatives considered**: retaining manual edits (rejected by clean-host
Phase 2 goal); editing pf.conf in lifecycle commands (rejected by Principle I);
rewriting whole files (rejected: destroys operator configuration and is unsafe).

**Verification**: unit tests for insertion/conflict/ruleset selection/backup/
validation/reload/rollback/prompt/TTY/`-y`/dry-run; fixture replay for pfctl;
isolated clean-host E2E proving SSH remains reachable and teardown is
idempotent; docs audit confirms no manual prerequisites remain.

### 📊 R-30 — Compatibility reference updates and evidence

**Decision**: each implementation change that verifies a Phase 2 feature
updates the matching row in `docs/docker-compatibility.md` to `Supported` (or
leaves it `Planned`/`Partial` with the correct phase and note), refreshes the
README badge counts and runs `make check-docker-compat` in the same change.
Build-profile/discovery/warning guidance remains aligned with the contracts;
no row becomes `Supported` without unit and E2E/hardware evidence. Fixtures
remain separate reviewed captures with release/command stamps.

**Rationale**: keeps the public claim and evidence coupled as required by the
constitution and the merged compatibility documentation.

**Alternatives considered**: batch-updating compatibility rows at the end
(rejected: drifts and hides missing evidence); manual unchecked badge
(rejected: existing CI check enforces counts).

**Verification**: `make check-docker-compat`, docs/spelling/link gates and
per-PR row/badge review.

### 🧪 R-31 — Complete amd64/arm64 Phase 2 exit parity run

**Decision**: at the Phase 2 exit, the same complete acceptance checklist and
E2E suite runs from clean hosts on the pinned FreeBSD 14.5 amd64 host and a
FreeBSD 14.5 arm64 environment (native or emulated, recorded with
hypervisor/emulator/patch level). If the HP-081 verdict (#143, R-32) produces a
reproducible local QEMU arm64 runner, use it; otherwise use native arm64 or a
Graviton-style environment. Both runs cover discovery/modes/flags,
`host-setup` confirmation/dry-run/idempotence/teardown, pull/aarch64 archive
verification, init, build/cache/invalidation/failure cleanup, all directives
and modifiers, labels/maintainer, full `ENTRYPOINT`/`CMD` matrix, deferred
warnings/failure policy, tag/history/shared-layer removal, run/ps/exec/stop/rm
and port publishing with zero residue. Architecture-independent semantics,
metadata, permissions, identical-input cache hashes for the same arch inputs,
output schemas, exits and errors must match; expected architecture differences
(`uname -m`, base archive checksum/digest, package paths) are recorded side by
side. Emulation is functional parity only, not performance/timing; any
unverified required item blocks closure and the parity claim; no minimal smoke
substitutes. The phase-exit script/runbook is updated to execute/document both
runs and the report records commands, outputs, results and clean-state proof.

**Rationale**: the MVP claims identical Phase 2 behaviour on both supported
architectures; a full identical checklist with side-by-side evidence is the
only defensible proof.

**Alternatives considered**: minimal arm64 smoke (rejected by OD-18); deferring
to Phase 3 (rejected: weakens MVP and evidence); performance benchmarking under
emulation (out of scope).

**Verification**: phase-exit report containing both environments and commands,
complete pass/fail parity matrix, expected-difference notes, clean-host
verification and links to durable evidence issues/tags (not expiring
workflow artefacts).

### 💻 R-32 — Local QEMU+Vagrant arm64 exit environment enabler (HP-081, #143)

**Decision**: reactivate HP-081 inside Phase 2 as an early timeboxed discovery
spike. It evaluates a FreeBSD 14.5 `aarch64` guest using **QEMU virtualization
managed through the Vagrant CLI, a reusable Vagrant box and a checked-in
Vagrantfile** on the chosen supported host(s). It verifies SSH/rsync/root
provisioning, box provenance/checksum/reset and provider-plugin compatibility,
`scripts/test-env.sh`, ZFS, `jail`, `pf`, `lo1` and a manual `hp` command inside
emulation, and records whether the full Phase 2 acceptance checklist (including
package-install `RUN`, builds, jails and timing) is practical under emulation.
The verdict records whether the QEMU+Vagrant reusable-box workflow is viable
for the arm64 exit; direct QEMU without Vagrant is only a fallback if the
Vagrant integration is impractical, and native arm64/Graviton is the fallback
if emulation is too slow or unavailable. It creates a follow-up implementation
ticket to wire the chosen reproducible arm64 environment into the Phase 2 exit
procedure if viable. HP-081 is an enabler only: #178 still requires the
identical complete checklist evidence, and emulation is functional parity only,
never performance/timing. The spike follows the timebox, Discussion #142,
`spike/HP-081` protected-tag evidence and no-release rules.

**Rationale**: it gives maintainers and developers a reproducible local arm64
clean-host path for the Phase 2 exit when native arm64 capacity is unavailable,
without weakening the parity requirement or blocking on unproven tooling. A
reusable box plus Vagrantfile adds declarative lifecycle, versioned provenance
and clean reset over ad-hoc QEMU commands.

**Alternatives considered**: direct-QEMU-only ad hoc commands as the primary
path (rejected: loses a reusable, declarative Vagrant workflow; retained only
as a fallback if Vagrant integration is impractical); assume an ad hoc emulated
VM works without recording prerequisites (rejected: not reproducible); require
native hardware without investigating local QEMU (rejected: cost/availability
risk); create a full arm64 CI runner before proving feasibility (rejected:
spike first).

**Verification/evidence**: HP-081 spike findings and verdict in Discussion
#142, evidence commit under `spike/HP-081/` carrying README, patch, base commit
and sanitised logs with annotated protected tag; feasibility/timing outcome for
the full checklist; follow-up implementation ticket for the chosen arm64 exit
environment; final Phase 2 exit report records the environment and side-by-side
amd64/arm64 results.

## 🧪 Evidence to Capture During Implementation

- Golden parser/profile/composition tables from verbatim Dockerfile snippets.
- Hash vectors and cache/failure state tests, including schema v1→v2 migration
  and crash points.
- ZFS adapter fixtures for layer snapshot/dataset operations with FreeBSD
  release and command provenance.
- Clean-host E2E transcripts for `host-setup`, managed blocks, build/run/tag/
  history/rmi and zero-residue teardown on amd64 and arm64.
- Updated compatibility rows and badge evidence as each feature verifies.
- Phase-exit report with side-by-side amd64/arm64 results, expected differences
  and any recorded blockers; no capability is marked complete without this
  evidence.

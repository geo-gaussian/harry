# 🧭 harry-potter Constitution

## 🧱 Core Principles

### 🛡️ I. Host Safety First

The host is never left broken. All `pf` rules MUST be written only inside the
`harry-potter` anchor. Only `host-setup` MAY modify `/etc/pf.conf` and
`/etc/devfs.rules`, and then only to manage tightly scoped, delimited
`harry-potter` blocks that preserve unrelated lines; every other command MUST
NOT edit either file. `host-setup` MUST create one retained
`<path>.pre-harry-potter` backup before its first change, validate a candidate
`/etc/pf.conf` with `pfctl -nf` before atomic replacement, reload `pfctl` or
`devfs` only after validation, restore or roll back on validation or reload
failure, and never write files under `--dry-run`. It MUST report the exact
planned changes and obtain interactive confirmation even under `--dry-run`, and
MUST refuse non-TTY input without `-y`/`--yes`. Commands that change host state
MUST be idempotent where the operation permits it and MUST report what they
would change before changing it. Teardown MUST release every resource that
start-up allocated — clone, address and rules — and MUST tolerate partially
created resources through bounded retries. Privileged or destructive tests MUST
NOT run on a developer's host, against production datasets or against the live
ruleset; they run only in an isolated FreeBSD environment.

*Rationale*: the CLI runs as root on infrastructure the operator depends on, so
a firewall or dataset mistake can cost access to the host itself. The narrow
managed-block exception is limited to `host-setup` because clean-host readiness
requires it, and it remains bounded by backups, syntax validation, rollback and
explicit confirmation so unrelated firewall configuration and SSH access
survive.

### 🧩 II. Every Host Interaction Behind a Testable Seam

Business logic MUST NOT invoke host tools directly. `zfs`, `jail`, `jexec`,
`jls` and `pfctl` are reached only through the `ZFSManager`, `JailManager`,
`NetworkManager` and `StateStore` interfaces, over a `CommandRunner` that
receives separate arguments and returns stdout, stderr and an exit code.
Commands MUST stay thin: parse, validate, delegate, render. User input, image
content and `Jailfile` content MUST NOT be interpolated into a shell.

*Rationale*: all real behaviour is FreeBSD-only while development is not, so
these seams are what make the work verifiable off-host.

### ✅ III. Evidence Over Assertion (NON-NEGOTIABLE)

Every package, including adapters, MUST meet 100% statement coverage; only
`main.go`, generated code and the thin `osExecRunner` wrapper are excluded. New
or changed executable behaviour MUST come with focused tests, including failure
cases. Adapter tests MUST replay golden fixtures captured from a real FreeBSD
host, each stamp recording the release and the generating command. E2E is the
source of truth: a unit test that passes while E2E fails is a defect in the unit
test. No capability may be documented, claimed or closed as complete without
verification, and unverified platform gaps MUST be reported rather than implied.

*Rationale*: coverage and E2E are the only defence against characterisation
tests that assert what the code happens to do instead of what it must do.

### 📐 IV. Specification Before Implementation

Each phase MUST have a reviewed specification under `specs/` before
implementation; the BRD records intent and acceptance criteria, not proof that a
capability exists. Work MUST stay within the current phase, and later-phase
behaviour MUST NOT be pulled forward without a reviewed specification.
Behaviour-changing work follows specify → plan → tasks → implement with review at
the specification and plan gates. Where a phase simplifies a long-term design,
the specification MUST record the simplification and its migration path so that
it is reversible rather than silent.

### 🔁 V. Deterministic and Reversible Design

Identical inputs MUST produce identical outputs and identical build-layer
hashes. Canonical identity MUST live in the state store; on-disk names are
derived, escaped representations that record their encoding version so that the
mapping can be migrated without losing data. State MUST be JSON written
atomically, and a database or `cgo` dependency MUST NOT be introduced without
evidence that JSON is insufficient. Simplicity wins: no daemon, no unnecessary
dependency and no abstraction without a second implementation on the horizon.

### 📜 VI. Scripts and Programs Live in Files

Executable programs and shell scripts MUST live in standalone files, normally
under `scripts/`, and MUST be invoked by path. Workflow `run:` blocks, Makefile
recipes, CI configuration, Go source and other project code MUST NOT embed
multi-line shell commands, scripts or programs inline; only a single command
or script invocation is permitted. Single-line command invocations, including
one-line `awk` or `sed` filters, MAY remain inline; multi-line `awk`, `sed` or
other interpreter program text MUST live in standalone files and be invoked by
path, for example with `awk -f` or `sed -f`. Multi-line build files, shell
scripts and other program text used as tests MUST live in standalone fixture
files under the owning package's `testdata/` directory, not in inline string
literals or concatenated Go strings; only single-line inputs may remain inline.
Runtime programs generated by the binary MUST come from embedded template files,
not Go string literals. Repository checks MUST reject inline multi-line workflow
commands, Makefile recipes, shell-script filter programs, embedded shebangs and
program-like multi-line Go fixtures. Project-owned scripts MUST be
POSIX-compatible `sh`, validate their arguments, quote expansions and fail
explicitly. Managed Spec Kit scripts are exempt.

*Rationale*: a file has one name, one history and one place to review, test and
diff; inline programs and multi-line fixtures hide shell syntax, escaping and
line-ending defects, drift between configuration files and bypass the normal
review of executable or build-language input.

### 🎫 VII. No Ticket, No Work

Every change MUST be traceable to a GitHub issue before work starts. The issue
records the problem, its definition of done and the phase it belongs to; the
branch, commit subject and pull request MUST cite it. Work discovered during
delivery MUST be captured in an issue before it merges. A change without a
ticket MUST NOT be merged, including documentation and process changes. A spike
MUST have a timeboxed issue and preserve its evidence under the spike rules.
Before work starts, the issue MUST be assigned to the person doing the work and
moved to In Progress on the project board. Automated dependency updates authored
by Dependabot MAY cite the `HPDU` context prefix instead of a ticket number; they
MUST still pass review and every check, and the ticket audit MUST accept that
prefix only from Dependabot.

*Rationale*: an issue is what makes review, tracking and the phase rollup
possible; work without one is invisible until it lands, and cannot be reviewed,
scheduled or audited. The narrow `HPDU` exception keeps routine dependency
maintenance visible without inventing a ticket for every bot pull request.

### 🗂️ VIII. Epics Partition Phase Scope

Every issue MUST either be a top-level partition epic or a concrete ticket.
Every concrete ticket MUST be a direct sub-issue of exactly one partition epic,
and every partition epic MUST have no parent. Each phase MUST have one
milestone and one or more partition epics labelled for that phase; the
milestone MUST contain exactly the concrete tickets that are direct sub-issues
of those partition epics, and partition epics MUST NOT themselves be members of
the milestone. Every concrete ticket MUST carry the same phase label as its
parent epic and belong to the phase milestone. Planning or specification
tickets are concrete tickets, never parents of other work. Partition epics MUST
stay within the issue tracker's per-parent sub-issue limit; add or split a
partition epic when a partition approaches that limit rather than nesting work
or leaving tickets unparented. The ticket audit MUST enforce the hierarchy.
Issues and epics created before the rule's adoption keep their historical
hierarchy and are not retroactively re-parented.

*Rationale*: a partition epic is the roll-up that progress views and audits
read. Orphan tickets hide work, and inconsistent epic and milestone membership
makes progress bars disagree; partitioning a phase into workstream epics makes
each progress bar truthful while keeping every parent within the issue
tracker's sub-issue limit.

### 🧪 IX. Verification Proportional to Change

Every change MUST run the checks its risk requires, and every applicable
non-runtime check MUST still run. Documentation, process metadata and tooling
that cannot affect the runtime SHOULD skip expensive host or end-to-end
verification. Runtime code, build definitions, fixtures, end-to-end harnesses,
workflow definitions and the scope classifier itself MUST run the full
end-to-end suite. Scope classification MUST be explicit, deterministic and
allowlist-based; mixed, unknown, empty or unresolvable changes MUST default to
running full verification. When heavy work is skipped, every required check
MUST still report its expected successful status so branch protection remains
truthful, and skipping MUST NOT rely on an unaudited manual override.

*Rationale*: running a full host suite for documentation or maintainer tooling
is an invisible tax that encourages batching or bypassing CI, while skipping it
for behavioural changes hides real risk. A conservative, deterministic
classification keeps the heavy evidence where operational risk lives and keeps
required checks honest.

### 🎯 X. Traceable Tasks and Tickets

Each phase tasks list MUST give every task a stable `TNNN` identifier and one
concrete, reviewable deliverable with expected files or packages, requirement
references, dependencies and a size suitable for one pull request under the
size guide unless a maintainer explicitly approves an exception before work
starts. Each task MUST map to exactly one ticket, and each ticket MUST cite
exactly one task; a task or ticket MUST NOT bundle multiple tasks. A task MAY
need multiple pull requests, but the ticket stays open until the task's whole
definition of done is complete. Every ticket MUST record its task, requirements
(or an explicit `none (reason)`) and dependencies, and every pull request MUST
record its task and requirements. The final pull request MUST tick the completed
task, historical phases MUST NOT be retroactively remapped, and the ticket and
pull request audits MUST enforce the one-to-one mapping and references.

*Rationale*: task lists only work as a delivery plan when each task is a
complete, reviewable unit and the board shows the same unit; bundling tasks
hides progress, unchecked rows drift from closed tickets, and missing
requirement links make scope and completion impossible to audit.

### 🧹 XI. Leave the Phase House Clean

Product delivery is the primary phase outcome, but keeping the product healthy
is a standing non-functional requirement. A phase MUST NOT be declared exited
until its product exit criteria are verified and its phase house is clean: the
phase-exit audit and `make audit-tickets` pass, active documentation and
required checks are current, and every phase ticket is either closed with its
definition of done met or carries a maintainer-approved carry-over under this
principle. The phase exit report MUST record the audit result and every
approved carry-over, and the phase partition epics and milestone MUST close
with the exit.

A carry-over MUST be a narrow, explicit exception approved by the maintainer,
not the author or an agent. It MUST be limited to a documented external
blocker, an explicitly reviewed scope deferral or accepted low-risk polish;
correctness, safety, security, required checks, migration instructions and
documentation links MUST NOT be carried over. An approved carry-over ticket
MUST remain open and unticked, remain assigned, carry the
`carry-over/approved` label, and have a maintainer comment recording the
exact phase being exited, the reason, the receiving phase, the residual risk
and a review trigger. The approval MUST NOT be reused at a later phase exit
without fresh approval and the `carry-over/approved` label MUST be removed when
the ticket transfers to its receiving phase.

An open phase ticket MUST NOT be closed incomplete, silently relabelled, moved
out of the phase or milestone, or converted into an unapproved follow-up to
make the phase exit audit pass. The phase-exit audit MUST fail on any open
phase ticket without a valid carry-over and MUST report open phase partition
epics.

*Rationale*: product delivery can otherwise leave cleanup, migration and
tracking debt to accumulate until it obscures what is complete and makes later
work unsafe or unreliable. A strict default with explicit, expiring,
maintainer-approved carry-overs keeps genuine blockers visible without turning
flexibility into a routine escape hatch.

## ⚙️ Technology and Platform Constraints

The deliverable is a single Go binary (Go 1.27 or later) that runs on a base
FreeBSD `14.5-RELEASE` installation on `amd64` or `arm64` without Python, Perl or
third-party packages. CI MUST cross-compile both architectures and run a FreeBSD
E2E job. The runtime target is FreeBSD. A developer's operating system MUST NOT
be presented as a supported runtime or test platform; documentation MUST describe
the development host generically. The CLI runs as root and MUST NOT be installed
setuid or setgid, and state files MUST NOT be world-readable. Downloaded archives
MUST be verified against recorded checksums and MUST fail closed. Secrets and
host-specific data MUST NOT appear in source, logs, examples, fixtures or state.

## 🔄 Workflow and Quality Gates

Ticket identifiers take the form `<ticket-key>-<NNN>`, where `ticket-key` is
the repository-bound key configured in `.specify/project.yaml` (currently `HP`)
and `<NNN>` is the decimal GitHub issue number padded to at least three digits
with leading zeroes (`HP-001` through `HP-099`, `HP-100`, `HP-1000`). No extra
padding is permitted and `HP-000` is invalid. The unpadded number refers to
the repository issue `N`; gaps in the sequence are expected because GitHub
shares numbering with pull requests and discussions, and numbers are never
reused. The key is uppercase ASCII, starts with a letter and is two to six
characters long; it names the repository issue namespace and does not bind a
GitHub Project board. Create the issue first, then edit its title to
`<ticket-key>-<NNN>: <Simple present phrase>` before branching. Issue titles use
the simple present/imperative phrase, while pull request titles and commit
subjects use a gerund phrase, in British spelling, within 72 characters and
without a trailing full stop. Discussion titles have no grammatical rule except
the spike pattern below. Tickets, references, tags and releases created before
this rule's adoption keep their historical `HP-001`–`HP-133` identifiers
unchanged; they are not renumbered, mapped to issue numbers or rewritten. Pull requests and issues MUST use the
matching `.github/` template with its sections and checklists intact. Pull
request descriptions MUST keep the Summary brief and meaningful: one short
paragraph or at most three bullets, at most 600 characters after comments are
removed. Each body MUST link its ticket with a closing keyword such as
`Closes #N` when the merge completes the ticket, or a reference keyword such as
`Refs #N` or `Part of #N` otherwise. Every item in the Testing section MUST be
a tick box, SHOULD stay high-level (for example `Lint checks passed`) instead
of enumerating individual lint commands, and all MUST be ticked before the pull
request is marked ready for review. Issue bodies, issue comments, pull request descriptions,
discussion posts and review comments MUST NOT be manually wrapped to a fixed
column width; the issue tracker wraps them when rendering and merging, while
commit subjects and pull request titles keep their length limit. Reference
lists in issues, pull requests, discussions and project documents MUST use
itemised lists rather than comma-separated runs of links or prose. The pull
request description check MUST enforce these rules in continuous integration.
Each phase tasks list MUST assign a stable `TNNN` identifier to each task and
describe one concrete, reviewable deliverable with expected files or packages,
requirement references and dependencies. Each task MUST map to exactly one
ticket, and each ticket created from a tasks list MUST cite exactly one `TNNN`;
a ticket or task MUST NOT bundle multiple tasks. Tasks MUST be sized for one
pull request within the size guide unless a maintainer explicitly approves an
exception before work starts; a task MAY use multiple pull requests while its
ticket stays open until its definition of done is complete. Tickets MUST record
`Spec task: TNNN` (or `none (reason)` for process or housekeeping work),
`Requirements: FR-NN` or `none (reason)`, and `Depends on: TNNN` or `none`.
Pull request descriptions MUST include `Task: TNNN` or `Task: none (reason)`
and `Requirements: FR-NN` or `Requirements: none (reason)`. The final pull
request for a task MUST tick the task and close the ticket, and the ticket and
pull request audits MUST enforce these fields and task consistency. Historical
phases are not retroactively remapped. Project-authored prose is British English, and every heading at
levels 1 to 3 begins with a relevant emoji; headings and filenames a managed
tool requires verbatim are preserved.
`make check-spelling`, `check-fmt`, `check-yaml-ext`, `vet`, `test` and
`coverage` are the applicable gates, and `gofmt` formatting is mandatory. Work
MUST be delivered in pull requests a reviewer can hold in one sitting: one
ticket's work, split by task when it exceeds the size guide in
`CONTRIBUTING.md`, with the size stated in the description. Golden-fixture
captures and refreshes MUST carry their provenance and updated version stamp,
MUST be their own reviewed change, and MUST NOT be bundled with behaviour.
Commits within a pull request SHOULD map to tickets so each can be read in
order. Unfinished scope MUST NOT be ticked to make a ticket appear complete,
and a closed ticket MUST NOT be reopened to carry leftover work. When a ticket
closes with an unfinished item, the item stays unticked and is struck through, a
`[!NOTE]` block records why, and a comment names the follow-up ticket; the
follow-up cites the original. A follow-up that already exists is cited instead
of being duplicated. Errors MUST surface explicitly, and documentation MUST be
updated whenever verified behaviour changes. Spike and investigation work MUST
be preserved as a protected, annotated `spike/<ticket-key>-<NNN>` tag whose
commit contains the evidence: a README with the question, environment,
commands, verdict and follow-ups, the exact `git diff --binary` patch against
the recorded base commit, and the sanitised logs or other output. The spike
issue records the timebox and outcome, and a closed, locked Discussion titled
`Spike <ticket-key>-<NNN>: <title>` links the tag and the issue. A Discussion
MAY be opened
first to frame the question and its context, but no spike work starts until the
issue is assigned and In Progress. The initial Discussion post carries the
question, context and impact; findings and the verdict belong in comments, and
the issue stays brief: objective, timebox, definition of done and links. A
GitHub release MUST NOT be used for spike evidence; releases are reserved for
versioned product artefacts. A large binary that cannot live in the tagged
commit MUST be stored in a durable evidence repository or other protected
archive, with the Discussion linking it. A static Pages index MAY link the
evidence but is never the record. A scratch branch is deleted only after the
tag and evidence are recorded, and attachment files MUST pass
`scripts/quality-checks/sensitive-assets.sh` before they are uploaded to a Discussion or
Pages.

Every human- or agent-authored pull request MUST be opened as a draft. Agents
MUST NOT mark one ready for review until checks pass and they have audited the
documentation for relevance, currency and consistency, including links,
commands, versions and claims, and all Testing tick boxes MUST be ticked before
marking ready. When review requests changes, the pull request MUST return to
draft before the changes are made, and the audit MUST be repeated before it is
marked ready again. Dependabot-authored dependency updates MAY open ready for
review.
Project-authored YAML files MUST use the `.yaml` extension; managed Spec Kit
assets, tool-required filenames such as Jekyll's `docs/_config.yml`, GitHub
discussion forms under `.github/DISCUSSION_TEMPLATE/`,
`.github/dependabot.yml`, and archived evidence keep their upstream filenames.

## ⚖️ Governance

This constitution governs how work is done on this repository; `BRD.md` and the
reviewed specifications govern what behaviour is required. Where the two
appear to conflict, the specification decides behaviour and this constitution
decides process, and the conflict MUST be raised rather than silently resolved.
`AGENTS.md` and `DEVELOPMENT.md` carry day-to-day guidance and MUST stay
consistent with this document.

Merge authority rests with the maintainer. Agents and automation MUST open a
pull request and stop there: passing checks make a pull request ready for
review, not complete. An agent MUST NOT merge, squash, rebase or otherwise land
a pull request, and MUST NOT push to the default branch, even when a session
asks it to.

Amendments are proposed by pull request against
`.specify/memory/constitution.md`, reviewed by a maintainer, and carry an updated
version line; the temporary Sync Impact Report comment MUST be removed before
the amendment merges. Version numbers follow semantic versioning: MAJOR for a
removed or redefined principle, MINOR for a new principle or materially expanded
guidance, PATCH for clarifications that change no obligation. Every pull request
MUST state its compliance with these principles and justify any deviation;
unresolved violations block merge. This constitution takes effect for the version
whose ratification date is recorded below.

**Version**: 2.8.0 | **Ratified**: 2026-12-09 | **Last Amended**: 2026-12-22

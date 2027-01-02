# 🤝 Contributing

## 🚀 Getting Started

Read [DEVELOPMENT.md](./DEVELOPMENT.md) for setup and checks,
[BRD.md](./BRD.md) for the phased requirements baseline, and
[ARCHITECTURE.md](./ARCHITECTURE.md) for the current structure and planned
design. Coding agents should also follow [AGENTS.md](./AGENTS.md).

## 🧭 Making Changes

- Check the current phase in [BRD.md](./BRD.md). Implement Phase 1 scope first;
  do not pull later-phase behaviour forward without a reviewed specification.
- Use the Spec Kit workflow for substantial feature work; review the
  specification and plan before implementation.
- Keep changes focused and preserve unrelated work. Update documentation when
  verified behaviour changes.
- Keep shell programs and scripts in standalone files, normally under
  `scripts/`, and invoke them by path. Do not embed multi-line shell commands,
  programs or scripts in workflows, Makefile recipes, CI configuration or Go
  source. One-line commands, including one-line `awk` or `sed` filters, may
  remain inline; multi-line `awk`, `sed` or other interpreter programs must live
  in standalone files invoked with `-f` or equivalent. Multi-line build-file,
  script or program test fixtures belong in the owning package's `testdata/`
  directory, not inline Go strings; only single-line inputs may remain inline.
  Generated runtime scripts must load embedded template files. Run
  `make check-inline-programs`.
- Add focused tests for changed executable behaviour and relevant failure
  cases. Adapter changes require golden-fixture refresh with an updated
  FreeBSD version stamp. Run the applicable checks and `go test ./...` on your
  own host before opening a pull request; CI runs Linux and FreeBSD only, so
  desktop-host test results are local evidence. Report results and omissions.
- Preserve the managed Spec Kit integration unless the change or its update
  requires it. Do not submit secrets or sensitive host details.
- Use the templates in `.github/`: `pull_request_template.md` for pull
  requests and the matching file under `ISSUE_TEMPLATE/` for issues. Keep
  their sections and checklist items instead of replacing them with a
  free-form body.

### 📏 Pull Request Size

Keep each pull request to one ticket's work, except Dependabot's `HPDU` updates.
Pull requests are limited to **20 changed files and 800 added lines**, excluding
fixture files under `testdata/` directories. The limit is enforced by
`make check-pr-size` in CI and applies to human- and agent-authored changes;
automated Dependabot updates are exempt in the GitHub workflow. Split a story
or ticket by task when it needs more, and treat a fixture capture or refresh as
its own pull request, as [testdata/README.md](./testdata/README.md) requires.
When stacked pull requests are needed, use a native stack targeting at most
three pull requests and never exceeding four; split the task into a new task
and ticket before opening a fifth layer. Keep each layer a vertical,
independently testable slice; do not create horizontal client, backend or
handler chains to stay under the line limit. Only the current bottom open layer
runs pull-request checks; upper layers cancel their own workflow run until they
become the bottom layer. Do not open an oversized
pull request and explain why it cannot be split: split the work first. Keep the
pull request description brief, summarise checks in Testing (for example
`Lint checks passed`) instead of itemising every lint command, and keep commits within
a pull request mapped to tickets so a reviewer can read them one at a time.

### 📝 Pull Request Descriptions

Use `.github/pull_request_template.md` and keep the description concise:

- **Summary:** one short paragraph or at most three bullets, within 600
  characters after comments are removed, saying what changed and why.
- **Ticket:** link the ticket with `Closes #N` when the merge completes its
  definition of done, otherwise `Refs #N` or `Part of #N`.
- **Task:** include `Task: TNNN` or `Task: none (reason)` and `Requirements: FR-NN` (or applicable IDs) or `Requirements: none (reason)` lines.
- **Testing:** every item MUST be a tick box (`- [ ]` or `- [x]`), with no loose
  prose or bare bullets, keep items high-level (for example `Lint checks passed`)
  instead of enumerating individual lint commands, and tick all items before
  opening the pull request because every item is required even while it is a
  draft.
- **Wrapping:** do not manually wrap pull request descriptions, issue bodies,
  issue comments, discussion posts or review comments to a fixed width; GitHub
  wraps them when rendering and merging. Commit subjects and pull request
  titles keep the 72-character limit.
- **References:** use an itemised list for references in issues, pull requests,
  discussions and project documents; never comma-separated runs of links.

The shared `geo-gaussian/.github/actions/pull-request-description@v1.0.0` action enforces these
rules in the Lint job of the CI/CD workflow, including draft-first and ticked-Testing checks.

### 🔁 Carrying Over Unfinished Scope

A closed ticket is not reopened to carry leftover work, and an unfinished item
is never ticked to make the ticket look complete. When a ticket closes with
scope still outstanding:

1. create a follow-up ticket, or cite the existing ticket that already tracks
   the work; never duplicate a ticket that already covers it;
2. in the follow-up, cite the original and use a `> [!NOTE]` block to explain
   why the scope moved;
3. in the original, strike through the unticked item, keep it unticked, and add
   a `> [!NOTE]` block naming the follow-up;
4. comment on the original with a link to the follow-up.

The note blocks make the gap explicit to a reader who never opens the comment
thread.

### 🎫 No Ticket, No Work

Start every change from a ticket. If none exists, create one with the task
template and its definition of done before branching, and cite it in the branch,
commit subject and pull request. Scope discovered during delivery gets its own
ticket before it merges. This rule applies to documentation and process
changes as well as product work. Dependabot-authored dependency updates are
the only exception: they use the `HPDU` context prefix instead of a ticket and
are still reviewed like any other change, as
[DEVELOPMENT.md](./DEVELOPMENT.md) describes.

### 🏷️ Ticket Identifiers

Each repository binds one ticket key in `project.yaml` as
`ticket-key`. The key is uppercase ASCII, starts with a letter and is two to
six characters long (for example `HP`). It names the repository's issue
namespace, not a GitHub Project board; a board may show issues from several
repositories, and a repository may appear on several boards.

A ticket identifier takes the form `<ticket-key>-<NNN>`, where `<NNN>` is the
repository's GitHub issue number padded to at least three digits with leading
zeroes: `HP-001` through `HP-099`, `HP-100`, `HP-1000`. Do not add extra padding
and do not use `HP-000`. Strip leading zeroes to find the repository issue;
GitHub closing and reference keywords use the unpadded issue number, for
example `Closes #42` for `HP-042`. Issue numbers are shared with pull requests
and discussions, so gaps are expected and numbers are never reused.

Create the issue first, then edit its title to start with
`<ticket-key>-<NNN>: ` before branching. Tickets, references and tags created
before this rule's adoption keep their historical `HP-001`–`HP-133`
identifiers and are not renumbered, mapped or rewritten.

### 🧩 Tasks and Tickets

Every task `TNNN` in a phase tasks list is one concrete, reviewable deliverable with expected files or packages, requirement references, dependencies and a size suitable for one pull request under the size guide in this document. If a task is larger than the guide, split it during task planning before creating tickets; a maintainer-approved exception is recorded before work starts. A task may use a vertical native stack targeting at most three pull requests and never exceeding four; if it needs a fifth layer, split the remaining scope into a new task and ticket before opening that layer.

Each task maps to exactly one concrete ticket, and each ticket maps to exactly one task. Never bundle several tasks into one ticket. A task may need several pull requests for stacking or review logistics, but every PR carries the same ticket and task references and the ticket closes only when the whole task definition of done is complete. Stacked pull requests MUST form a GitHub native stack created or linked with `gh stack` and verified with `gh stack view`, within the four-pull-request hard cap; if the tooling is unavailable, stop and report the blocker instead of opening disconnected stacked pull requests. Historical phases are not remapped.

Tickets record these tracking fields:

- `- Spec task: TNNN` or `- Spec task: none (process/tooling/housekeeping)`
- `- Requirements: FR-NN, USn` (or the applicable OD/SC references) or `- Requirements: none (reason)`
- `- Depends on: TNNN` or `- Depends on: none`

Each task line in `tasks.md` names its expected files/packages, requirement references, dependencies and ticket number. The final PR ticks the completed task in `tasks.md`.

### 🚦 Definition of Ready

Before implementation starts, a concrete ticket has a phase label, the matching
phase milestone, a direct parent partition epic, an item on the project board,
an assignee and an In Progress status. Process and tooling tickets follow the
same rule and normally join the phase housekeeping epic. A partition epic has a
phase label, `type/epic`, an item on the board and no parent or milestone. The
project's *Auto-add to project* workflow must stay enabled so new issues reach
the board; check it when the board looks incomplete.

Link a pull request with a closing keyword such as `Closes #12` only when the
merge completes the ticket's whole definition of done. A partially complete
ticket follows the leftover-scope procedure instead, so a merged pull request
never leaves an open ticket that is already finished.

### 🗂️ Phase Epics and Delivery Progress

Each phase has one milestone and one or more partition epics, such as
`Phase 3 — Product` and `Phase 3 — Housekeeping`. Partition epics are top-level
issues labelled `type/epic` and `phase/N`, titled
`<ticket-key>-<NNN>: Phase N — <Partition>`, on the board, with no parent and no
milestone.

Every concrete ticket is a direct sub-issue of exactly one partition epic,
carries the same phase label and belongs to the phase milestone. The milestone
is therefore the disjoint union of the partition epics' direct sub-issues: the
milestone progress is the phase total and each epic's progress bar is its
partition. A completed specification or plan ticket is a concrete ticket under
its partition epic, never the parent of implementation work. Add existing
tickets as sub-issues before starting work; never nest concrete tickets under
other concrete tickets. GitHub allows at most 100 direct sub-issues per parent,
so add or split a partition epic before a partition approaches that limit.
Historical pre-adoption hierarchy is not retroactively re-parented.

The project board's Phase field and the milestone remain the grouping; the
partition epics are the issue-level rollups.
`make audit-tickets` discovers epics from the `type/epic` label and reports any
hierarchy drift.

### 🧹 Phase Exit and Carry-overs

Product delivery is the primary phase outcome, and keeping the product healthy
is also a standing non-functional requirement. A phase does not exit until its
product exit criteria are verified and its phase house is clean: `make
audit-tickets` and `make audit-phase-exit PHASE=<n>` pass, active documentation
and required checks are current, and every phase ticket is closed with its
definition of done met or carries a maintainer-approved carry-over.

Run `make audit-phase-exit PHASE=<n>` before declaring a phase exited. It runs
the ticket audit and `scripts/quality-checks/phase-exit-audit.sh <n>`, which
fails on any open phase ticket lacking `carry-over/approved`, an assignee and a
matching maintainer approval comment (from a repository owner, member or
collaborator), and prints the approved carry-overs and open phase partition
epics. Record the verdict and carry-over list in the
phase exit report, transfer approved carry-overs to their receiving phase,
remove their `carry-over/approved` label, and close the phase partition epics
and milestone with the exit.

The default is zero open phase tickets. Only the maintainer may approve a
carry-over, and only for a documented external blocker, an explicitly reviewed
scope deferral or accepted low-risk polish. Correctness, safety, security,
required checks, migration instructions and documentation links are never
carried over. Post the approval as a comment on the ticket with these four
non-empty lines, then apply `carry-over/approved`:

```text
Carry-over approved for phase <n> exit: <reason>
Receiving phase: <phase or milestone>
Risk: <residual risk>
Review trigger: <date or condition>
```

The ticket stays open, unticked and assigned. Approval applies only to the named
phase exit; a later phase exit requires a fresh comment after the receiving
phase is set. Never close an incomplete ticket, silently relabel or move a
ticket out of the phase to pass the audit, or turn missing work into an
unapproved follow-up. Agents must not approve carry-overs or apply the label.

### 📬 Pull Request Lifecycle

Every human- or agent-authored pull request starts as a draft with all Testing
tick boxes already ticked. Pull requests targeting `main` run checks while
draft, except that GitHub native-stack upper layers cancel their own runs and
only the current bottom open layer proceeds: a final cancellation-safe workflow
job marks the pull request ready after all jobs succeed, and converts a ready
pull request back to draft after any job fails. Dependabot opens its own updates ready for review and is skipped by the
state sync; review them and merge only after CI. The audit is defined in
[DEVELOPMENT.md](./DEVELOPMENT.md): links resolve, commands and versions match
the repository, claims are current and prose follows the style rules. The pull
request description check validates the headings, ticket line, brief Summary,
checkbox-only ticked Testing items and opened draft state.

If review requests changes, convert the pull request back to a draft before
editing, then repeat the audit and push the updates; the next successful check
run marks it ready again. Only the maintainer merges.

## 📝 Style and Review

Project-authored Markdown uses British English, and every heading at levels 1
to 3 starts with a relevant emoji, for example `## 🗂️ Dataset Layout`. This
covers the repository documents, specifications, issue bodies, pull request
descriptions and release notes. Preserve external names and headings that a
managed tool requires verbatim. Issue bodies, discussion posts and review
comments are not manually wrapped to a fixed width, and reference lists use
itemised lists rather than comma-separated links. Follow EditorConfig and `gofmt`; use `.yaml`
for new project-authored YAML files. Run `make check-spelling` for the British
English spelling check. `make check-line-length` enforces the `.editorconfig`
maximum line lengths with a baseline for existing violations; do not extend the
baseline for new code.

Keep functional Go files and project-owned `scripts/*.sh` programs at or below
400 lines, and `*_test.go` files at or below 800 lines. `make check-file-length`
enforces the limits with a baseline for existing over-limit files; do not
extend the baseline for new code, and split over-limit files through focused
refactor changes instead of bundling them with feature work.

Describe the change, impact, and exact validation performed in the pull request,
applying the same heading style there. Describe the development host generically;
no operating system is a supported runtime or test platform.
For vulnerabilities, follow [SECURITY.md](./SECURITY.md) rather than filing a
public issue.

### 🏷️ Issue, Commit and Pull Request Titles

Issue titles start with the ticket identifier followed by a simple
present/imperative phrase, for example
`HP-293: Align HP ticket numbers with GitHub issue numbers`. Pull request
titles and commit subjects start with the ticket identifier followed by a
gerund phrase, for example
`HP-293: Aligning HP ticket numbers with GitHub issue numbers`. In all three,
capitalise the first word after the colon, use British spelling, omit the
trailing full stop and keep the title or subject within 72 characters. The
identifier must match the GitHub issue cited by the change.

Discussion titles have no grammatical rule; spike discussions keep the mandated
`Spike HP-<NNN>: <title>` pattern. GitHub uses the pull request title as the
squash-merge subject, so pull request and commit forms stay aligned. The
convention applies to new work; earlier titles are left as they are.
Dependabot-authored dependency updates use `HPDU: ` with Dependabot's
generated `Bump ...` subject; the ticket, grammar and gerund rules do not apply
to those

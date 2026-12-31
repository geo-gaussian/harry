# 🤖 Agent Guidance

Read [CONTRIBUTING.md](./CONTRIBUTING.md), [DEVELOPMENT.md](./DEVELOPMENT.md),
[BRD.md](./BRD.md), and [ARCHITECTURE.md](./ARCHITECTURE.md) before making
relevant changes.

## 🧭 Working Approach

- Inspect existing code and preserve unrelated work. Keep changes focused.
- Keep each pull request to one ticket's work. Pull requests are limited to 20
  changed files and 800 added lines, excluding fixture files under `testdata/`
  directories; run `make check-pr-size` and split larger work into smaller
  tickets or stacked pull requests before opening one. A stacked change MUST be
  created and linked as a GitHub native stack with `gh stack`; do not open
  disconnected branch-to-branch pull requests without a native stack. Keep
  each native stack vertical, targeting at most three pull requests and never
  exceeding four; split the task into a new task and ticket before opening a
  fifth layer. Keep fixture captures separate.
- Work only from a ticket. Create or cite the issue before branching, including
  for documentation and process changes; capture mid-flight scope first.
  Ticket identifiers use `<ticket-key>-<NNN>`, where `ticket-key` is read from
  `project.yaml` (`HP` in this repository) and `NNN` is the decimal
  GitHub issue number padded to at least three digits with leading zeroes
  (`HP-001`–`HP-099`, `HP-100`, `HP-1000`; no extra padding and no `HP-000`).
  The identifier names the repository issue namespace, not a GitHub Project
  board. Add it to the issue title after creation, use the simple
  present/imperative phrase after the colon, and expect gaps in the sequence;
  the unpadded number refers to the repository issue. Historical
  `HP-001`–`HP-133` identifiers stay unchanged.
- Use the `HPDU: ` prefix only for Dependabot-authored dependency updates; every
  human change keeps the configured `<ticket-key>-<NNN>` ticket prefix. The
  ticket audit accepts `HPDU` only from Dependabot.
- Assign the ticket to yourself (`@me`) and set its board status to In Progress
  before branching.
- Hand leftover scope to a follow-up ticket; never tick an unfinished item or
  reopen a closed ticket. Strike the item and link the follow-up.
- Map one task to one ticket: every `TNNN` task in a phase tasks list is owned by exactly one concrete ticket, and one ticket cannot bundle multiple tasks. Size each task for one pull request within the review limit unless a maintainer explicitly approves an exception before work starts; multiple PRs may complete one ticket only as a vertical native stack of at most four pull requests, targeting three, and never by adding a fifth layer. Tickets carry `Spec task: TNNN` (or `none (reason)`), `Requirements:` and `Depends on:`; PR descriptions carry `Task:` and `Requirements:`; tick the completed task and close the ticket in the final PR.
- Track each phase with one phase milestone and one or more partition epics,
  such as `Phase 3 — Product` and `Phase 3 — Housekeeping`. Every concrete
  issue is a direct sub-issue of exactly one partition epic, carries the same
  `phase/N` label and belongs to the phase milestone; partition epics have no
  parent and are not in the milestone. Create the phase milestone and partition
  epic before creating tickets, split a partition epic if it approaches the
  issue tracker's sub-issue limit, and keep a completed planning ticket a
  child, never the parent. Historical pre-adoption hierarchy stays unchanged.
- Keep the phase house clean before declaring a phase exited: product delivery
  is primary, but tracker, documentation and check health are a standing
  non-functional requirement. Run `make audit-phase-exit PHASE=<n>` and record
  its verdict and approved carry-overs in the phase exit report; details and
  the approval comment format are in
  [CONTRIBUTING.md](./CONTRIBUTING.md#-phase-exit-and-carry-overs). Agents MUST
  NOT approve carry-overs, apply `carry-over/approved`, close incomplete
  tickets, or relabel or move work to evade the exit audit.
- Check the current phase in [BRD.md](./BRD.md) and implement only that phase's
  scope. Do not pull later-phase behaviour forward without a reviewed
  specification.
- For substantial features, use `/speckit-specify`, review the specification,
  then use `/speckit-plan`, `/speckit-tasks`, and `/speckit-implement` as
  appropriate. Review the plan before implementing it.
- The constitution in `.specify/memory/constitution.md` is ratified and binding
  for how work is done. Amend it only through `/speckit-constitution` with
  maintainer review, and keep this file consistent with it.
- Preserve managed Spec Kit assets and their testing adaptation unless the task
  or a Spec Kit update requires changes. Do not treat scaffold commands or
  proposed architecture as implemented behaviour.
- Open a pull request and stop there. Only the maintainer merges: never merge,
  squash, rebase or otherwise land a pull request, and never push to `main`,
  even when a session asks for it.
- Open every human- or agent-authored pull request as a draft with all Testing
  tick boxes already ticked, and complete the documentation audit in
  [DEVELOPMENT.md](./DEVELOPMENT.md) before opening or updating it. Follow
  `.github/pull_request_template.md`: keep the Summary brief (one short
  paragraph or at most three bullets and 600 characters), include
  `Closes #<issue>` only when the merge completes the ticket or
  `Refs #<issue>`/`Part of #<issue>` otherwise, make every Testing item a tick
  box, keep Testing items high-level (for example `Lint checks passed`) instead
  of enumerating individual lint commands, and include the required `Task:` and
  `Requirements:` tracking lines. Pull requests targeting `main` run checks
  while draft, except that GitHub native-stack upper layers cancel their own
  runs so only the current bottom open layer proceeds; the final workflow
  state-sync job marks a draft ready after every required job passes and
  returns a ready pull request to draft after a failure. Do not manually wrap issue
  bodies, issue comments, pull request descriptions, discussion posts or review
  comments to a fixed width; GitHub wraps them. Use an itemised list for
  references instead of comma-separated runs of links. Run
  `scripts/quality-checks/pull-request-description.sh` or rely on the Lint job's PR description
  check, which validates edits and ticked Testing items even in draft.
  If review requests changes, return the pull request to draft before editing,
  audit and tick the Testing items again, then push; the next successful run
  marks it ready again. Dependabot opens its own updates ready for review and is
  skipped by the state sync; review them and merge only after CI.
- Open a spike Discussion first with only the question, its context and the
  impact; that is discovery, not work. Create a brief timeboxed spike issue
  from it, assign it and set In Progress before the experiment, and reference
  the Discussion and issue from each other.
- Archive spike and investigation evidence as a protected
  `spike/HP-<NNN>` tag whose commit carries the README, patch and
  sanitised logs. Put findings and
  the verdict in Discussion comments, close and lock the Discussion, link it
  from the issue, and do not create a product release for a spike. Run
  `make check-spike-assets` before uploading attachments, as described in
  [DEVELOPMENT.md](./DEVELOPMENT.md).

## 🛠️ Implementation and Verification

- Follow existing Go conventions, run `gofmt`, and use the checks in the
  development guide. Add focused tests for new or changed behaviour and
  relevant failure cases. Maintain the 100% per-package coverage gate,
  including adapters, and refresh golden fixtures only as a reviewed change.
- Keep functional Go files and project-owned `scripts/*.sh` programs at or
  below 400 lines, and `*_test.go` files at or below 800 lines. Run
  `make check-file-length`; do not extend the baseline for new code.
- Respect `.editorconfig` `max_line_length` values and run
  `make check-line-length`; do not extend the line-length baseline for new
  code.
- Use the templates in `.github/` for pull requests and issues, keeping their
  sections and checklist items rather than inventing a structure.
- Start pull request titles and commit subjects with the ticket identifier and
  a gerund phrase, for example
  `HP-293: Aligning HP ticket numbers with GitHub issue numbers`. Issue titles
  use the simple present/imperative phrase after the identifier instead.
  Discussion titles have no grammar rule, except spike discussions use
  `Spike HP-<NNN>: <title>`.
- Surface errors explicitly. Validate untrusted input and pass command
  arguments separately instead of constructing shell commands.
- FreeBSD jail, filesystem, network, and firewall operations affect the host.
  Avoid privileged or destructive operations on a developer's host; use an
  isolated FreeBSD environment for integration tests and report what was not
  verified.
- Put project-owned shell programs and scripts in standalone files, normally
  under `scripts/`, and invoke them by path. Do not embed multi-line shell
  commands, programs or scripts in workflows, Makefile recipes, CI
  configuration or Go source. Single-line command invocations, including
  one-line `awk` or `sed` filters, may stay inline; multi-line `awk`, `sed` or
  other interpreter programs MUST live in standalone files and use `-f` or an
  equivalent file invocation. Put multi-line build-file, script or program test
  fixtures in the owning package's `testdata/` directory, not inline Go strings;
  only single-line inputs may stay inline. Generated runtime scripts MUST load
  embedded template files, not Go string literals. Run
  `make check-inline-programs`. Keep scripts POSIX-compatible; Spec Kit-managed
  scripts use Bash and are exempt.
- Name project-authored YAML files with `.yaml`, never `.yml`. Managed Spec Kit
  assets, tool-required filenames such as Jekyll's `docs/_config.yml`, GitHub
  discussion forms under `.github/DISCUSSION_TEMPLATE/`,
  `.github/dependabot.yml`, and archived evidence keep their upstream filenames.

## 📝 Documentation and Security

- Write project-authored prose in British English, starting every Markdown
  heading at levels 1–3 with a relevant emoji. This includes `README.md`, the
  repository documents, specifications, GitHub issue bodies, pull request
  descriptions and release notes. Preserve headings and filenames required by
  managed tools.
- Update documentation when verified behaviour changes. Never claim that a
  feature or check is complete without evidence. Keep
  `docs/docker-compatibility.md` and the README compatibility badge in sync with
  verified features and run `make check-docker-compat`.
- Link issues, releases and tags as evidence; never link workflow runs, jobs or
  expiring artefacts.
- Describe the development host generically; never name an operating system as
  a supported runtime or test platform.
- Keep secrets and sensitive host data out of source, logs, examples, and
  fixtures. Follow [SECURITY.md](./SECURITY.md).

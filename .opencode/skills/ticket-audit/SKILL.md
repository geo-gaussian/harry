---
name: ticket-audit
description: Use when creating or updating GitHub tickets, checking ticket readiness, board fields, phase hierarchy, task traceability or phase carry-over notes, or running the ticket audit.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout and authenticated GitHub CLI with project scope for audit commands; read-only against issues, pull requests and the project board.
---

# 🎫 Ticket and Board Audit Workflow

Use this skill when creating or auditing tickets, pull requests and board
hygiene. Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md),
[.specify/project.yaml](../../../.specify/project.yaml) and
`scripts/quality-checks/ticket-audit.sh` first; they remain canonical.

## 🏷️ Identity and Titles

- Read the ticket key from `.specify/project.yaml` (`HP` in this repository).
  Ticket identifiers are `HP-<NNN>` where `NNN` is the decimal GitHub issue
  number padded to at least three digits; do not use `HP-000` or extra
  padding. Historical identifiers stay unchanged.
- Issue titles use `HP-<NNN>: <simple present/imperative phrase>`. Pull
  request titles and commit subjects use `HP-<NNN>: <gerund phrase>`.
- Use the `HPDU: ` prefix only for Dependabot-authored dependency updates.
  Every human change keeps its ticket prefix.

## 🧭 Readiness and Hierarchy

- Create or cite a concrete issue before branching, including documentation
  and process work. Assign the ticket to yourself (`@me`) and set its board
  status to `In Progress` before branching.
- Concrete tickets carry the matching `phase/N`, area and type labels, belong
  to the phase milestone and are direct sub-issues of exactly one partition
  epic. Partition epics have no parent, are not in the milestone and carry the
  phase label.
- Before creating tickets for a phase, create its milestone and partition
  epic. Split an epic if it approaches the issue tracker sub-issue limit.
  Historical pre-adoption hierarchy stays unchanged.
- Each concrete ticket carries `Spec task: TNNN` or `Spec task: none
  (reason)`, `Requirements:` and `Depends on:`. One task maps to exactly one
  ticket; one ticket cannot bundle multiple tasks. Split larger work before
  starting, record leftover scope as a follow-up and never reopen a closed
  ticket to add scope.
- Pull request descriptions carry `Task:` and `Requirements:`, plus
  `Closes #N` only when the merge completes the ticket, otherwise `Refs #N`
  or `Part of #N`. Leave the ticket open and `In Progress` until merge; tick
  `tasks.md` and ticket Definition of Done boxes only in the final PR.

## 🧹 Carry-overs and Audits

- Run `make audit-tickets` for tracker and board checks. Run
  `make audit-phase-exit PHASE=<n>` before declaring a phase exited; it also
  needs a clean `make audit-tickets` result.
- Carry-overs require the `carry-over/approved` label, an assignee and a
  maintainer comment with exact non-empty lines:
  `Carry-over approved for phase <PHASE> exit: <reason>`,
  `Receiving phase: <phase>`, `Risk: <residual risk>` and
  `Review trigger: <date or condition>`.
- Agents must never approve carry-overs, apply `carry-over/approved`, close
  incomplete tickets, or relabel or move work to evade the exit audit. Use
  the `phase-exit` skill for phase-exit evidence and reporting.
- Link issues, commits, tags and releases as evidence. Do not link workflow
  runs, jobs or expiring artefacts; never wrap issue, PR or comment prose to
  a fixed width.

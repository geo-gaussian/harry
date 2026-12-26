---
name: ticket-audit
description: Use when creating or auditing issues, project-board items, labels, milestones, epics, parent-child hierarchy or pull-request and ticket traceability under the repository's conventions.
license: BSD-3-Clause
compatibility: Requires a repository checkout with Git and, for live tracking audits, an authenticated GitHub CLI with project access; audit commands are read-only against local files and tracker state.
---

# 🎫 Ticket and Board Audit Workflow

Use this skill when creating or auditing tickets, project-board items and
pull-request hygiene. Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md),
[.specify/project.yaml](../../../.specify/project.yaml), the
[constitution](../../../.specify/memory/constitution.md) and any repository
tracking or audit documentation first; they remain canonical.

## 🏷️ Identity and Titles

- Read the repository ticket key from `.specify/project.yaml`. Ticket
  identifiers are `<ticket-key>-<NNN>` where `NNN` is the decimal issue number
  padded according to the repository's documented width and leading-zero
  rules. Never invent or infer a key from a project board; the key names the
  repository issue namespace.
- Issue titles follow the repository grammar, normally the identifier
  followed by a simple present or imperative phrase. Pull-request titles and
  commit subjects normally use a gerund phrase. Follow documented spelling,
  capitalisation, length and punctuation rules.
- Accept an automated-tool title exception only when the repository documents
  it and only from the authorised author or bot. Never rewrite historical
  identifiers, tags or references unless the repository's rules explicitly
  require it.

## 🧭 Readiness and Hierarchy

- Create or cite a concrete issue before branching, including documentation
  and process work. Assign the ticket to yourself and set its board status to
  `In Progress` before creating the branch when the repository uses those
  tracking facilities.
- Follow the repository's documented hierarchy and labels. When it defines
  partition epics and phase milestones, every concrete ticket is a direct
  sub-issue of exactly one matching partition epic, carries the same phase
  label, belongs to that phase milestone, and partition epics have no parent
  and are not milestone members. Partition epics may be split when approaching
  the issue tracker's sub-issue limit.
- Record the traceability fields required by the repository, normally
  `Spec task: TNNN` or `Spec task: none (reason)`, `Requirements:` and
  `Depends on:`. One task maps to one ticket and one ticket does not bundle
  multiple tasks unless the repository explicitly permits it.
- Pull requests carry the documented tracking fields plus a closing keyword
  only when the merge completes the ticket, or a reference keyword otherwise.
  Use the repository template sections and checklists intact. Tick tasks and
  definition-of-done boxes only in the final pull request that completes them,
  and keep the ticket open and `In Progress` until merge where the repository
  uses that status.

## 🧹 Audits, Carry-overs and Hygiene

- Run the repository's documented ticket and board audit command when one is
  defined, and follow its documented cutoffs and historical exceptions. Report
  findings explicitly; do not silently ignore or waive failures.
- Carry-overs or deferrals require the explicit maintainer approval and
  label, assignee and comment fields documented by the repository. Agents
  must never approve a carry-over, apply its approval label, close an
  incomplete ticket, reopen a closed ticket, or relabel or move work to evade
  an audit. Escalate leftover scope to a follow-up ticket and wait for
  maintainer approval.
- Link issues, commits, tags and releases as durable evidence rather than
  workflow runs, jobs or expiring artefacts.
- When the repository does not define board, phase or hierarchy rules, do not
  invent them: apply general issue hygiene, record the missing convention or
  uncertainty, and ask the maintainer.

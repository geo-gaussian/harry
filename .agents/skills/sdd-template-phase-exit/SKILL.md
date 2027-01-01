---
name: sdd-template-phase-exit
description: Use when preparing or evaluating a phase or milestone exit, running repository exit or ticket audits, collecting required evidence, handling approved carry-overs or writing an exit report.
license: BSD-3-Clause
compatibility: Requires a repository checkout and, when audits or evidence collection are required, the repository's documented tracking and isolated verification tooling; never run privileged or destructive host operations on a development machine.
metadata:
  module: sdd-template
  module-version: unreleased
  source: skills/phase-exit/SKILL.md
---

# 🚪 Phase Exit Workflow

Use this skill when a phase or milestone is being evaluated for exit. Read
`AGENTS.md`,
`CONTRIBUTING.md`,
`DEVELOPMENT.md`, the
`.specify/memory/constitution.md`, the current
roadmap or requirements document, and the relevant phase quickstart, test
host runbook or evidence guide first; they remain canonical. If the repository
has no phase model, apply this workflow to its documented milestone or release
exit process.

## ✅ Preconditions and Evidence

- Confirm the current roadmap or phase boundary matches the work and that no
  later-phase behaviour was pulled forward without a reviewed specification.
- Complete phase product work and standing documentation, tracker and check
  health. Update compatibility and user documentation to match verified
  behaviour before claiming an exit.
- Record evidence in the environments and matrix the repository requires. For
  multi-platform or multi-architecture requirements, run the identical
  checklist and record release, architecture, commands, outcomes and any
  documented platform difference explicitly; never mark an unverified item
  supported.
- Capture fixtures separately from behaviour changes where required, archive
  evidence as the repository documents, and link issues, commits, tags or
  releases rather than workflow runs, jobs or expiring artefacts.

## 🛠️ Scripts and Safety

- Run exit, test-environment or guest scripts only in the dedicated isolated
  or disposable environment and mode their documentation specifies. Inspect
  guards before use, keep console recovery available before changing firewall
  or network settings, and never run privileged or destructive host
  operations on a developer workstation or production host.
- Clean up only managed test resources and confirm residue is absent. If the
  repository has no such scripts or environments, use only its documented
  verification paths and report what was not verified.
- Follow the isolated-test and fixture-capture skill or runbook when present.

## 🧹 Audits and Carry-overs

- Run the repository's documented ticket audit and phase or milestone exit
  audit before declaring the exit, and record the verdict in the exit report.
  Report open partition epics or milestones according to the documented
  close-out process.
- Every open concrete ticket in the phase must either be closed or have the
  repository's maintainer-approved carry-over record, assignee, label and
  exact approval fields documented in `CONTRIBUTING.md` or the constitution.
  Agents must never approve carry-overs, apply approval labels, close
  incomplete tickets, reopen closed tickets, or relabel or move work to evade
  the audit. Escalate unresolved scope to a follow-up ticket and wait for
  maintainer approval.
- Update affected documentation and open the closing pull request through the
  `pull-request-lifecycle` skill. Record approved carry-overs and the audit
  verdict in the exit report without overstating the evidence.

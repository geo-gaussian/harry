---
name: phase-exit
description: Use when preparing or evaluating a phase exit, running phase-exit and ticket audits, collecting clean-host architecture evidence, handling carry-overs or writing the phase-exit report.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout and authenticated GitHub CLI; hardware evidence and phase-exit scripts require a dedicated clean FreeBSD 14.5 host or isolated guest, never a developer workstation.
---

# 🚪 Phase Exit Workflow

Use this skill when a phase is being evaluated for exit. Read
[AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md), the
[Phase 3 quickstart](../../../specs/003-operational-parity/quickstart.md) and
the [test-host runbook](../../../docs/test-host.md) first; they remain
canonical.

## ✅ Preconditions and Evidence

- Confirm the current [BRD.md](../../../BRD.md) phase matches the work and no
  later-phase behaviour was pulled forward without a reviewed specification.
- Complete phase product work and standing documentation, tracker and check
  health. Update compatibility and user documentation to match verified
  behaviour before claiming a phase exit.
- Record identical clean-host evidence on FreeBSD `14.5-RELEASE` `amd64` and
  `arm64` hosts or guests for the product checklist and full E2E suite. State
  the release, architecture, commands, outcomes and any platform difference
  explicitly; never mark an unverified item supported.
- Capture fixtures separately from behaviour changes, archive evidence where
  required and link issues, commits, tags or releases rather than workflow
  runs, jobs or expiring artefacts.

## 🛠️ Scripts and Safety

- Run `scripts/phase-exit.sh prepare|run|resume|clean [-y]` only on the
  dedicated clean test host or guest, following the runbook's boot-environment
  and console recovery steps. Inspect the script's guards before using it.
- Use `scripts/test-env.sh`, `scripts/bhyve-test-env.sh` or
  `scripts/qemu-arm64-test-env.sh` only in their isolated environments. Never
  run privileged or destructive host operations on a developer machine, and
  clean up only managed test resources.
- Follow the `freebsd-e2e` skill for guest setup, failure injection, residue
  checks, fixture capture and diagnostics.

## 🧹 Audits and Carry-overs

- Run `make audit-tickets` and `make audit-phase-exit PHASE=<n>` before
  declaring the phase exited. Record the verdict in the phase-exit report.
- Open partition epics are reported so they close with the phase exit; they
  are not findings. Every open concrete ticket in the phase must either be
  closed or have `carry-over/approved`, an assignee and a maintainer comment
  containing the exact lines:
  `Carry-over approved for phase <PHASE> exit: <reason>`,
  `Receiving phase: <phase>`, `Risk: <residual risk>` and
  `Review trigger: <date or condition>`.
- Agents must not approve carry-overs, apply `carry-over/approved`, close
  incomplete tickets, or relabel or move work to evade the audit. Escalate
  unresolved scope to a follow-up ticket and wait for maintainer approval.
- Update affected documentation and open the closing pull request through the
  `pull-request-lifecycle` skill; record approved carry-overs and the audit
  verdict in the phase-exit report without overstating evidence.

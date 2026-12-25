---
name: spec-kit-workflow
description: Use when running Spec Kit specification, clarification, planning, tasking or implementation commands, reviewing generated artefacts, or mapping specification work to harry-potter tickets and managed assets.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout and the repository tooling; Spec Kit commands operate on local specifications, plans, tasks and tickets without requiring a daemon or external service.
---

# 🧩 Spec Kit Workflow

Use this skill when preparing or carrying out substantial feature work with
Spec Kit. Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md), the
[constitution](../../../.specify/memory/constitution.md) and
[.specify/project.yaml](../../../.specify/project.yaml) first; they remain
canonical.

## 🗺️ Command Selection and Review Gates

- Use `/speckit-specify` for substantial features and review the resulting
  specification before planning. Use `/speckit-clarify` to resolve ambiguous
  requirements before the plan, and `/speckit-analyze` or `/speckit-checklist`
  to check consistency and quality when the feature warrants it.
- Use `/speckit-plan` after the specification is reviewed, review the plan,
  then run `/speckit-tasks` and review the task list before
  `/speckit-implement`. Do not treat scaffold output, templates or proposed
  architecture as implemented behaviour.
- Use `/speckit-converge` or a follow-up specification when reviewed scope
  changes. Amend [the constitution](../../../.specify/memory/constitution.md)
  only through `/speckit-constitution` with maintainer review, and keep
  [AGENTS.md](../../../AGENTS.md) consistent with it.
- Keep changes within the current [BRD.md](../../../BRD.md) phase. Do not pull
  later-phase behaviour forward without a reviewed specification.

## 🔐 Managed Assets and Local Adaptations

- Preserve managed Spec Kit assets unless the task or a Spec Kit update
  requires changes: `.specify/templates/`, `.specify/scripts/`,
  `.specify/workflows/`, `.specify/integrations/` and `.github/skills/`.
  Do not duplicate managed command instructions in project skills.
- Keep project-specific workflows under `.opencode/skills/` and project
  templates and adaptations in their owning paths. Managed `.github/` files
  may use their required filenames; project-authored YAML uses `.yaml`.
- Map every concrete task to one ticket with `Spec task: TNNN` or
  `Spec task: none (reason)`, `Requirements:` and `Depends on:`. Follow the
  `ticket-audit` and `pull-request-lifecycle` skills for issue hierarchy,
  branch, checks and merge rules.
- Tick tasks in the phase `tasks.md` only in the final pull request that
  completes them; record leftover scope as follow-up tickets. Keep fixture
  captures separate from behaviour changes and stay within pull request size
  limits and file-length checks.
- Run the relevant repository checks before opening or promoting a pull
  request, including spelling, documentation links, formatting, file lengths,
  coverage gate and PR size as applicable.

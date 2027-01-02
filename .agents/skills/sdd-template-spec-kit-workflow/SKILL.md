---
name: sdd-template-spec-kit-workflow
description: Use when running Spec Kit specification, clarification, planning, tasking or implementation commands, reviewing generated artefacts, or mapping specification work to repository tickets and managed assets.
license: BSD-3-Clause
compatibility: Requires a repository checkout with Spec Kit assets and the repository's documented tooling; commands operate on local specifications, plans, tasks and tickets without requiring a daemon or external service unless the repository documents one.
metadata:
  module: sdd-template
  module-version: unreleased
  source: skills/spec-kit-workflow/SKILL.md
---

# 🧩 Spec Kit Workflow

Use this skill when preparing or carrying out substantial feature work with
Spec Kit. Read `AGENTS.md`,
`CONTRIBUTING.md`,
`DEVELOPMENT.md`, the
`.specify/memory/constitution.md` and
`project.yaml` first; they remain
canonical.

## 🗺️ Command Selection and Review Gates

- Use `/speckit-specify` for substantial features and review the resulting
  specification before planning. Use `/speckit-clarify` to resolve ambiguous
  requirements before the plan, and `/speckit-analyze` or `/speckit-checklist`
  to check consistency and quality when the feature or repository workflow
  warrants it.
- Use `/speckit-plan` after the specification is reviewed, review the plan,
  then run `/speckit-tasks` and review the task list before
  `/speckit-implement`. Do not treat scaffold output, templates or proposed
  architecture as implemented behaviour.
- When a specification records open or resolved decisions, use prose
  subsections or bullet entries with the identifier, status and rationale.
  Do not use wide multi-column Markdown tables for decision records.
- Use `/speckit-converge` or a follow-up specification when reviewed scope
  changes. Amend the `.specify/memory/constitution.md`
  only through `/speckit-constitution` with maintainer review, and keep
  `AGENTS.md` consistent with it.
- Keep changes within the reviewed phase or delivery boundary recorded in the
  repository roadmap or requirements document. Do not pull later-phase
  behaviour forward without a reviewed specification.

## 🔐 Managed Assets and Local Adaptations

- Preserve managed Spec Kit assets unless the task or a Spec Kit update
  requires changes: `.specify/templates/`, `.specify/scripts/`,
  `.specify/workflows/`, `.specify/integrations/` and `.github/skills/`.
  Do not duplicate managed command instructions in project skills.
- Keep project-owned workflows in the repository's documented project-skill
  directory, separate from managed assets. Put project templates and
  adaptations in their documented owning paths and follow the repository's
  filename, formatting and style rules; managed files may require filenames
  or extensions that differ from project-authored files.
- Follow the repository's ticket and task traceability rules in
  `CONTRIBUTING.md`, `AGENTS.md` and `project.yaml`, including
  `Spec task: TNNN` or `Spec task: none (reason)`, `Requirements:` and
  `Depends on:` when the repository uses those fields. Follow the
  `ticket-audit` and `pull-request-lifecycle` skills for issue hierarchy,
  branch, checks and merge rules.
- Tick tasks in the owning phase tasks list only in the final pull request
  that completes them; record leftover scope as follow-up tickets. Keep
  fixture captures separate where required, respect documented file-length and
  pull-request size limits, and never extend baselines for new work without an
  approved exception.
- Run the checks documented in `DEVELOPMENT.md` and `CONTRIBUTING.md` before
  opening or promoting a pull request, including documentation, spelling,
  formatting, file-length, coverage, cross-build and size checks as
  applicable. Report checks or platforms that were not run.

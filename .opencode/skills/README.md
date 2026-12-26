# 🧰 Project Skills

This directory holds project-owned agent workflows. Each `<name>/SKILL.md`
carries frontmatter (`name`, `description`, `license`, `compatibility`) and
operational guidance. Managed Spec Kit assets remain in `.github/skills/` and
are not edited here.

## 🧭 Portability Classification

Portable skills are repository-agnostic process workflows. They take commands,
paths, checks, ticket fields and delivery conventions from canonical repository
documents (`.specify/project.yaml`, `AGENTS.md`, `CONTRIBUTING.md`,
`DEVELOPMENT.md`, the constitution and reviewed specifications or runbooks)
instead of hardcoding one product or platform. They are candidates for export
to the SDD template project in the sibling `../sdd-template` checkout in a
later task; this repository remains their canonical home for now.

Repository-specific skills encode harry's architecture, runtime, FreeBSD host
behaviour, package layout, command tree or E2E scripts. Keep them in this
repository and do not export them to a generic template without a separate
project-specific adaptation.

| Skill | Classification | Rationale |
| :--- | :--- | :--- |
| [`spec-kit-workflow`](spec-kit-workflow/SKILL.md) | Portable | Spec Kit command selection, managed asset handling and ticket/task traceability; repository conventions come from canonical documents. |
| [`pull-request-lifecycle`](pull-request-lifecycle/SKILL.md) | Portable | Ticket, branch, draft, ready, review, stacked-layer and post-merge workflow; commands and limits come from repository documents. |
| [`ticket-audit`](ticket-audit/SKILL.md) | Portable | Issue and board hygiene, ticket identity and traceability; uses the configured ticket key and repository audit rules. |
| [`docs-compatibility`](docs-compatibility/SKILL.md) | Portable | Documentation currency, generated references, optional compatibility tables, style and checks. |
| [`phase-exit`](phase-exit/SKILL.md) | Portable | Phase or milestone exit readiness, evidence, audits and carry-over guardrails; repository environments and scripts stay in canonical docs. |
| [`diagramming`](diagramming/SKILL.md) | Portable | Mermaid-first diagrams, the D2 exception, placement, ownership and verification. |
| [`build-jailfile`](build-jailfile/SKILL.md) | Repository-specific | Encodes harry's Jailfile parser, build profiles, cache identity, contracts and fixtures. |
| [`cli-command`](cli-command/SKILL.md) | Repository-specific | Encodes harry's Cobra command tree, flags, command tests and generated references. |
| [`freebsd-e2e`](freebsd-e2e/SKILL.md) | Repository-specific | Encodes FreeBSD guest and host scripts, the E2E harness, failure injection and fixture capture. |
| [`host-adapters`](host-adapters/SKILL.md) | Repository-specific | Encodes harry's Go host adapter seams, error classes and golden fixtures. |
| [`lifecycle-service`](lifecycle-service/SKILL.md) | Repository-specific | Encodes harry's lifecycle services, state transitions, rollback and command seams. |
| [`state-schema-migrations`](state-schema-migrations/SKILL.md) | Repository-specific | Encodes harry's persisted JSON schemas, validators, locking and migrations. |

## 🧱 Authoring and Export Checklist

- Link canonical repository files instead of copying fixed commands, absolute
  paths, operating-system names, language or runtime assumptions, numeric size
  thresholds or ticket prefixes into a portable skill.
- Keep the workflow genuinely useful: preserve ordering, explicit checks,
  failure handling, stop conditions, review gates, safety boundaries and
  evidence expectations.
- Derive repository-specific values from `.specify/project.yaml` or the
  canonical documents. If a convention is not documented, say to follow the
  repository's documented rule or ask the maintainer rather than inventing one.
- Keep frontmatter complete and preserve managed `.github/skills/` Spec Kit
  assets. Do not duplicate managed command instructions in project skills.
- Record a skill's classification and rationale in this index when adding or
  changing project skills. Before exporting portable skills to the template,
  review the template's `AGENTS.md`, `CONTRIBUTING.md`, `DEVELOPMENT.md` and
  `.specify/project.yaml` for any convention a skill expects.

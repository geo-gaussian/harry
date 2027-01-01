# 🧰 Project Skills

This directory holds repository-owned agent workflows for harry. Each
`<name>/SKILL.md` carries frontmatter (`name`, `description`, `license`,
`compatibility`) and operational guidance. Managed Spec Kit assets remain in
`.github/skills/` and are not edited here.

Portable process and document-style skills were extracted to their owning
modules and installed as managed copies under `.agents/skills/`:

- `.agents/skills/sdd-template-spec-kit-workflow/SKILL.md`
- `.agents/skills/sdd-template-pull-request-lifecycle/SKILL.md`
- `.agents/skills/sdd-template-ticket-audit/SKILL.md`
- `.agents/skills/sdd-template-phase-exit/SKILL.md`
- `.agents/skills/joyce-diagramming/SKILL.md`
- `.agents/skills/joyce-docs-compatibility/SKILL.md`

Those copies are owned by `geo-gaussian/sdd-template` and `geo-gaussian/joyce`;
do not edit them locally. Propose changes in the owning module and update the
installed copy through a reviewed module pin change.

## 🗂️ Repository-Specific Skills

These skills encode harry's architecture, runtime, FreeBSD host behaviour,
package layout, command tree or E2E scripts. Keep them in this repository.

| Skill | Rationale |
| :--- | :--- |
| [`build-jailfile`](build-jailfile/SKILL.md) | Encodes harry's Jailfile parser, build profiles, cache identity, contracts and fixtures. |
| [`cli-command`](cli-command/SKILL.md) | Encodes harry's Cobra command tree, flags, command tests and generated references. |
| [`freebsd-e2e`](freebsd-e2e/SKILL.md) | Encodes FreeBSD guest and host scripts, the E2E harness, failure injection and fixture capture. |
| [`host-adapters`](host-adapters/SKILL.md) | Encodes harry's Go host adapter seams, error classes and golden fixtures. |
| [`lifecycle-service`](lifecycle-service/SKILL.md) | Encodes harry's lifecycle services, state transitions, rollback and command seams. |
| [`state-schema-migrations`](state-schema-migrations/SKILL.md) | Encodes harry's persisted JSON schemas, validators, locking and migrations. |

## 🧱 Authoring Checklist

- Link canonical repository files instead of copying fixed commands, absolute
  paths, operating-system names, language or runtime assumptions, numeric size
  thresholds or ticket prefixes.
- Preserve ordering, explicit checks, failure handling, stop conditions, review
  gates, safety boundaries and evidence expectations.
- Keep frontmatter complete and preserve managed `.github/skills/` Spec Kit
  assets. Do not duplicate managed command instructions in project skills.
- Record a skill's rationale in this index when adding or changing project
  skills.

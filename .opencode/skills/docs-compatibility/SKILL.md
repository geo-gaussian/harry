---
name: docs-compatibility
description: Use when updating README, architecture, CLI reference, Docker compatibility tables or badges, or auditing documentation links, British English, heading styles and generated documentation checks.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout with Go, Node.js, pnpm and the repository documentation checks; documentation checks are read-only against local files.
---

# 📚 Documentation and Compatibility Workflow

Use this skill when changing user, architecture, compatibility or generated
documentation. Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md),
[README.md](../../../README.md),
[ARCHITECTURE.md](../../../ARCHITECTURE.md) and
[docs/docker-compatibility.md](../../../docs/docker-compatibility.md) first;
they remain canonical.

## 🔄 Currency and Evidence

- Update documentation whenever verified behaviour changes, and never claim a
  feature is complete or supported without unit, adapter and relevant E2E
  evidence. Keep planned, partial and out-of-scope rows explicit.
- Keep [docs/docker-compatibility.md](../../../docs/docker-compatibility.md)
  and the README compatibility badge in sync; run
  `make check-docker-compat` after either changes.
- Treat [docs/cli-reference.md](../../../docs/cli-reference.md) and man pages
  as generated output from the Cobra command tree. Run `make docs` after
  command, flag or help changes and inspect the generated diff; do not
  hand-edit generated reference content.
- Describe verified FreeBSD platform differences explicitly. Never name a
  development host operating system as a supported runtime or test platform,
  and keep secrets and sensitive host detail out of docs, logs and fixtures.

## ✍️ Style and Links

- Write project-authored prose in British English, starting every Markdown
  heading at levels 1–3 with a relevant emoji. Preserve headings and
  filenames required by managed tools, including Spec Kit assets.
- Use relative Markdown links and check targets exist. Link issues, commits,
  releases and tags as evidence rather than workflow runs, jobs or expiring
  artefacts. Do not manually wrap issue, pull request or comment prose.
- Name project-authored YAML files `.yaml`, never `.yml`. Managed Spec Kit
  assets, GitHub discussion forms, `.github/dependabot.yml` and archived
  evidence keep their upstream filenames.
- Keep prose concise and consistent with the canonical documents rather than
  duplicating specifications in multiple places.

## ✅ Checks

1. After documentation-only changes, run `make check-docs check-spelling
   check-yaml-ext check-docker-compat check-file-length check-inline-programs`
   and `make check-pr-size` for the pull request.
2. After command or code changes, also run formatting, vet, tests,
   `make coverage-gate`, Windows cross-builds and `make docs`, following
   `cli-command` and `pull-request-lifecycle`.
3. Review the documentation audit item in the pull request description:
   relevance, currency, consistency, links, style and verified evidence.
   Stop at a ready pull request for maintainer review and merge.

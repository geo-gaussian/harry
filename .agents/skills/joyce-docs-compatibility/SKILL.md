---
name: joyce-docs-compatibility
description: Use when updating repository documentation, generated references, compatibility or status tables and badges, or auditing documentation links, prose style and documentation checks.
license: BSD-3-Clause
compatibility: Requires a repository checkout and the documentation or check tooling documented by the repository; documentation checks are read-only against local files.
metadata:
  module: joyce
  module-version: unreleased
  source: skills/docs-compatibility/SKILL.md
---

# 📚 Documentation and Compatibility Workflow

Use this skill when changing user, architecture, compatibility, generated or
operational documentation. Read `AGENTS.md`,
`CONTRIBUTING.md`,
`DEVELOPMENT.md`, `README.md`,
`ARCHITECTURE.md` and any repository compatibility
or status source first; they remain canonical.

Use Joyce document-style configuration in `joyce.yaml` and run `joyce check --root .` when the local command is available. The step-level action is `geo-gaussian/joyce/actions/check`.

## 🔄 Currency and Evidence

- Update documentation whenever verified behaviour changes, and never claim a
  feature is complete or supported without the evidence required by the
  repository. Keep planned, partial and out-of-scope rows or statements
  explicit.
- When the repository maintains compatibility or status tables and badges,
  keep them in sync with their canonical source and run the documented check
  after changing either.
- Treat generated references, command help and man pages as generated output
  from their owning source. Run the documented generation command after
  source or help changes and inspect the generated diff; do not hand-edit
  generated reference content.
- Describe verified platform or environment differences explicitly. Never
  present a development host or operating system as a supported runtime or
  test platform unless verified, and keep secrets and sensitive host detail
  out of documentation, logs, examples and fixtures.
- Where a compatibility policy or status vocabulary exists, define it in the
  canonical document and use its evidence rules rather than inventing
  partial-support semantics locally.

## ✍️ Style and Links

- Follow the repository's documented prose language, style, heading and
  formatting conventions. Every project-authored Markdown heading at levels
  1–3 MUST start with a relevant emoji. This requirement is unconditional and
  independent of repository configuration. Preserve exact headings and
  filenames only where an external tool or managed asset requires them
  verbatim; those are not project-authored content.
- Use relative Markdown links and check their targets exist. Link issues,
  commits, releases and tags as durable evidence rather than workflow runs,
  jobs or expiring artefacts. Do not manually wrap issue, pull-request or
  comment prose to a fixed width.
- Follow the repository's filename and extension rules for project-authored
  files, preserving upstream filenames required by managed tools.
- Keep prose concise and consistent with the canonical documents rather than
  duplicating specifications in multiple places.

## ✅ Checks

1. After documentation-only changes, run the repository's documented
   documentation checks from `DEVELOPMENT.md` or `CONTRIBUTING.md`, covering
   links, spelling, formatting, YAML extensions, compatibility or status
   consistency, file lengths, inline programs and pull-request size as
   applicable.
2. After command or code changes, also run the documented formatting,
   vet or type-checking, tests, coverage, cross-build and documentation
   generation checks.
3. Review the documentation audit item in the pull-request description:
   relevance, currency, consistency, links, style and verified evidence.
   Report checks that could not be run, and stop at a ready pull request for
   maintainer review and merge.

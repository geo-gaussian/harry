---
name: diagramming
description: Use when adding or updating architecture, lifecycle, data-flow or operational diagrams in harry Markdown documentation, choosing Mermaid by default and the D2 exception when Mermaid is insufficient.
license: BSD-3-Clause
compatibility: Requires a harry repository checkout and Markdown documentation; Mermaid renders in supported Markdown viewers, while D2 diagrams need local rendering until automation exists.
---

# 🗺️ Diagramming Workflow

Use this skill for architecture and documentation diagrams. Read
[AGENTS.md](../../../AGENTS.md), [DEVELOPMENT.md](../../../DEVELOPMENT.md),
[ARCHITECTURE.md](../../../ARCHITECTURE.md) and the relevant specification or
runbook before changing diagrams; those documents remain canonical.

## 🧭 Default format: Mermaid

- Write diagrams as inline `mermaid` fenced code blocks in Markdown by
  default. The source stays reviewable, diffable and renderable in Markdown
  viewers without a committed binary asset.
- Prefer a small number of focused diagrams over one large diagram:
  `flowchart` for component and privilege boundaries, `sequenceDiagram` for
  request/operation flows, `stateDiagram-v2` for lifecycle states and
  `erDiagram` for data relationships.
- Keep node labels short, use stable non-secret IDs and show only the
  relationships needed to explain the decision. Avoid styling noise, colour-only
  meaning and decorative icons.
- Add a nearby prose caption or summary describing what the diagram shows and
  what is current versus planned. Diagrams must not claim unimplemented
  behaviour as shipped.
- Do not put real hostnames, addresses, secrets, credentials, usernames or
  environment values in diagram source or rendered output.

## 🧱 D2 exception

Use D2 only when Mermaid cannot express the diagram clearly, for example a
dense architecture layout with crossing relationships or advanced grouping that
Mermaid layouts unreadably:

- Tell the maintainer in the issue or pull request why Mermaid is insufficient
  and that D2 is being used.
- Keep the `.d2` source in the owning docs/diagram directory and commit its
  rendered SVG (with alternative text or a prose summary) when the diagram is
  consumed in Markdown; never commit only an opaque image without source.
- D2 rendering automation is deferred until a real D2 diagram needs it. Record
  the manual render command and any follow-up automation need in the pull
  request or documentation; do not add a binary or CI toolchain dependency
  silently.
- Verify the rendered output in the same change and keep the source and render
  in sync.

## 📍 Placement and ownership

- High-level component, adapter, privilege and state boundaries belong in
  [`ARCHITECTURE.md`](../../../ARCHITECTURE.md).
- Domain entities and lifecycle/state transitions belong in the owning
  specification's `data-model.md`, `spec.md` or `contracts/`.
- Operator steps, request flows and clean-host topology belong in the relevant
  quickstart or [test-host runbook](../../../docs/test-host.md).
- Link to an existing diagram instead of copying it into multiple documents. If
  a reader needs a different perspective, create a focused diagram with a
  clear owner and link both directions.
- Update the diagram in the same pull request as the behaviour or decision it
  describes; stale diagrams are defects.

## ✅ Verification

- Run `make check-docs`, `make check-spelling` and the applicable formatting or
  size checks before opening a pull request.
- Preview Mermaid rendering in a supported Markdown viewer and check labels,
  arrows, legends and accessibility summaries; do not rely only on raw source.
- For D2, verify the committed SVG matches the source and note the manual
  render step in the pull request documentation audit.
- Keep diagram text in British English and preserve the repository's
  emoji-prefixed heading style for surrounding prose.

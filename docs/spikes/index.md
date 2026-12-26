---
title: Spike Evidence
permalink: /spikes/
---

# 🧪 Spike Evidence

Each spike is a timeboxed investigation. The protected
`spike/HP-<NNN>` tag is the immutable record; the Discussion carries
the narrative and small attachments; this site is only a readable index. New
spikes commit the patch, logs, commands and provenance in the tagged commit.
The historical spikes keep their evidence in the protected tags and
Discussions.

## 🧭 Workflow

1. Open the Discussion with the provisional title `Spike: <title>` and only
   the question, context and impact. No experiments yet.
2. Create a brief spike issue, edit its title to start with
   `HP-<NNN>: `, retitle the Discussion to
   `Spike HP-<NNN>: <title>`, link both ways, assign the issue and set
   it In Progress.
3. Put findings and the verdict in Discussion comments and the issue.
4. Commit the evidence, tag the evidence commit `spike/HP-<NNN>`, and
   delete the scratch branch.
5. Run `make check-spike-assets`, attach convenience copies, then close and lock
   the Discussion. No product release.

The historical pages below show the verdict in the Discussion description
because they were migrated after the fact; future spikes use comments.

| Spike | Title | Evidence |
| :--- | :--- | :--- |
| HP-056 | R-17 FreeBSD E2E environment | [page]({{ '/spikes/hp-056/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/108) |
| HP-057 | R-2 loopback persistence | [page]({{ '/spikes/hp-057/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/109) |
| HP-058 | R-1 per-jail configuration start and stop | [page]({{ '/spikes/hp-058/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/110) |
| HP-059 | R-9 base.txz extraction | [page]({{ '/spikes/hp-059/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/111) |
| HP-081 | Local QEMU+Vagrant FreeBSD arm64 E2E environment | [page]({{ '/spikes/hp-081/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/142) |
| HP-531 | Designing the Phase 4 rootless privilege helper | [page]({{ '/spikes/hp-531/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry/discussions/530) |

## 📐 Format

- Tag: `spike/HP-<NNN>`
- Discussion and page title: `Spike HP-<NNN>: <title>`
- Pages path: `/spikes/hp-<NNN>/`
- Attachments: run `make check-spike-assets` before uploading them.

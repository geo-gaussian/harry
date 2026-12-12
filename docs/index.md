---
title: harry-potter
---

# 🧙 harry-potter

FreeBSD jail lifecycle manager. Phase 1 is the MVP core: prepare a host, pull an
official FreeBSD image and run a detached jail.

> **Source of truth:** the repository. This site is a readable index; issues,
> specifications, tags and releases remain authoritative.

## 🚦 Current Phase

Phase 1 — MVP core is in progress. `host-setup`, `pull`, `run -d`, `ps`, `exec`,
`stop`, `rm`, `images` and `rmi` are implemented; interactive `exec -it`,
ports and the E2E harness are planned. See the
[BRD](https://github.com/geo-gaussian/harry-potter/blob/main/BRD.md),
[specification](https://github.com/geo-gaussian/harry-potter/tree/main/specs/001-mvp-core)
and [Phase 1 milestone](https://github.com/geo-gaussian/harry-potter/milestone/1).

## 🧪 Spike Evidence

Spikes are archived as protected `spike/HP-NNN` tags. The tagged commit carries
the patch, logs and provenance; the Discussion carries the narrative and small
attachments.

| Spike | Title | Evidence |
| :--- | :--- | :--- |
| HP-056 | R-17 FreeBSD E2E environment | [page]({{ '/spikes/hp-056/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/108) |
| HP-057 | R-2 loopback persistence | [page]({{ '/spikes/hp-057/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/109) |
| HP-058 | R-1 per-jail configuration start and stop | [page]({{ '/spikes/hp-058/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/110) |
| HP-059 | R-9 base.txz extraction | [page]({{ '/spikes/hp-059/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/111) |

## 🔗 Links

- [README](https://github.com/geo-gaussian/harry-potter)
- [Quickstart](https://github.com/geo-gaussian/harry-potter/blob/main/specs/001-mvp-core/quickstart.md)
- [Development guide](https://github.com/geo-gaussian/harry-potter/blob/main/DEVELOPMENT.md)
- [Discussions](https://github.com/geo-gaussian/harry-potter/discussions)
- [Releases](https://github.com/geo-gaussian/harry-potter/releases)

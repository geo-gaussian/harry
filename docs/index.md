---
title: harry-potter
---

# 🧙 harry-potter

FreeBSD jail lifecycle manager. Phase 1 is the MVP core: prepare a host, pull an
official FreeBSD image and run a detached jail.

> **Source of truth:** the repository. This site is a readable index; issues,
> specifications, tags and releases remain authoritative.

## 🚀 MVP Release

The MVP release **v0.1.0** was published on 19 December 2026; the
[changelog](https://github.com/geo-gaussian/harry-potter/blob/main/CHANGELOG.md)
records its contents. Phase 1 (MVP core) and Phase 2 (declarative builds) are
delivered: `host-setup` owns the managed `/etc/pf.conf`, `/etc/devfs.rules` and
`/etc/rc.conf.d/netif` blocks, `hp init` scaffolds a commented starter
`Jailfile`, and `hp build`, `hp tag` and `hp history` support Docker/BSD
profiles, layer caching, extended directives and modifiers, and built-image
lifecycle. The implementation is verified by unit tests, the FreeBSD 14.5
`amd64` E2E job and the clean-host `amd64`/`arm64` Phase 2 exit report in the
[Phase 2 quickstart](https://github.com/geo-gaussian/harry-potter/blob/main/specs/002-declarative-builds/quickstart.md#-phase-2-exit-report).
See the
[Docker compatibility reference](https://github.com/geo-gaussian/harry-potter/blob/main/docs/docker-compatibility.md),
[BRD](https://github.com/geo-gaussian/harry-potter/blob/main/BRD.md),
[Phase 1 specification](https://github.com/geo-gaussian/harry-potter/tree/main/specs/001-mvp-core),
[Phase 2 specification](https://github.com/geo-gaussian/harry-potter/tree/main/specs/002-declarative-builds),
[Phase 2 milestone](https://github.com/geo-gaussian/harry-potter/milestone/2) and
the [releases page](https://github.com/geo-gaussian/harry-potter/releases).

## 🧪 Spike Evidence

Spikes are archived as protected `spike/HP-<issue number>` tags; historical
spikes keep their earlier `spike/HP-NNN` tags. The tagged commit carries the
patch, logs and provenance; the Discussion carries the narrative and small
attachments.

| Spike | Title | Evidence |
| :--- | :--- | :--- |
| HP-056 | R-17 FreeBSD E2E environment | [page]({{ '/spikes/hp-056/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/108) |
| HP-057 | R-2 loopback persistence | [page]({{ '/spikes/hp-057/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/109) |
| HP-058 | R-1 per-jail configuration start and stop | [page]({{ '/spikes/hp-058/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/110) |
| HP-059 | R-9 base.txz extraction | [page]({{ '/spikes/hp-059/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/111) |
| HP-081 | Local QEMU+Vagrant FreeBSD arm64 E2E environment | [page]({{ '/spikes/hp-081/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry-potter/discussions/142) |

## 🔗 Links

- [README](https://github.com/geo-gaussian/harry-potter)
- [Phase 1 quickstart](https://github.com/geo-gaussian/harry-potter/blob/main/specs/001-mvp-core/quickstart.md)
- [Phase 2 quickstart](https://github.com/geo-gaussian/harry-potter/blob/main/specs/002-declarative-builds/quickstart.md)
- [Phase 2 CLI contract](https://github.com/geo-gaussian/harry-potter/blob/main/specs/002-declarative-builds/contracts/cli.md)
- [Phase 2 Jailfile syntax contract](https://github.com/geo-gaussian/harry-potter/blob/main/specs/002-declarative-builds/contracts/jailfile.md)
- [Changelog](https://github.com/geo-gaussian/harry-potter/blob/main/CHANGELOG.md)
- [CLI reference](https://github.com/geo-gaussian/harry-potter/blob/main/docs/cli-reference.md)
- [Jailfile reference](https://github.com/geo-gaussian/harry-potter/blob/main/docs/jailfile-reference.md)
- [Docker compatibility](https://github.com/geo-gaussian/harry-potter/blob/main/docs/docker-compatibility.md)
- [Development guide](https://github.com/geo-gaussian/harry-potter/blob/main/DEVELOPMENT.md)
- [Discussions](https://github.com/geo-gaussian/harry-potter/discussions)
- [Releases](https://github.com/geo-gaussian/harry-potter/releases)

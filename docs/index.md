---
title: Harry
---

# 🧙 Harry

FreeBSD jail lifecycle manager. The canonical command is `harry` (`hp` is its shorthand alias). Phases 1–4 are delivered in v0.3.0:
prepare a host, pull an official FreeBSD image, build cached images with live
`RUN` output, run and manage VNET jails, inspect logs and host usage, persist
volumes, apply limits, move jail state to and from images and use typed private
System V IPC capabilities through the narrow root-owned `potter` helper. The
helper is the only background service; there is no general-purpose daemon,
scheduler, remote API or observability collector.

> **Source of truth:** the repository. This site is a readable index; issues,
> specifications, tags and releases remain authoritative.

## 🚀 Releases

The current release **v0.3.0** was published on 2 January 2027; the
[changelog](https://github.com/geo-gaussian/harry/blob/main/CHANGELOG.md)
records its contents and the
[v0.2.0 to v0.3.0 migration guide](https://github.com/geo-gaussian/harry/blob/main/docs/migration-v0.2-to-v0.3.md)
covers its rootless helper, nested configuration, private state, VNET and
capability changes. Phases 1–4 are delivered: `host-setup` owns managed
`/etc/pf.conf`, `/etc/devfs.rules` and `/etc/rc.conf.d/netif` blocks,
deterministic Docker/BSD builds with layer caching and live `RUN` output,
complete jail lifecycle, shared structured output, volumes and mounts,
resource limits, jail-to-image transfer, runtime directives, pruning,
helper-managed VNET networks and jails, and typed private-namespace
capabilities. The implementation is verified by unit tests, the FreeBSD 14.5
`amd64` E2E job and clean-host evidence in the
[Phase 2](https://github.com/geo-gaussian/harry/blob/main/specs/002-declarative-builds/quickstart.md#-phase-2-exit-report),
[Phase 3](https://github.com/geo-gaussian/harry/blob/main/specs/003-operational-parity/quickstart.md#-phase-3-exit-report)
and [Phase 4](https://github.com/geo-gaussian/harry/blob/main/specs/004-rootless-virtual-networking/quickstart.md#-phase-4-exit-report)
exit reports. See the
[Docker compatibility reference](https://github.com/geo-gaussian/harry/blob/main/docs/docker-compatibility.md),
[BRD](https://github.com/geo-gaussian/harry/blob/main/BRD.md),
[Phase 1 specification](https://github.com/geo-gaussian/harry/tree/main/specs/001-mvp-core),
[Phase 2 specification](https://github.com/geo-gaussian/harry/tree/main/specs/002-declarative-builds),
[Phase 3 specification and plan](https://github.com/geo-gaussian/harry/tree/main/specs/003-operational-parity),
[Phase 4 specification and plan](https://github.com/geo-gaussian/harry/tree/main/specs/004-rootless-virtual-networking),
[Phase 4 milestone](https://github.com/geo-gaussian/harry/milestone/6) and
the [releases page](https://github.com/geo-gaussian/harry/releases).

## 🧪 Spike Evidence

Spikes are archived as protected `spike/HP-<NNN>` tags; historical
spikes keep their existing tags. The tagged commit carries the
patch, logs and provenance; the Discussion carries the narrative and small
attachments.

| Spike | Title | Evidence |
| :--- | :--- | :--- |
| HP-056 | R-17 FreeBSD E2E environment | [page]({{ '/spikes/hp-056/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry/discussions/108) |
| HP-057 | R-2 loopback persistence | [page]({{ '/spikes/hp-057/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry/discussions/109) |
| HP-058 | R-1 per-jail configuration start and stop | [page]({{ '/spikes/hp-058/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry/discussions/110) |
| HP-059 | R-9 base.txz extraction | [page]({{ '/spikes/hp-059/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry/discussions/111) |
| HP-081 | Local QEMU+Vagrant FreeBSD arm64 E2E environment | [page]({{ '/spikes/hp-081/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry/discussions/142) |
| HP-531 | Designing the Phase 4 rootless privilege helper | [page]({{ '/spikes/hp-531/' | relative_url }}) · [discussion](https://github.com/geo-gaussian/harry/discussions/530) |

## 🔗 Links

- [README](https://github.com/geo-gaussian/harry)
- [Phase 1 quickstart](https://github.com/geo-gaussian/harry/blob/main/specs/001-mvp-core/quickstart.md)
- [Phase 2 quickstart](https://github.com/geo-gaussian/harry/blob/main/specs/002-declarative-builds/quickstart.md)
- [Phase 2 CLI contract](https://github.com/geo-gaussian/harry/blob/main/specs/002-declarative-builds/contracts/cli.md)
- [Phase 2 Jailfile syntax contract](https://github.com/geo-gaussian/harry/blob/main/specs/002-declarative-builds/contracts/jailfile.md)
- [Phase 3 quickstart](https://github.com/geo-gaussian/harry/blob/main/specs/003-operational-parity/quickstart.md)
- [Project status and validation details](https://github.com/geo-gaussian/harry/blob/main/docs/status.md)
- [Changelog](https://github.com/geo-gaussian/harry/blob/main/CHANGELOG.md)
- [v0.1.0 to v0.2.0 migration guide](https://github.com/geo-gaussian/harry/blob/main/docs/migration-v0.1-to-v0.2.md)
- [v0.2.0 to v0.3.0 migration guide](https://github.com/geo-gaussian/harry/blob/main/docs/migration-v0.2-to-v0.3.md)
- [Phase 4 quickstart](https://github.com/geo-gaussian/harry/blob/main/specs/004-rootless-virtual-networking/quickstart.md)
- [CLI reference](https://github.com/geo-gaussian/harry/blob/main/docs/cli-reference.md)
- [Jailfile reference](https://github.com/geo-gaussian/harry/blob/main/docs/jailfile-reference.md)
- [Docker compatibility](https://github.com/geo-gaussian/harry/blob/main/docs/docker-compatibility.md)
- [Development guide](https://github.com/geo-gaussian/harry/blob/main/DEVELOPMENT.md)
- [Discussions](https://github.com/geo-gaussian/harry/discussions)
- [Releases](https://github.com/geo-gaussian/harry/releases)

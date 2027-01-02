# 📊 Project Status

<!-- cspell:ignore sysvshm sysvsem sysvmsg sysvipc postgis -->

**Last updated:** 2 January 2027

## 📦 Current Release

**v0.3.0** was released on 2 January 2027. See
[CHANGELOG.md](../CHANGELOG.md) for the complete release notes. It delivers
Phase 4 rootless privilege separation and virtual networking: the unprivileged
operator CLI and narrow root-owned `potter` helper service, nested
configuration and private operator state, managed VNET networks and jails,
typed private-namespace capabilities, transient package bootstrap and live
build `RUN` output. It is verified by unit and adapter tests, the 100%
per-package coverage gate, the FreeBSD 14.5 E2E suite and identical clean-host
`amd64`/`arm64` phase-exit evidence.

Follow the [v0.1.0 to v0.2.0 migration guide](migration-v0.1-to-v0.2.md) for the
rename and the
[v0.2.0 to v0.3.0 migration guide](migration-v0.2-to-v0.3.md) before upgrading
a Phase 3 host to the helper-based workflow.

## ✅ Delivered Capabilities

### Phase 1 — MVP Core

Phase 1 lifecycle and port flows passed the FreeBSD 14.5 E2E suite and the
clean-host phase-exit checklist on `amd64` and `arm64`. Port publishing is
E2E-verified on the host-local path and was verified on the external LAN path
during the pinned hardware phase-exit run recorded in the
[Phase-Exit Report](../specs/001-mvp-core/quickstart.md#-phase-exit-report).

### Phase 2 — Declarative Builds

Phase 2 build, profile, cache, tag/history, built-image and clean-host ownership
flows passed the FreeBSD 14.5 E2E suite and the clean-host phase-exit checklist
on `amd64` and `arm64`; the side-by-side evidence is in the
[Phase 2 exit report](../specs/002-declarative-builds/quickstart.md#-phase-2-exit-report).

- `harry init` writes the commented starter `Jailfile` and refuses
  case-insensitive overwrite without `--force`.
- `harry host-setup` owns its delimited `/etc/pf.conf`, `/etc/devfs.rules` and
  `/etc/rc.conf.d/netif` blocks with backups, validation, rollback and
  confirmation.
- `harry build` selects a `Jailfile` or `Dockerfile` deterministically, supports
  strict Docker and BSD modes, applies the supported directives and `COPY`/`ADD`
  modifiers, caches immutable ZFS layers, streams live plan, cache, step,
  warning and result progress, supports `--quiet` and
  `--progress auto|plain|tty|rawjson`, and rejects Phase 6 syntax before
  mutation.
- `--runtime` selects the entry-point or run-control jail configuration;
  entry-point jails record their exit status and `ps -a` reports
  `exited (code)`, while run-control mode boots `/etc/rc` and shuts services
  down with `/etc/rc.shutdown`. `--rm` remains a follow-up.
- Attached `run -i` and `exec -i` inherit the host's standard streams, and `-t`
  requires a terminal; raw mode and window resizing are deferred by R-8.

### Phase 3 — Operational Parity

Phase 3 is complete with the same unit, FreeBSD 14.5 E2E and clean-host
`amd64`/`arm64` exit evidence recorded in the
[Phase 3 quickstart](../specs/003-operational-parity/quickstart.md#-phase-3-exit-report).
It adds:

- full jail lifecycle control (`create`, `start`, `restart`, `rename`, `pause`,
  `unpause`, `kill`, `cp`, `attach`, `top`, `wait`, `prune` and
  `STOPSIGNAL`-aware `stop`);
- synchronous observability (`logs`, `stats`, `events`, `system df` and
  `system info`) without a background collector;
- shared table, JSON and Go-template output;
- ZFS-backed named and anonymous volumes with bind mounts and `--volumes-from`;
- resource limits and `update`;
- jail-to-image `commit`/`diff`/`export`/`import`;
- `VOLUME`/`STOPSIGNAL`/`HEALTHCHECK` metadata;
- safe image, system and volume pruning; and
- live build progress with `--quiet` and `--progress`.

Crash recovery, build failure cleanup, lifecycle, volume and mount rollback,
observability, jail-to-image, limits, runtime-directive, prune and build-output
failures are E2E-verified. The
[Docker compatibility reference](docker-compatibility.md) records per-feature
evidence and the verification scope.

### Phase 4 — Rootless Privilege Separation and Virtual Networking

Phase 4 is complete with unit, adapter, FreeBSD 14.5 E2E and clean-host
`amd64`/`arm64` exit evidence recorded in the
[Phase 4 exit report](../specs/004-rootless-virtual-networking/quickstart.md#-phase-4-exit-report)
and is documented in the [Phase 4 quickstart](../specs/004-rootless-virtual-networking/quickstart.md)
and [v0.3.0 migration guide](migration-v0.2-to-v0.3.md). It adds:

- an unprivileged operator CLI in group `harry` backed by the narrow root-owned
  `potter` helper service over `/var/run/harry/potter.sock`; the helper is the
  only background process (no general-purpose daemon, scheduler, remote API or
  observability collector), authenticates kernel peer credentials, accepts only
  closed typed operations scoped to managed roots, journals mutations and
  redacts audit details; `harry helper setup` and root-only `harry helper
  repair` provide explicit bootstrap and reconciliation;
- the nested configuration schema (`paths.state`, `paths.log`, `zfs.dataset`,
  `network.jail.interface`, `network.jail.cidr`,
  `network.published-interface`, `stop.timeout` and `images.mirror`) with
  operator-private `0700`/`0600` state and logs, strict validation and explicit
  rejection of v0.2.0 legacy keys, environment names and paths;
- managed `epair(4)`/`bridge(4)` networks, VNET jails and default `harry`
  network, deterministic IPv4 IPAM, ownership and in-use protection, NAT/pass
  rules in `harry/net-<id>`, preserved port publishing, legacy loopback
  migration rejection and rollback/residue checks;
- typed private-namespace capabilities (`--cap-add`/`--cap-drop` for
  `sysvshm`, `sysvsem`, `sysvmsg` and the `sysvipc` alias) gated by root policy
  and rendered only as `"new"` namespaces, with persisted state, inspect output,
  restart persistence and rejection of `allow.sysvipc`, `inherit`, raw
  parameters, wildcards and invalid input;
- helper-owned VNET build jails, transient `ASSUME_ALWAYS_YES=yes` package
  bootstrap without persistence, and live streamed `RUN` stdout/stderr in
  terminal, plain, rawjson and quiet modes with bounded redacted/sanitised
  output, terminal clearing and scrollback-only `--keep-run-output`, cache-hit
  silence and zero output/residue persistence.

The Phase 4 exit report records the unverified clean-host items: unprivileged
CLI-side `pf` redirect application for published ports, attached foreground
`run -i`, the full automated E2E rerun, and real `pkg.FreeBSD.org`,
PostgreSQL 16 and PostGIS package evidence.

## 🧪 Validation

Every package meets the 100% per-package statement coverage gate, and the
FreeBSD 14.5 E2E suite exercises the host-backed workflows on `amd64`, including
the Phase 4 rootless helper, security, VNET, capability, package-bootstrap and
live build-output scenarios. Clean-host phase-exit evidence for Phases 1–4 is
recorded for both `amd64` and `arm64` in the linked Phase-Exit, Phase 2, Phase 3
and Phase 4 reports above.

## 🚧 Later Phases and Deferred Work

Phase 5 registry and image save/load distribution and Phase 6 advanced build
syntax remain planned. Examples for later phases describe the intended
interface, and unimplemented commands or flags fail explicitly before mutation.
[BRD.md](../BRD.md) records the phased plan and requirements.

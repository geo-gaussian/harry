# 📊 Project Status

**Last updated:** 31 December 2026

## 📦 Current Release

**v0.2.0** was released on 26 December 2026. See
[CHANGELOG.md](../CHANGELOG.md) for the complete release notes. It combines the
clean-break rename from `harry-potter` to `harry` with Phase 1 core lifecycle,
Phase 2 declarative builds and Phase 3 operational parity, verified by unit
tests, the 100% per-package coverage gate, the FreeBSD 14.5 E2E suite and
clean-host `amd64`/`arm64` phase-exit evidence.

Follow the
[v0.1.0 to v0.2.0 migration guide](migration-v0.1-to-v0.2.md) before upgrading
an existing host.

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
- no-daemon observability (`logs`, `stats`, `events`, `system df` and
  `system info`);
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

## 🧪 Validation

Every package meets the 100% per-package statement coverage gate, and the
FreeBSD 14.5 E2E suite exercises the host-backed workflows on `amd64`. Clean-host
phase-exit evidence for Phases 1–3 is recorded for both `amd64` and `arm64` in
the linked Phase-Exit, Phase 2 and Phase 3 reports above.

## 🚧 Later Phases and Deferred Work

Phase 4 rootless privilege separation and virtual networking is in progress.
Phase 5 registry and image save/load distribution and Phase 6 advanced build
syntax remain planned. Examples for later phases describe the intended
interface, and unimplemented commands or flags fail explicitly before mutation.
[BRD.md](../BRD.md) records the phased plan and requirements.

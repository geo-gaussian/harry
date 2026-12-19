# 🚀 Quickstart: Phase 2 — Declarative Builds, Profiles and Clean Host

**Feature**: `002-declarative-builds` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md) |
**Contracts**: [contracts/](./contracts/)

## 🎯 Purpose

This guide records the runnable Phase 2 validation scenarios that prove the
build engine, profiles, tags/history, clean-host setup and both supported
architectures end to end. It is a validation guide, not implementation
documentation; exact flags/outputs are fixed in the contracts. Commands are
executed as root on the isolated FreeBSD 14.5 environment unless noted.

## 🧰 Prerequisites

- An isolated FreeBSD `14.5-RELEASE` host/guest (`amd64` or `arm64`, any `-pN`)
  with ZFS and `pf` enabled, root access, console/rollback access and a clean
  state: no existing harry-potter datasets, state, anchors, devfs ruleset,
  loopback alias or test jails. The arm64 environment may be native or an
  emulated aarch64 guest; the verified QEMU arm64 fallback runner and host
  matrix are documented in
  [docs/test-host.md](../../docs/test-host.md#-local-qemu-arm64-guest), and the
  clean-host Phase 2 exit evidence is in the report below.
- The built `bin/harry-potter` binary (with `hp` aliases when installed).
- A local build context containing a `Jailfile` or `Dockerfile`; no registry
  access is required for pulling in Phase 2, but a `RUN` package-install scenario
  needs outbound FreeBSD mirror/package-repository access through the host stack.
- No manual `/etc/pf.conf` or `/etc/devfs.rules` edits are expected: `host-setup`
  owns its managed blocks in Phase 2.

## 🧪 Local Checks

```sh
make check-spelling
make check-docs
make check-yaml-ext
make check-file-length
make check-docker-compat
make vet
make test
make coverage-gate
```

CI also runs `make check-windows`, the FreeBSD cross-builds (amd64/arm64) and
the FreeBSD 14.5 E2E job. Fixture refreshes are separate reviewed changes with
updated FreeBSD version/command provenance.

## 👣 Operator Flow

### 🛠️ 1. Prepare a clean host with confirmation

```sh
bin/harry-potter host-setup --dry-run -y
bin/harry-potter host-setup -y
bin/harry-potter host-setup -y
```

- Interactive `host-setup --dry-run` displays checks, exact planned changes and
  asks for confirmation; declining exits non-zero with no changes.
- Without a terminal, no `-y`/`--yes` refuses with no changes; `-y`/`--yes`
  skips every prompt, including with `--dry-run`; `--dry-run` never writes.
- First `-y` creates datasets (including `layers`/`build`), data directory,
  loopback, managed `/etc/pf.conf` anchors and `/etc/devfs.rules` set with
  retained `.pre-harry-potter` backups; second `-y` reports no changes and exits
  0.
- Verify unrelated `/etc/pf.conf` lines are preserved, backups exist, SSH remains
  reachable after reload, and rollback instructions are documented.

### 🧾 2. Scaffold and select build files and profiles

```sh
mkdir demo && cd demo
hp init
# copy the starter to a Docker-named file for explicit selection
cp Jailfile custom.docker
```

After adding instructions to `Jailfile` (the context in the next section is a
complete example), build and select the file and profile:

```sh
hp build -t demo:latest .
hp build -f custom.docker -t demo:docker .
hp build --strict-docker-mode -t demo:docker .
hp build --strict-bsd-mode -t demo:bsd .
```

- `hp init` writes the commented starter `Jailfile` and next-step guidance;
  existing `Jailfile`/case variants are refused without `--force`.
- Selection precedence is `-f/--file` > case-insensitive deterministic discovery
  of `Jailfile` > `Potfile` > `Potionfile` > `Dockerfile`; no filesystem-order
  dependence, multiple case variants warn, selected path and mode are printed.
- Strict Docker mode applies to `Dockerfile`, `*.docker`, `*.dockerfiles` and
  `*.dockerfile`; BSD mode applies to Jailfile family names, BSD suffixes and
  unknown names. `--strict-docker-mode` and `--strict-bsd-mode` override the
  filename; both together fail before reading/mutation.
- Verify a Dockerfile builds unchanged in strict mode; naming it `Jailfile`
  switches to BSD mode and `--strict-docker-mode` restores Docker mode.

### 🏗️ 3. Build, cache and inspect a custom image

Create a context exercising the supported instructions and modifiers, for
example:

```dockerfile
FROM freebsd:14.5-RELEASE
ENV APP_HOME=/app
WORKDIR /app
COPY --chmod=644 --exclude=*.tmp app.conf /app/
ADD assets.tar.gz /app/assets/
USER root:wheel
LABEL org.example.role=web
MAINTAINER example@example.invalid
SHELL ["/bin/sh", "-c"]
RUN printf '%s\n' "$APP_HOME" > env.txt
ENTRYPOINT ["/bin/sh", "-c"]
CMD ["echo ready; exec sleep 300"]
```

(Create `app.conf` and the local tar archive `assets.tar.gz` in the build
context; the validation checklist covers ownership, modes, exclusions, labels,
user/shell and the full command matrix with controlled fixtures.)

```sh
hp build -t demo:latest .
hp build --no-cache -t demo:latest .
hp images
hp history demo:latest
hp tag demo:latest demo:v1
hp run -d --name app demo:latest
hp ps
hp exec app /bin/sh -c 'echo ok; pwd'
hp stop app
hp rm app
hp rmi demo:v1 demo:latest
```

- First build creates deterministic layer snapshots; they are listed in
  `history` with no `ENV` values/secrets.
- Repeat the build: selection/cache output reports reused layers, zero
  instructions execute and layer/image identities are unchanged.
- Change a copied file or modifier: only that layer and descendants rebuild;
  change an excluded `.tmp` file: cache remains hit.
- `--no-cache` executes every step again; a repeated identical result reuses the
  immutable layer, while differing external output fails cleanly as a conflict
  without overwriting immutable state.
- Built images inherit `ENV`, `WORKDIR`, `USER`, `SHELL`, `LABEL`,
  `MAINTAINER`, `ENTRYPOINT`/`CMD`; `hp run` applies the full Docker
  composition matrix including runtime argument override, shell-form
  `ENTRYPOINT` ignoring `CMD`/args, child `CMD` reset and missing-command error.
- Tags alias digest/layer chains without copying; removing one tag leaves the
  other tag, layers and any referencing jail usable; removing the last
  reference refuses while a jail or dependent image uses it and removes
  unreachable layers when safe. `history` works without root.

### 🚦 4. Verify error and deferred-syntax policy

- Malformed syntax, unknown instructions, invalid modifiers/JSON, missing
  `FROM`, bad archive entries and duplicate/bad flags fail with line/reason and
  no state/host residue.
- `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` in a build file warn with line,
  directive and Phase 3, are skipped, and produce a final summary warning; the
  build exits 0 and the image may differ from Docker.
- `ARG`, `ONBUILD`, heredocs, multiple `FROM`/multi-stage/`COPY --from`,
  `RUN --mount`/`--network`, `COPY --link`, remote/Git `ADD`, `xz`/`zstd`,
  `ADD --unpack`, wildcard/JSON forms, instruction substitution, unknown
  modifiers and `# escape=` fail before mutation naming Phase 6.
- BSD mode rejects absolute/`..` sources, root-escaping paths and implicit
  tar UID/GID, strips implicit setuid/setgid with a warning while honouring
  explicit special bits via `--chmod` with a warning, and enforces stricter
  archive bounds; strict Docker mode follows Docker semantics.
- Build FAIL injection: malformed/unsafe archive, copy failure, unknown
  `USER`/`--chown`, `RUN` non-zero/network failure/interrupt, busy ZFS or
  disk-full style failures clean working clone, jail, config, address and
  temporary resolver data, leave no image/tag, and retain completed layers.

### 🔁 5. Failure injection, crash and teardown

- Inject failures at working-clone create/apply/snapshot/rename/publish/build
  jail start and resolver injection; confirm next reconciling command reports or
  cleans stale `builds.json` resources and preserves completed layers.
- Stop/remove built-image jails, verify `ps` never showed ephemeral build jails,
  confirm no `hp-test` datasets, md devices, loopback aliases, pf anchors/rules,
  build configs, state, temporary resolver files or installed test binaries
  remain, while production host jails/SSH remain untouched.

## 🧪 Phase 2 Exit Checklist (amd64 and arm64)

Run the identical checklist on clean FreeBSD 14.5 `amd64` and `arm64`
environments (native or emulated, recording environment, hypervisor/emulator,
patch level and architecture; the Phase 2 exit report records clean QEMU TCG
amd64 and QEMU WHPX arm64 guests, and the HP-081 local QEMU runner provides the
reproducible arm64 fallback). On each environment make two independent clean
passes: the automated E2E suite (`make build` and `HP_E2E=1 scripts/e2e.sh`)
from a clean host, then the scripted `scripts/phase-exit.sh prepare`, `run`,
reboot, `resume` and `clean` cycle from a clean or freshly reset host.
Commands, outputs, exit codes, results and expected architecture-specific
differences (`uname -m`, base archive checksum/digest, package paths) are
recorded side by side in the Phase 2 exit report; the phase-exit transcripts
capture architecture and `freebsd-version -kru`, and record branch and commit
when the checkout includes Git metadata.

- [x] Clean host prepared only by `host-setup` (confirmation/`--dry-run`/`-y`,
      idempotence, backups/rollback path, unrelated pf lines preserved, SSH
      intact); no manual `pf`/`devfs` edits.
- [x] `pull freebsd:14.5-RELEASE` verifies the architecture-specific base archive
      checksum/digest and extracts the base image on that architecture.
- [x] `init`, discovery precedence/case variants, strict Docker/BSD modes and
      explicit mode-flag overrides; selected path/mode reported.
- [x] Build with supported directives/modifiers, `LABEL`/`MAINTAINER`, full
      `ENTRYPOINT`/`CMD` matrix, cache hit/invalidation, excluded-file stability,
      `--no-cache`, network-dependent `RUN` on cache miss, deferred warnings and
      Phase 6 failures, failure cleanup and completed-layer reuse. Confirm the
      E2E suite injects and cleans up working-clone/apply/snapshot/rename/
      publish failures, build-jail start/resolver/network failures, host-setup
      validation/rollback and interrupted-build recovery.
- [x] `tag`, `history`, `images`, `rmi` alias/shared-layer/reference rules;
      built image run/ps/exec/stop/rm and port publishing; no build jails in
      `ps`; no ENV/host-resolver leakage in layers/output/state.
- [x] Clean teardown leaves no datasets/snapshots/clones, loopback aliases,
      anchors/rules, devfs blocks, build configs/state, binaries or temp files;
      production host state and SSH remain intact.
- [x] Architecture-independent semantics, metadata, permissions, output
      schemas, exit statuses and error behaviour match; expected
      architecture-specific differences are documented. Emulation is functional
      parity only; any unverified required item blocks phase closure and the
      parity claim.

## 📋 Phase 2 Exit Report

Recorded on 18 December 2026 by running the complete checklist twice from clean
FreeBSD guests: first the E2E suite and then the scripted `phase-exit` cycle on
each architecture. Evidence is tracked in
[#178](https://github.com/geo-gaussian/harry-potter/issues/178), with the
failure-injection scenarios from
[#201](https://github.com/geo-gaussian/harry-potter/issues/201) and merged pull
request [#284](https://github.com/geo-gaussian/harry-potter/pull/284); no
expiring workflow artefacts are linked. Runtime code was commit `20a0ab3`; the
arm64 phase-exit pass used scripts at `1154301` and the amd64 pass used scripts
at `4817064`, whose only later difference is the amd64 `vmm` host-check fix.
The CLI and E2E test binaries reported Version and Git commit `20a0ab3`
(`freebsd/amd64` and `freebsd/arm64` respectively).

| Environment item | amd64 | arm64 |
| :--- | :--- | :--- |
| Architecture and release | `amd64`, `14.5-RELEASE` | `arm64`, `14.5-RELEASE` |
| `uname -K -U -m` | `amd64 1405000 1405000` | `arm64 1405000 1405000` |
| Guest root and boot environments | ZFS `zroot/ROOT/default`; `default` active and `rollback-14.5` retained | ZFS `zroot/ROOT/default`; `default` active and `rollback-14.5` retained |
| Official ZFS cloud image | `FreeBSD-14.5-RELEASE-amd64-BASIC-CLOUDINIT-zfs.qcow2`; image SHA256 `ec328f09a67548e2e9b7cd00fe0cfd7e7aca80daa325562094b0d62716ac4302`; archive SHA256 `126138a9e3b68641579b9f05105c1fdd9dc2e0eb2b5a02737908f629888fe8e7` | `FreeBSD-14.5-RELEASE-arm64-aarch64-BASIC-CLOUDINIT-zfs.qcow2`; image SHA256 `57f62213800d0f5b2b7eebb8393426a49a571f55085ade1287567dba2a46b355`; archive SHA256 `f660e3c3cf92483da37a4f8e176315e87f277c9da50439247dfb0f0835156dcc` |
| Emulator | QEMU 11.1.0 `qemu-system-x86_64`, TCG multi-thread, `q35`, `-cpu max`, 8 vCPU, 4 GiB | QEMU 11.1.0 `qemu-system-aarch64`, WHPX `virt,highmem=on,accel=whpx`, `-cpu host`, 4 vCPU, 4 GiB, edk2 UEFI |
| Network | `vtnet0`, QEMU user-mode networking, host forward `127.0.0.1:18080 -> :8080` | `vtnet0`, QEMU user-mode networking, host forward `127.0.0.1:18090 -> :8080` |
| Host baseline and tooling | `pf_enable=YES`, `/etc/pf.conf` `pass all`, CA bundle at `/etc/ssl/cert.pem`; no git package in the guest | `pf_enable=YES`, `/etc/pf.conf` `pass all`, CA bundle at `/etc/ssl/cert.pem`; git 2.56.1 |
| Host checker result | `PASS: all automated checks passed, 1 warning(s)`; `vmm` loaded, `bhyve` present, `hw.vmm.maxcpu: 8`, `vm-bhyve` optional warning | `PASS: all automated checks passed, 0 warning(s)`; `INFO bhyve is not checked on arm64; bhyve guests require an amd64 host` |

### 🧪 Commands and results

| Check | amd64 | arm64 |
| :--- | :--- | :--- |
| E2E command (`HP_E2E_CLI=/root/harry-potter/bin/harry-potter HP_E2E_BINARY=/tmp/e2e.test HP_E2E_ATTEMPTS=1 scripts/e2e.sh`) | `HP_E2E_TIMEOUT=60m`; exit `0`, attempt 1 passed, `10:41:04Z`–`11:09:32Z` | `HP_E2E_TIMEOUT=25m`; exit `0`, attempt 1 passed, `10:08:18Z`–`10:16:56Z` |
| Phase-exit `prepare` | exit `0`; created `/root/.harry-potter/test-host.yaml` with `external_interface: vtnet0`; transcript reported branch/commit as unknown because the guest had no git binary | exit `0`; branch `hp-087/phase2-arm64-exit`, commit `1154301bc9bceb3624ea22c3d0417b109be9beb5`, architecture `arm64`, release `14.5-RELEASE` |
| Phase-exit `run` | exit `0`; host checker, host-setup, pull, Phase 2 builds, lifecycle, published port, out-of-band removal and reboot preparation passed; second-host fetch through QEMU host forward `http://127.0.0.1:18080/` returned `ok` | exit `0`; the same checks passed; second-host fetch through QEMU host forward `http://127.0.0.1:18090/` returned `ok` |
| Reboot | `shutdown -r now`; SSH returned and the guest rebooted | `shutdown -r now`; the QEMU WHPX reset path stalled, so the same guest disk image was cold-restarted and SSH returned |
| Phase-exit `resume` | exit `0`; `lo1` persisted, the md pool was reimported, `reboot-demo` was reported `stopped` and removed, the base image was removed, per-jail sub-anchors were absent and all state lists were empty | exit `0`; `lo1` persisted, md0 was reattached and `hp-test` reimported, `reboot-demo` was reported `stopped` and removed, the base image was removed, no jails or images remained and `jails.json`/`ports.json`/`images.json` were empty with `builds.json` null |
| Phase-exit `clean` | exit `0`; restored `/etc/pf.conf`, removed the managed devfs ruleset and test pool, removed the test configuration and passed clean-host verification | exit `0`; the same teardown restored `/etc/pf.conf`, removed the managed devfs ruleset and test pool, removed the test configuration and passed clean-host verification |

Both phase-exit cycles used `HP_EXIT_SKIP_BUILD=1` and the prebuilt commit
binaries; their transcripts are retained under `artefacts/phase-exit/` and
both runs used `HP_EXIT_ROLLBACK_BE=rollback-14.5`.

### 🧱 Host setup, image and checker

- On both architectures `host-setup --dry-run -y` listed the missing
  `hp-test/azkaban/{potions,jails,layers,build}` datasets, data directory,
  `lo1` interface, `/etc/pf.conf` managed block and `/etc/devfs.rules` ruleset
  and created nothing. The first `host-setup -y` made those changes and kept
  `.pre-harry-potter` backups; the second reported every check initialised and
  emitted no `change:` lines.
- `pull freebsd:14.5-RELEASE` downloaded the architecture-specific archive and
  printed the identity and dataset below; both images were `@base` snapshotted,
  carried `harry-potter:identity`, `harry-potter:encoding=1`, were listed by
  `hp images`, and repeated pulls printed the same output without changing
  `images.json`:

  | Result | amd64 | arm64 |
  | :--- | :--- | :--- |
  | Archive URL | `https://download.freebsd.org/releases/amd64/amd64/14.5-RELEASE/base.txz` | `https://download.freebsd.org/releases/arm64/aarch64/14.5-RELEASE/base.txz` |
  | Identity | `freebsd:14.5-RELEASE@sha256:d16b68fe0e9e` | `freebsd:14.5-RELEASE@sha256:4b7a61ed4ddb` |
  | Image dataset | `hp-test/azkaban/potions/freebsd_3A14.5-RELEASE_40sha256_3Ad16b68fe0e9e` | `hp-test/azkaban/potions/freebsd_3A14.5-RELEASE_40sha256_3A4b7a61ed4ddb` |
  | Listed image size | `154.7MB` | `145.7MB` |

- `scripts/check-test-host.sh` passed on both guests: three `14.5-RELEASE`
  probes, two boot environments with `rollback-14.5`, md-backed `hp-test` and
  `hp-test/azkaban`, active `harry-potter` and `rdr-anchor` pf entries, the
  devfs ruleset, sshd and the test configuration. On amd64 the `vmm` module,
  `bhyve` binary and `hw.vmm.maxcpu: 8` passed with the optional `vm-bhyve`
  warning; on arm64 the checker reported that bhyve is not checked on arm64.
  The checker now uses `kldstat -q -n vmm` to recognise the `vmm.ko` file and
  skips the amd64-only bhyve check on arm64.

### 🧪 Build, cache, failure and lifecycle results

- `init` wrote the starter `Jailfile`, refused an overwrite and replaced it
  with `--force` on both guests. Discovery selected `Jailfile` (BSD mode),
  explicit `custom.docker` (Docker mode) and `--strict-docker-mode` selected
  Docker mode; the conflicting mode flags failed before mutation on both.
- The context build reused identical layers on repeated and excluded-file
  builds, changed identity when `files/a.txt` changed, and `--no-cache` rebuilt
  with the same identity on both. `history` showed the same ordered instruction
  chain and `<redacted>` ENV on both, contained no secret value, and the run
  printed `1:1:/opt/app:/opt/app:yes`. Deferred `VOLUME`/`STOPSIGNAL`/
  `HEALTHCHECK` emitted the same line-numbered Phase 3 warnings and summary on
  both; `ARG` failed as Phase 6 and a failing network `RUN` failed with
  `Connection refused` and status 1, leaving no image or build residue.
- The local HTTP probe build succeeded on a cache miss and its repeat was a
  cache hit with the probe stopped; host `/etc/resolv.conf` was unchanged
  and no ENV or resolver value entered the layers or state. The built web image
  published `8081->80/tcp`, returned `ok` from the host, ran `exec`, refused
  the port after `stop`, and left no jail, tag, working dataset or layer after
  `rm`/`rmi`.
- The E2E suite ran all Phase 1 and Phase 2 tests, including the new failure
  injection at working-clone/apply/snapshot/rename/publish, build-jail
  start/resolver/network, host-setup validation/rollback and interrupted-build
  recovery. The E2E runs passed all tests on both guests; the expected
  architecture-specific layer/image digests differ because the pulled base
  image digest is the parent input, while repeated builds and cache reuse are
  deterministic on each architecture:

  | Built image | amd64 digest prefix | arm64 digest prefix |
  | :--- | :--- | :--- |
  | `phase2-exit:selection` | `sha256:fe3312f7d3a0` | `sha256:c094470ff11b` |
  | `phase2-exit:app` | `sha256:d18b2699ecaf` | `sha256:06443616fbff` |
  | `phase2-exit:app-v2` | `sha256:35a5c99086f4` | `sha256:cba01cab8ded` |
  | `phase2-exit:network` | `sha256:4dacfc18fabd` | `sha256:c41b99680eb3` |
  | `phase2-exit:web` | `sha256:8ccd92ce7d44` | `sha256:6114579a6fcc` |

- The phase-exit lifecycle checks matched on both: `demo` ran with exit code 7,
  `oneshot` was `exited (3)`, interactive input echoed `hello` and exited 5,
  `--runtime rc` started cron and reported it running, `rm` refused a running
  jail, `exec` failed on a stopped jail, a second `rm` reported not found, and
  the clone dataset and `lo1` address disappeared. Published `web` showed
  `rdr pass on vtnet0 ... port = 8080 -> 10.0.0.2 port 80` and the `lo0` rule,
  left the main `pfctl -sr`/`-sn` rulesets unchanged, and removed the per-jail
  sub-anchor on `stop`. Out-of-band `jail -r oob` was reported `stopped` and
  removed with its dataset.
- After reboot both guests retained the `lo1` block from `/etc/rc.conf.d/netif`,
  reattached the md-backed pool from `/tmp/harry-potter-test.img`, reported
  `reboot-demo` `stopped`, removed it and the base image, and left no jails,
  images, per-jail anchors or state records. `clean` restored the pf backup,
  removed the managed devfs block and test pool, removed the test configuration,
  confirmed SSH and printed `clean host verification passed` with no
  `harry-potter` entries in `/etc/pf.conf`, live pf rules, devfs, `lo1` or the
  tested state directories.

### 🧭 Architecture comparison

- **Matched:** command semantics, selected paths/modes, warning and error text,
  exit statuses, image metadata and owner/mode/archive assertions, cache-hit
  and invalidation behaviour, `history` instruction order and redaction,
  lifecycle output and zero-residue teardown.
- **Expected differences:** `uname -m` (`amd64` versus `arm64`), base archive
  checksum/digest and therefore pulled identity/digest, layer and image hashes
  seeded by that base digest, image size (`154.7MB` versus `145.7MB`), and
  emulator/patch-level timing. The amd64 guest ran under QEMU TCG software
  emulation; the arm64 guest ran under native QEMU WHPX virtualization. The
  amd64 guest did not include the optional git package, so its transcript
  branch/commit fields are `unknown`; the source checkout and binaries are
  recorded above. The emulated second-host checks used QEMU user-mode host
  forwarding, while the pinned amd64 hardware Phase 1 report remains the
  real-NIC/LAN hardware run. Emulation is functional parity evidence only.

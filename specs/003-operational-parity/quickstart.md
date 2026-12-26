# 🚀 Quickstart: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md) | **Contracts**: [contracts/](./contracts/)

## 🎯 Purpose

Runnable validation scenarios proving Phase 3 on an isolated FreeBSD 14.5
host or guest (`amd64` and `arm64`). Run as root on a disposable test
environment; never run these commands on a production host. Local unit checks
can run on a development host with Go 1.27.4.

Use the dedicated test-pool and phase-exit safety procedures in
[docs/test-host.md](../../docs/test-host.md) before running the full flow.

## 🧰 Prerequisites

- FreeBSD `14.5-RELEASE` with ZFS, `pf(4)`, `rctl(8)`, `cpuset(1)` and a
  console or SSH session that survives a `pf` reload.
- A clean `hp-test` pool, test data directory and test configuration as
  described in [docs/test-host.md](../../docs/test-host.md), or a freshly reset
  disposable QEMU guest.
- The repository checked out and `make build` completed so `harry` is
  available on `PATH` (or invoke `bin/harry` explicitly).
- Network access to the official FreeBSD release mirror for the base-image
  pull; no registry or daemon is required.

## 🧪 Local Checks

```sh
make check-spelling check-docs check-yaml-ext check-docker-compat
make check-file-length check-inline-programs check-pr-size
make vet check-windows coverage-gate
make docs
```

CI runs the FreeBSD cross-builds and the full E2E suite in
`vmactions/freebsd-vm`; arm64 validation uses the documented native or
emulated clean guest. `make docs` should leave `docs/cli-reference.md`
unchanged.

## 👣 Validation Flow

### 🛠️ 1. Prepare and inspect the host

```sh
harry host-setup -y
harry system info --format json
harry system df
harry system events --since 1m
harry version
```

Verify `system info` reports explicit host, ZFS, jail, `pf` and limit
capabilities, `system df` reports images, jails and volumes with any
unavailable section named explicitly, `system events` returns ordered records,
and no daemon or background scheduler is running.

### 🏗️ 2. Build with live feedback and output modes

Copy a build context and exercise cache miss, cache hit, forced rebuild,
warnings, quiet output and each progress mode:

```sh
ctx=/tmp/hp-phase3-build
rm -rf "$ctx"
cp -R e2e/testdata/phase2/context "$ctx"
harry build --progress plain -t phase3-demo:latest "$ctx"
harry build --progress plain -t phase3-demo:latest "$ctx"
harry build --no-cache --progress plain -t phase3-demo:latest "$ctx"
harry build --quiet --progress rawjson -t phase3-demo:quiet "$ctx"
harry build --progress rawjson -t phase3-demo:json "$ctx"
harry build --progress bogus -t phase3-demo:bad "$ctx" || echo "invalid progress rejected"
printf 'changed\n' > "$ctx/payload/app.conf"
harry build --progress plain -t phase3-demo:v2 "$ctx"
```

Verify `plain` output has no ANSI styling and shows plan, cache decision,
step completion and the final `built <identity>` line in order; the repeated
build reports cache hits; `--no-cache` reports rebuilds; `--quiet` suppresses
progress and warnings and prints only the built identity line, taking
precedence over `--progress rawjson`; `rawjson` emits one independently
parseable JSON object per line for `plan`, `cache`, `step`, `warning` and
`result` with no human text on stdout; invalid progress fails non-zero before
any image, layer, event or ZFS mutation; and `ENV` values never appear in
progress output.

### 🔁 3. Lifecycle control

```sh
printf 'phase3-copy\n' > /tmp/hp-phase3-hostfile
harry create --name phase3-demo phase3-demo:latest /bin/sh -c 'sleep 30'
harry ps -a
harry start phase3-demo
harry pause phase3-demo
harry unpause phase3-demo
harry rename phase3-demo phase3-renamed
harry cp /tmp/hp-phase3-hostfile phase3-renamed:/tmp/hostfile
harry top phase3-renamed
harry kill -s TERM phase3-renamed
harry wait phase3-renamed
harry rm phase3-renamed
```

Verify the created jail is stopped until `start`, each operation reports its
state, `ps -a` reflects transitions, the copied file exists in the jail,
`top` lists only jail processes, `wait` prints the recorded exit code and
removal leaves no clone, config, address, rule or state residue. Prune
stopped jails separately with `harry jail prune -f` and verify running jails
remain untouched.

### 👁️ 4. Observability and structured output

```sh
harry run -d --name phase3-logs phase3-demo:latest /bin/sh -c \
  'echo out; echo err >&2; sleep 30'
harry logs --tail 20 --timestamps --details phase3-logs
harry logs -f phase3-logs
harry stats --no-stream --format json
harry ps --format json
harry images --format json
harry inspect --format '{{.name}}' phase3-logs
harry system events --since 1m --format json
harry stop phase3-logs
harry rm phase3-logs
```

Verify logs preserve ordering and return only captured output, follow mode
ends on removal or keyboard interrupt, `stats` reports unavailable host
metrics explicitly instead of inventing values, invalid formats fail before
mutation, `inspect` and listing commands produce stable JSON/template fields
with `ENV` values redacted, and stopping/removing the jail leaves no log,
process or state residue. Missing jails and malformed time bounds or formats
must fail with explicit errors.

### 💾 5. Volumes, mounts and runtime directives

```sh
harry volume create phase3-data
harry volume inspect phase3-data --format json
harry volume ls --format json
harry run -d --name phase3-vol -v phase3-data:/var/lib/app phase3-demo:latest \
  /bin/sh -c 'echo persisted > /var/lib/app/note; sleep 30'
harry inspect --format json phase3-vol
harry cp phase3-vol:/var/lib/app/note /tmp/hp-phase3-note
harry stop phase3-vol
harry rm phase3-vol
harry volume rm phase3-data
harry volume prune --all --force
```

Verify the named volume persists after the jail is removed, `volume inspect`
shows reference and mountpoint metadata, `-v name:path:ro` mounts read-only,
unsupported propagation modes and host-ownership requests are rejected before
mutation, host bind paths keep their permissions, and in-use volumes are
protected from `rm` and `prune` until all jails, including `--volumes-from`
references, are gone. Build and inspect the runtime-directive fixtures:

```sh
harry build -t phase3-directives:parent e2e/testdata/directives/parent
harry image inspect --format json phase3-directives:parent
```

Verify `VOLUME` paths create anonymous volumes when uncovered, `STOP_SIGNAL`
is preserved, `HEALTHCHECK` is report-only with no probe process, and
`HEALTHCHECK NONE` clears inherited metadata in the `cleared` fixture.

### ⚖️ 6. Resource limits and updates

```sh
harry run -d --name phase3-limits --cpus 1 --memory 256m --pids-limit 64 \
  phase3-demo:latest /bin/sh -c 'sleep 30'
harry inspect --format json phase3-limits
harry ps --format json
harry update --memory 512m --restart on-failure:3 phase3-limits
harry update --memory 0 phase3-limits || echo "invalid limit rejected"
harry stop phase3-limits
harry rm phase3-limits
```

Verify requested and applied limits are reported, valid updates take effect
per jail, invalid or unsupported values fail before mutation and preserve the
previous state, and removal clears the jail's limits. `--cpuset-cpus` works
without an additional host tunable; memory, CPU and process-count limits
require `kern.racct.enable=1` (set it in `/boot/loader.conf` and reboot for a
full clean-host exit run). When RACCT is disabled those limits fail explicitly
as unsupported rather than being silently ignored.

### 🧱 7. Jail-to-image transfer and cleanup

```sh
harry create --name phase3-source phase3-demo:latest /bin/sh -c 'sleep 30'
harry start phase3-source
harry exec phase3-source /bin/sh -c 'echo added > /tmp/added'
harry stop phase3-source
harry diff phase3-source
harry commit -a "Phase 3" -m "snapshot" phase3-source phase3-snapshot:latest
harry run -i --name phase3-from-image phase3-snapshot:latest \
  /bin/sh -c 'cat /tmp/added'
harry rm phase3-from-image
harry export -o /tmp/hp-phase3-source.tar phase3-source
harry import /tmp/hp-phase3-source.tar phase3-imported:latest
harry history phase3-imported:latest
harry inspect --format json phase3-imported:latest
harry rm phase3-source
harry rmi phase3-snapshot:latest phase3-imported:latest
```

Verify `diff` reports added, changed and deleted entries without mutating the
jail; `commit` creates a deterministic layer and inherited metadata;
`export` excludes mounts and virtual filesystems; `import` rejects unsafe
paths, escaping symlinks, special files and malformed or empty archives
without publishing tags; and history and inspection redact `ENV` values.
Runtime directives and image metadata round-trip through commit, history and
inspection.

### 🧹 8. Pruning and exit evidence

```sh
harry ps -a
harry images
harry volume ls
harry jail prune -f
harry image prune --force
harry system prune --volumes --force
harry volume prune --all --force
harry system events --since 1h --format json
```

Verify prune commands remove only eligible unused resources, protect running
jails and in-use volumes, report reclaimed and failed items and leave state,
events, datasets and `pf` anchors consistent. Confirm no `hp-build-*` or test
jails remain and that `zfs list` shows no orphaned test datasets.

## 🧪 Phase 3 Exit Checklist

Run two independent passes on each architecture, each starting from a clean
FreeBSD 14.5 host or freshly reset disposable guest:

1. **Automated E2E pass**: build the CLI and run the full harness:

   ```sh
   make build
   HP_E2E=1 HP_E2E_ATTEMPTS=1 HP_E2E_TIMEOUT=20m scripts/e2e.sh
   ```

   Confirm every Phase 1–3 scenario, failure injection, residue assertion and
   teardown verification passes, with no `hp-test-e2e-*` pool, test anchor,
   jail, loopback alias or md device left behind.
2. **Scripted phase-exit pass**: from a clean guest, prepare the test
   configuration and run the host, Phase 1, Phase 2 and Phase 3 checks:

   ```sh
   scripts/phase-exit.sh prepare
   HP_EXIT_ROLLBACK_BE=rollback-14.5 scripts/phase-exit.sh run
   # after the reboot instruction:
   HP_EXIT_ROLLBACK_BE=rollback-14.5 scripts/phase-exit.sh resume
   scripts/phase-exit.sh clean
   ```

   `run` exercises host setup, image pull, the Phase 2 build matrix, the
   Phase 3 build-output, lifecycle, observability, volume/mount,
   jail-to-image, runtime-directive and pruning scenarios, lifecycle checks,
   published ports and out-of-band removal. `resume` verifies reconciliation
   after reboot, and `clean` restores the host and verifies no residue. When a
   prebuilt CLI is supplied on a guest without Go or git, add
   `HP_EXIT_SKIP_BUILD=1` and place the binary at `bin/harry` or set
   `HP_EXIT_CLI`; record the commit used to build it in the exit report.

The clean baseline for both architectures has FreeBSD `14.5-RELEASE`, ZFS root
with a retained `rollback-14.5` boot environment, `pf_enable=YES` with
`/etc/pf.conf` set to `pass all`, `kern.racct.enable=1`, and no harry state,
pools, interfaces or managed blocks. On an isolated QEMU guest, use
`HP_EXIT_LAN_CONFIRMED=1` after confirming the host-forwarded published port
from the host when a second LAN host is unavailable, and record that emulation
as functional parity evidence rather than hardware/LAN proof.

## 📋 Phase 3 Exit Report

Recorded on 26 December 2026 by running the complete Phase 3 checklist twice
from freshly reset clean FreeBSD `14.5-RELEASE` cloud guests for `amd64` and
`arm64`: first the automated E2E suite, then the scripted `phase-exit` cycle.
Evidence is tracked in
[#372](https://github.com/geo-gaussian/harry/issues/372) and merged pull
request [#523](https://github.com/geo-gaussian/harry/pull/523) (`0ee9cb2`); no
expiring workflow run, job or artefact link is used. Runtime, E2E and phase-exit scripts were
commit `6ace341`; the prebuilt CLI reported `Version: v0.1.0`, Go 1.27.4 and
`Git commit: 6ace341` on both architectures. The guests had no git binary, so
transcript branch and commit fields are `unknown`; the supplied commit is
recorded here.

| Environment item | amd64 | arm64 |
| :--- | :--- | :--- |
| Architecture and release | `amd64`, `14.5-RELEASE` | `arm64`, `14.5-RELEASE` |
| `uname -K -U -m` | `amd64 1405000 1405000` | `arm64 1405000 1405000` |
| Guest root and boot environments | ZFS `zroot/ROOT/default`; `default` active and `rollback-14.5` retained | ZFS `zroot/ROOT/default`; `default` active and `rollback-14.5` retained |
| Official ZFS cloud image | `FreeBSD-14.5-RELEASE-amd64-BASIC-CLOUDINIT-zfs.qcow2`; image SHA256 `ec328f09a67548e2e9b7cd00fe0cfd7e7aca80daa325562094b0d62716ac4302`; archive SHA256 `126138a9e3b68641579b9f05105c1fdd9dc2e0eb2b5a02737908f629888fe8e7` | `FreeBSD-14.5-RELEASE-arm64-aarch64-BASIC-CLOUDINIT-zfs.qcow2`; image SHA256 `57f62213800d0f5b2b7eebb8393426a49a571f55085ade1287567dba2a46b355`; archive SHA256 `f660e3c3cf92483da37a4f8e176315e87f277c9da50439247dfb0f0835156dcc` |
| Emulator | QEMU 11.1.4 `qemu-system-x86_64`, TCG multi-thread, `q35`, `-cpu max`, 4 vCPU, 4 GiB, edk2 UEFI | QEMU 11.1.4 `qemu-system-aarch64`, `virt,accel=hvf`, `-cpu host`, 4 vCPU, 4 GiB, edk2 UEFI |
| Network | `vtnet0`, QEMU user-mode networking, SSH host forward `127.0.0.1:50032 -> :22` | `vtnet0`, QEMU user-mode networking, SSH host forward `127.0.0.1:50031 -> :22` |
| Host baseline and tooling | ZFS root, `pf_enable=YES`, `/etc/pf.conf` `pass all`, `kern.racct.enable=1`; the phase-exit baseline also loads `vmm_load=YES`; no git or Go in either guest | ZFS root, `pf_enable=YES`, `/etc/pf.conf` `pass all`, `kern.racct.enable=1`; no git or Go in the guest |
| Host checker result | `PASS: all automated checks passed, 1 warning(s)`; `vmm` loaded, `bhyve` present, `hw.vmm.maxcpu: 4`, optional `vm-bhyve` warning | `PASS: all automated checks passed, 0 warning(s)`; bhyve is not checked on arm64 |

### 🧪 Commands and results

| Check | amd64 | arm64 |
| :--- | :--- | :--- |
| E2E command (`HP_E2E_ATTEMPTS=1 HP_E2E_CLI=/root/harry/bin/harry HP_E2E_BINARY=/root/harry/bin/e2e.test scripts/e2e.sh`) | `HP_E2E_TIMEOUT=30m`; exit `0`, attempt 1 passed in `1335s`; 30 tests passed | `HP_E2E_TIMEOUT=20m`; exit `0`, attempt 1 passed in `894s`; 30 tests passed |
| Phase-exit `prepare` | exit `0`; created `/root/.harry/test-host.yaml` with `external_interface: vtnet0`; transcript recorded `amd64` and three `14.5-RELEASE` versions | exit `0`; created the same configuration with `arm64` and three `14.5-RELEASE` versions |
| Phase-exit `run` | exit `0`; host checker, host-setup, pull, Phase 2 builds, all Phase 3 scenarios, lifecycle, published port, out-of-band removal and reboot preparation passed (`15:02:38Z`–`15:12:09Z`) | exit `0`; the same checks passed (`14:53:06Z`–`14:58:21Z`) |
| Reboot | `shutdown -r now`; SSH returned after `24s` | `shutdown -r now`; SSH returned after `15s` |
| Phase-exit `resume` | exit `0`; `lo1` persisted, the md pool was reimported, `reboot-demo` was reported `stopped` and removed, the base image was removed and jails, images, per-jail anchors and volumes were absent | exit `0`; the same reconciliation passed |
| Phase-exit `clean` | exit `0`; restored `/etc/pf.conf`, removed the managed devfs ruleset, test pool, configuration and state and printed `clean host verification passed` | exit `0`; the same teardown and verification passed |

Both phase-exit cycles used `HP_EXIT_SKIP_BUILD=1`,
`HP_EXIT_ROLLBACK_BE=rollback-14.5` and `HP_EXIT_LAN_CONFIRMED=1` with the
prebuilt commit binaries; transcripts are retained under the guests'
`artefacts/phase-exit/`.

### 🧱 Host setup, image and checker

- On both architectures `host-setup --dry-run -y` listed the missing
  `hp-test/harry/{images,jails,layers,build}` datasets, data directory,
  `lo1`, `/etc/pf.conf` managed block and `/etc/devfs.rules` ruleset and
  created nothing. The first `host-setup -y` made the changes and retained
  backups; the second reported every check initialised and emitted no
  `change:` lines.
- `pull freebsd:14.5-RELEASE` printed the architecture-specific identity and
  dataset, retained a `@base` snapshot and encoded image metadata, and listed
  the image with `images`; a repeated pull printed the same output without
  changing `images.json`. The base identities were
  `freebsd:14.5-RELEASE@sha256:d16b68fe0e9e` on amd64 and
  `freebsd:14.5-RELEASE@sha256:4b7a61ed4ddb` on arm64.
- The host checker passed on both: three `14.5-RELEASE` probes, two boot
  environments with `rollback-14.5`, md-backed `hp-test` and `hp-test/harry`,
  active `harry` and `rdr-anchor` pf entries, the devfs ruleset, sshd and the
  test configuration. On amd64 it reported the loaded `vmm` module, `bhyve`,
  `hw.vmm.maxcpu: 4` and the optional `vm-bhyve` warning; arm64 reported that
  bhyve is not checked on arm64.

### 🧭 Build, lifecycle and observability results

- Phase 3 build output on both architectures rendered plain cache miss, cache
  hit and `--no-cache` rebuild lines with the same final identity, emitted the
  BSD-mode setuid/setgid warning, redacted `ENV`, and kept ANSI styling out of
  captured output. `--quiet --progress rawjson` printed only the built
  identity; `--progress rawjson` produced newline-delimited plan, cache, step,
  warning and result objects with redaction; `auto` and `tty` fell back to
  plain output without a terminal; and `--progress bogus` failed before image
  mutation.
- Lifecycle commands matched: `create` with `--cpuset-cpus 0 --memory 128m`
  reported stopped requested resources, `start` applied the limits,
  `pause`/`unpause`, `rename`, `cp`, `top`, `ps --format json` and
  `inspect --format json` exposed the running state, `update` changed limits
  to `cpuset_cpus=all`, `memory=192m` and restart policy `on-failure:3`,
  invalid `--memory 0` failed without mutating state, and `restart`, `stop`,
  `rm`, `wait`, `kill` and `jail prune` cleaned jails, clones, addresses and
  datasets. Both hosts had `kern.racct.enable=1`, so memory limits were
  exercised as well as `cpuset`.
- Observability matched: `logs --tail 10 --timestamps --details` included
  stdout and stderr with timestamps; `stats --no-stream --format json`
  reported live CPU, memory and process data; `system df --verbose` reported
  images, jails, layers and volumes; `system info --format json` reported the
  host release, architecture and runtime `direct CLI (no daemon)`; and
  `system events --since 1m --format json` contained the observed jail id.
  Stopping and removing the jail left no state residue.

### 🧱 Volumes, directives, transfer and pruning results

- Named volume create and JSON inspection, anonymous image volumes, read-only
  bind mounts (a write failed and no host file appeared), in-use `volume rm`
  protection, `--volumes-from` inheritance with `origin=volumes-from`,
  `volume prune --all --force` and `rm -v` cleanup matched on both hosts.
  Building `e2e/testdata/directives/parent` produced no deferred warnings and
  inspection exposed `stop_signal=SIGQUIT`, volumes `/data` and
  `/var/lib/app`, and `HEALTHCHECK` metadata.
- Jail-to-image transfer matched: `diff` reported added and changed paths,
  `commit` created a deterministic layer with the commit message in `history`,
  running the committed image read `/root/phase3-added.txt`, `export -o`
  wrote an archive, `import` created a new tagged image whose `history` and
  run also read the file, and removing the source jail removed its dataset.
- Pruning matched: `image prune --all --force --filter label=role=output`
  removed the labelled Phase 3 output images and reported reclaimed space,
  `system prune --force --volumes` removed the stopped `phase3-system-prune`
  jail and reported reclaimed space, `volume prune --all --force` removed
  leftover volumes, and `rmi` removed `phase3-exit:directives`,
  `phase3-exit:committed` and `phase3-exit:imported`. Only the pulled base
  image remained, `ps -a` was empty, build and layer datasets had no children
  and `lo1` retained only `10.0.0.1`.
- The published port flow verified the per-jail `pf` translation and filter
  anchors, `8080->80/tcp` reporting, a successful fetch from the guest
  loopback path and refusal after `stop`, with the main rulesets unchanged.
  Out-of-band `jail -r` was reported `stopped` and removed with its dataset.

### 🧾 Image identities and architecture comparison

Within each architecture, plain, cache-hit, rebuild, quiet, JSON, `auto` and
`tty` builds resolved to one identity; the committed image digest was stable
across the repeated run. Digests differ between architectures because the
pulled base image digest is the parent input:

| Image | amd64 digest prefix | arm64 digest prefix |
| :--- | :--- | :--- |
| `phase3-exit:plain` | `sha256:ce12f2f0fb28` | `sha256:7b805fd98bf6` |
| `phase3-exit:directives` | `sha256:f42be3bf1692` | `sha256:6c0fd4dbd7e3` |
| `phase3-exit:committed` | `sha256:50bba363282b` | `sha256:9f0506011978` |
| `phase3-exit:imported` | `sha256:3317c6647fc3` | `sha256:7f35b1d159dc` |

- **Matched:** command semantics, selected paths and policy, output wording,
  redaction, exit statuses, metadata and mount behaviour, cache stability and
  invalidation, lifecycle and limits, observability fields, transfer
  round-trip, pruning protection and zero-residue teardown.
- **Expected differences:** `uname -m` (`amd64` versus `arm64`), base archive
  checksum/digest and therefore pulled identity and layer/image hashes, image
  size (`154.7MB` versus `145.7MB`), CPU model and emulator timing. The amd64
  guest ran under QEMU TCG software emulation; the arm64 guest ran under
  native QEMU HVF virtualisation. The amd64 phase-exit baseline loaded
  `vmm_load=YES` for the host checker, while arm64 reported that bhyve is not
  checked on arm64.
- **Unverified item:** a fetch from a second physical LAN host was not
  performed; both cycles used QEMU user-mode networking with
  `HP_EXIT_LAN_CONFIRMED=1`, so the publication checks are functional parity
  evidence rather than hardware/LAN proof. The Phase 1 hardware report remains
  the real-NIC/LAN evidence.

### 🧹 Checks and audit

- `make coverage-gate` passed with 100% statement coverage in every included
  package; formatting, YAML extension, documentation links, spelling, file
  length, inline program, Docker compatibility, Go vet, Windows cross-build
  and FreeBSD builds passed locally.
- `make check-docker-compat` matched the compatibility table at 53/74 (72%)
  with the README badge, and the documentation audit confirmed the README,
  compatibility table, test-host runbook, CLI reference and this quickstart
  match verified behaviour.
- After #523 merged, `make audit-tickets` and `make audit-phase-exit PHASE=3`
  both passed with 0 open concrete tickets and 0 approved carry-overs, and the
  Phase 3 partition epics
  [#335](https://github.com/geo-gaussian/harry/issues/335) and
  [#295](https://github.com/geo-gaussian/harry/issues/295) close with the
  phase exit.

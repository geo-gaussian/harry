# 🚀 Quickstart and Validation: Phase 1 — MVP Core

**Feature**: `001-mvp-core` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md) |
**CLI contract**: [contracts/cli.md](./contracts/cli.md)

## 🎯 Purpose

A runnable guide that proves Phase 1 works end to end. It lists the
prerequisites, the operator flow, the expected observations and the checks
that must pass before the phase exits. It is not an implementation guide.

## 🧰 Prerequisites

- A FreeBSD `14.5-RELEASE` host on `amd64` or `arm64`, with any `-pN` patch
  level, ZFS and `pf` enabled. The reference host runs `14.5-RELEASE-p5`.
- Root access. The CLI is not installed setuid or setgid.
- No manual `/etc/pf.conf` or `/etc/devfs.rules` edit is required: the
  reviewed Phase 2 `host-setup` amendment lets only `host-setup` own delimited
  managed blocks in those files with backups, validation, rollback and
  confirmation.
- A dedicated test pool or a file-backed pool for E2E, never production
  datasets.
- Outbound HTTPS access to the configured FreeBSD mirror.
- Go 1.27.4, Node.js 24 and pnpm 12.21.0 for the checks, per
  [DEVELOPMENT.md](../../DEVELOPMENT.md).

For an isolated run, use the `vmactions` guest or the
[test-host runbook](../../docs/test-host.md). Do not test privileged or
destructive behaviour on a developer's daily host.

## 🧪 Local Checks

```sh
make check-spelling
make check-fmt
make check-yaml-ext
make vet
make test
make coverage
make build
```

Expected: every command exits `0`, and the coverage gate reports 100% for each
non-excluded package.

## 👣 Operator Flow

Run as root on the pinned host. Use the test configuration and test anchor.

### 🛠️ 1. Prepare the host

```sh
hp host-setup --dry-run -y
hp host-setup -y
hp host-setup -y
```

Without `-y`/`--yes` the command displays the plan and asks for interactive
confirmation; the block passes `-y` for automated runs (including `--dry-run`,
which never writes files).

Expected:

- the dry run lists every intended change and modifies nothing;
- the first real run creates the datasets (including `layers` and `build`),
  the loopback, the address block and the managed `harry-potter` blocks in
  `/etc/pf.conf` and `/etc/devfs.rules`, retaining `.pre-harry-potter`
  backups and validating `pf.conf` with `pfctl -nf` before replacement;
- the second run reports no changes and exits `0` (SC-005);
- a reboot leaves `ifconfig lo1` showing the configured block, without
  re-running `host-setup`;
- `zfs list` shows `<dataset>/potions`, `<dataset>/jails`, `<dataset>/layers`
  and `<dataset>/build`;
- `ifconfig lo1` shows the configured block;
- `pfctl -sA` lists the `harry-potter` anchor.

Then repeat with an unsupported release such as `14.4-RELEASE` if a test host
is available: `host-setup` must refuse before any change and name both releases
(SC-009).

### 🖼️ 2. Pull a base image

```sh
hp pull freebsd:14.5-RELEASE
hp images
```

Expected:

- the pull prints `freebsd:14.5-RELEASE@sha256:<short>` and the dataset name;
- `images` lists it with size and age;
- `zfs list -t snapshot` shows `@base`;
- `zfs get -H -o value harry-potter:identity <dataset>` prints the canonical
  identity, and `harry-potter:encoding` prints `1`.

Pull it again and confirm nothing changes.

### 🚀 3. Run a detached jail

```sh
hp run -d --name demo freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
hp ps
```

Expected:

- the first command prints a 10-character lowercase hexadecimal identifier;
- `jls` lists `demo`;
- `hp ps` shows ID, name, image, address, ports and `running`;
- `zfs list` shows `<dataset>/jails/<id>` as a clone.

### 🪄 4. Run a command in the jail

```sh
hp exec demo /bin/sh -c 'exit 7'
echo $?
```

Expected: `7`. The same command against a stopped jail fails and starts
nothing.

### ⌨️ 4b. Use an interactive session

```sh
hp run -i --name shell freebsd:14.5-RELEASE /bin/sh
hp exec -i shell /bin/sh
```

Expected: both commands inherit the host's standard input, output and error,
and the exit code is propagated. `-t` requires a terminal; for example,
`hp exec -t shell /bin/true < /dev/null` fails with a clear error. Raw mode and
window resizing are not added in Phase 1 (R-8).

### 🧰 4c. Run a service host

```sh
hp run -d --name rc --runtime rc freebsd:14.5-RELEASE
hp exec rc /bin/ps -ax
hp stop rc
hp rm rc
```

Expected: `/etc/rc` boots inside the jail and a base service such as `cron`
is running; `stop` runs `/etc/rc.shutdown`, stops the service and removes the
jail; `rm` leaves no dataset, address, port or `pf` residue. The configured stop
timeout bounds the clean shutdown before the forced path.

### 🌐 5. Publish a port

```sh
hp run -d --name web -p 8080:80 freebsd:14.5-RELEASE \
  /bin/sh -c 'while true; do printf "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok" | /usr/bin/nc -4 -l 80; done'
fetch -qo - http://127.0.0.1:8080/
```

Expected: the connection succeeds within 5 seconds of `run` returning,
`hp ps` shows `8080->80/tcp`, and `pfctl -P -a harry-potter/<id> -sn` shows
the redirect while the main ruleset is unchanged (SC-004). The E2E quickstart
asserts the host-local path; the external-interface path was exercised by the
pinned hardware exit run and is recorded in the
[Phase-Exit Report](#-phase-exit-report).

### 🧹 6. Stop, remove and clean up

```sh
hp stop demo
hp rm demo
hp stop web
hp rm web
hp rmi freebsd:14.5-RELEASE
```

Expected:

- `stop` stops the jail and removes its redirect;
- `rm` refuses a running jail and names `stop`;
- after `stop`, `rm` destroys the clone, releases the address, removes the
  config and purges the record;
- `rmi` destroys the image dataset and its snapshots;
- `jls`, `zfs list`, `ifconfig` and `pfctl -a harry-potter -sr` show no jail
  residue (SC-002);
- a second `rm` reports that the jail was not found, exits non-zero and leaves
  state unchanged.

## 🧯 Failure Injection

Exercise at least one failure per stage and confirm each leaves no residue
(SC-007):

| Stage | Injection | Expected |
| :--- | :--- | :--- |
| Pull | Use an unreachable mirror | Aborts, removes temporary files, registers nothing. |
| Clone | Remove the image dataset behind the CLI | `run` rolls back; no record left running. |
| Start | Remove the jail shell from the image snapshot | `run` destroys the clone and releases resources. |
| Exec | Target a stopped jail | Fails clearly, starts nothing. |
| Stop | Ignore `SIGTERM` | Escalates to kill, records the forced stop. |
| Destroy | Make the clone busy with an unexpected nullfs mount | Retries with bounded backoff, then reports. |
| State | Truncate a state file | Command names the path and does not overwrite. |

## 🔁 Crash and Restart

1. Start a jail, then remove it behind the CLI's back with `jail -r`.
2. Run `hp ps -a` and confirm it is reported stopped or in error, never
   running (SC-003).
3. Leave a record in `creating` by interrupting `run`, then run `hp ps -a` and
   `hp rm` and confirm the partial record is cleaned up.
4. Reboot the host and confirm reconciliation marks jails stopped; nothing
   auto-starts in Phase 1.

## 🏷️ Encoding Migration

On a test pool with an image written by encoding version 1:

1. set `harry-potter:encoding` to an older value and adjust the image record;
2. run a command that reconciles;
3. confirm the dataset is renamed idempotently, the record and property agree,
   the `@base` snapshot survives, and no duplicate dataset exists (SC-010).

## 🖥️ Phase-Exit Hardware Run

Run the operator flow once directly on the pinned 14.5 host with the real NIC:

- fetch the published port from the host itself and from a second LAN host;
- confirm the main ruleset is unchanged and the rule sits under
  `harry-potter/<jail-id>`;
- record the commands and output in the phase-exit report below.

The reproducible procedure and safety prerequisites are in the
[test-host runbook](../../docs/test-host.md#-phase-exit-hardware-run), scripted
by `scripts/phase-exit.sh prepare`, `run`, `resume` and `clean`. After recording the
results, run the runbook's **Full Clean-Host Teardown** so the host has no
harry-potter pool, configuration, anchors, `devfs` ruleset, loopback block or
guest before the next phase exit.

The script now also performs the Phase 2 build cases documented in the
[Phase 2 quickstart](../002-declarative-builds/quickstart.md) before preparing
the reboot, and `host-setup` owns the managed host prerequisites so `prepare`
makes no manual `pf.conf` or `devfs.rules` edits. The Phase 1 report below
remains the historical 15 December 2026 `amd64` run. The Phase 2 exit ran the
identical complete checklist from clean FreeBSD 14.5 `amd64` and `arm64` QEMU
guests and recorded the environments, commands, outputs, exit codes and
expected architecture-specific differences side by side in the
[Phase 2 exit report](../002-declarative-builds/quickstart.md#-phase-2-exit-report).

## ✅ Exit Checklist

- [x] `host-setup` is idempotent and refuses `14.4-RELEASE`.
- [x] `pull` registers an image with `@base` and a verified checksum.
- [x] `run -d` returns a running jail with a persisted record.
- [x] `entry-point` records an exit code; `run-control` boots `/etc/rc`.
- [x] `ps`, `ps -a` and `exec` match the host and propagate exit codes.
- [x] `-p` is reachable and disappears on `stop` and `rm`.
- [x] `stop` and `rm` leave no dataset, jail, address or rule.
- [x] Reconciliation survives a reboot and an out-of-band removal.
- [x] Coverage is 100% per non-excluded package and E2E is green.
- [x] The binary runs on a base FreeBSD installation with no interpreted
      runtime and cross-compiles for `freebsd/amd64` and `freebsd/arm64`.

## 🧾 Phase-Exit Report

Recorded on 15 December 2026 on the pinned FreeBSD test host, in the clean-host
cycle scripted by `scripts/phase-exit.sh prepare`, `run`, `resume` and `clean`.
The transcript was recorded in #43; host-specific addresses and
boot-environment names are omitted here.

### 🖥️ Environment and checker

- `freebsd-version -kru` reported `14.5-RELEASE-p5` for the kernel, running
  kernel and userland on `amd64`; a 14.4 boot environment was retained for
  rollback.
- `scripts/quality-checks/test-host.sh` passed with 0 warnings: boot environments and
  rollback environment present, `hp-test` backed by an `md(4)` file with
  `hp-test/azkaban`, `vmm`, `bhyve` and `hw.vmm.maxcpu` greater than zero,
  `harry-potter` and `rdr-anchor` present, `devfs` ruleset defined, `sshd`
  listening, and the test
  configuration pointing only at `hp-test` and `/var/db/harry-potter-test`.
- CI cross-compiles the binary for `freebsd/arm64`; the arm64 runtime parity
  validation was completed at the Phase 2 exit (#178) and recorded side by side
  with `amd64` in the Phase 2 exit report.

### 🛠️ Host setup, image and lifecycle

- `host-setup --dry-run` listed the missing `potions` and `jails` datasets,
  data directory and `lo1` changes and created nothing; the first real run
  created them; the second reported every check initialised with no changes
  (SC-005). The pinned `14.5-RELEASE-p5` host was accepted; the
  `14.4-RELEASE` refusal remains unit-tested with the synthetic fixture (SC-009).
- `pull freebsd:14.5-RELEASE` printed identity
  `freebsd:14.5-RELEASE@sha256:d16b68fe0e9e` and the dataset under
  `hp-test/azkaban/potions/`; `@base` existed, `harry-potter:identity` held the
  canonical digest and `harry-potter:encoding` was `1`; a repeated pull printed
  the same output and left `images.json` unchanged.
- `run -d --name demo` returned a 10-character identifier, `ps` showed it
  running at `10.0.0.2`, `lo1` carried the address, and `exec demo` propagated
  exit code `7`. A short-lived entry-point exited as `exited (3)` in `ps -a`.
  Interactive `run -i` echoed input and exited `5`; run-control `--runtime rc`
  booted `/etc/rc`, started `cron` (`service cron status` succeeded), and
  stopped and removed cleanly. `rm` refused a running jail, named `stop`,
  `exec` on a stopped jail failed, `ps -a` showed it stopped, and a second `rm`
  reported not found. The clone, loopback address and state record were gone
  after removal.

### 🌐 Published port

- `run -d --name web -p 8080:80` returned a running jail with
  `8080->80/tcp`; `fetch http://127.0.0.1:8080/` returned `ok`, and a fetch
  from a second host on the LAN returned `ok` within 5 seconds.
- `pfctl -P -a harry-potter/<id> -sn` showed `rdr pass on <external NIC> ...
  port = 8080 -> 10.0.0.2 port 80` and the `lo0` rule; `pfctl -sr` and
  `pfctl -sn` before and after publishing were unchanged (SC-004).
- After `stop web`, the host-local fetch was refused within 5 seconds and
  `pfctl -sA` no longer listed the jail sub-anchor; `rm web` cleaned the
  record.

### 🔁 Reconciliation, teardown and clean host

- Out-of-band `jail -r oob` was reported `stopped` by the next `hp ps -a`;
  `hp rm oob` removed its clone and allocation.
- After rebooting the host, `lo1` still carried the configured block. The
  md-backed `hp-test` pool was reattached and imported; `hp ps -a` reported
  `reboot-demo` `stopped`, never running; `hp rm reboot-demo` and `hp rmi`
  removed the clone and image. `jails.json`, `ports.json` and `images.json`
  were empty, no image or jail datasets or per-jail anchors remained, and other
  host jails were untouched.
- `scripts/phase-exit.sh clean` verified SSH after reloading `pf`, removed the
  managed `devfs` ruleset, tore down the `hp-test` pool and `md(4)` image,
  removed the test state, configuration, logs, managed `lo1` block and
  installed binaries, and passed the clean-host checks. On the first run the
  host had no pre-harry-potter `pf.conf` backup, so only the managed test rules
  were removed, leaving an empty `/etc/pf.conf` with the pre-existing
  `pf_enable` setting unchanged.
- The full cycle was then repeated from that clean host with
  `scripts/phase-exit.sh prepare`, `run`, reboot, `resume` and `clean`.
  `prepare` recreated the test configuration, saved the empty `/etc/pf.conf` as
  `/etc/pf.conf.pre-harry-potter` before adding the anchors, and recreated the
  `devfs` ruleset; the final `clean` restored `/etc/pf.conf`, removed the
  backup, skipped bhyve cleanup because the guest was absent, and verified no
  `hp-test` pool, `md(4)` device, `lo1`, anchors, rules, test state,
  configuration or installed binaries remained, with SSH available.

The script was hardened during the run for pull progress on stderr, the
FreeBSD base `/bin/sh` readiness probe, numeric `pfctl -P` port listings,
missing-anchor checks via `pfctl -sA`, pool reattachment before reboot
reconciliation, missing `pf.conf` backups and the `sockstat` path.

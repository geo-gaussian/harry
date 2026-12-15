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
- `rdr-anchor "harry-potter/*"` and `anchor "harry-potter/*"` included once
  in the active `pf` configuration, with the translation anchor before any
  filter rules.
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
hp host-setup --dry-run
hp host-setup
hp host-setup
```

Expected:

- the dry run lists every intended change and modifies nothing;
- the first real run creates the datasets, the loopback and the address block;
- the second run reports no changes and exits `0` (SC-005);
- a reboot leaves `ifconfig lo1` showing the configured block, without
  re-running `host-setup`;
- `zfs list` shows `<dataset>/potions` and `<dataset>/jails`;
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
  /bin/sh -c 'while true; do nc -l 80; done'
curl -fsS http://127.0.0.1:8080/
```

Expected: the connection succeeds within 5 seconds of `run` returning,
`hp ps` shows `8080->80/tcp`, and `pfctl -P -a harry-potter/<id> -sn` shows
the redirect while the main ruleset is unchanged (SC-004). The E2E quickstart
asserts the host-local path; the external-interface path is exercised by the
pinned hardware exit run (#43).

### 🧹 6. Stop, remove and clean up

```sh
hp stop demo
hp rm demo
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
by `scripts/phase-exit.sh run`, `resume` and `clean`. After recording the
results, run the runbook's **Full Clean-Host Teardown** so the host has no
harry-potter pool, configuration, anchors, `devfs` ruleset, loopback block or
guest before the next phase exit.

## ✅ Exit Checklist

- [ ] `host-setup` is idempotent and refuses `14.4-RELEASE`.
- [ ] `pull` registers an image with `@base` and a verified checksum.
- [ ] `run -d` returns a running jail with a persisted record.
- [ ] `entry-point` records an exit code; `run-control` boots `/etc/rc`.
- [ ] `ps`, `ps -a` and `exec` match the host and propagate exit codes.
- [ ] `-p` is reachable and disappears on `stop` and `rm`.
- [ ] `stop` and `rm` leave no dataset, jail, address or rule.
- [ ] Reconciliation survives a reboot and an out-of-band removal.
- [ ] Coverage is 100% per non-excluded package and E2E is green.
- [ ] The binary runs on a base FreeBSD installation with no interpreted
      runtime and cross-compiles for `freebsd/amd64` and `freebsd/arm64`.

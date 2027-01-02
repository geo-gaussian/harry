# 🚀 Quickstart Validation: Phase 4 — Rootless Privilege Separation and Virtual Networking

<!-- cspell:ignore doas -->

**Feature**: `004-rootless-virtual-networking` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md)

Use a disposable FreeBSD `14.5-RELEASE` `amd64` or `arm64` guest or dedicated
test host; never run privileged checks on a workstation. Keep a console
session open. Build with `make build`; see the test-host runbook for guest
setup and cleanup.

## 🔐 Rootless Bootstrap and Helper Security

```sh
bin/harry helper setup --dry-run
bin/harry helper setup -y
service potter status
ls -l /var/run/harry/potter.sock
test "$(stat -f '%Sp:%Su:%Sg' /var/run/harry/potter.sock)" = "srw-rw----:root:harry"
```

Verify root policy/state directories are `0700`/`0600`, the service stops
cleanly (socket removed) and recovers from a stale socket. As an allowed
unprivileged operator in group `harry`, run a representative Phase 1–3
workflow (`host-setup --dry-run`, `pull`, `build`, `run`, `ps`, `logs`,
`exec`, `stop`, `rm`). Confirm no `sudo`, `doas` or setuid/setgid helper is
invoked and no root-owned file appears under `paths.state`/`paths.log`.

Negative checks: stop the helper and confirm mutating commands fail closed with
an actionable error; run as an unauthorised UID and confirm denial; send
malformed, unknown-field, oversize and wrong-version frames with the protocol
probe and confirm no mutation; try `..`/absolute/symlink-escape paths and a
bind/copy source unreadable by the peer UID and confirm rejection.

## 🧾 Configuration and Migration

Use a fresh user configuration with the nested keys; verify defaults and
`HARRY_PATHS_STATE`, `HARRY_STOP_TIMEOUT` and `HARRY_IMAGES_MIRROR` overrides.
Confirm old `data_dir`, `zfs.pool` or `templates.*` keys and old
`HARRY_DATA_DIR`-style variables fail with the replacement name. Confirm
invalid CIDR, non-positive duration, non-HTTPS mirror, symlinked or
world-readable user paths fail before mutation. Inspect `~/.harry/state` and
`~/.harry/logs` (`0700` dirs, `0600` files). Feed a v0.2.0 loopback jail record
and confirm inspect reports the migration path while start/connect refuse it
explicitly.

## 🌐 Virtual Networks and VNET Jails

```sh
bin/harry network create backend --subnet 10.60.0.0/24 --label role=backend
bin/harry network inspect backend --format json
bin/harry network ls
bin/harry run -d --name web --network backend --ip 10.60.0.20 \
  -p 8080:80 freebsd:14.5-RELEASE
bin/harry inspect web --format json
bin/harry network connect backend demo --ip 10.60.0.21
bin/harry network disconnect backend demo
curl -fsS "http://127.0.0.1:8080/" >/dev/null
bin/harry stop web && bin/harry rm web
bin/harry network rm backend
bin/harry network prune --filter label=role=backend --force
```

Verify the default network is used when `--network` is omitted, overlap
rejection and deterministic IPAM work, in-use networks are protected from
`rm`/`prune`, unsupported driver/IPv6/overlay/ingress/link options fail before
mutation and internal-network publishing is rejected. Check `ifconfig -a`,
`pfctl -sA`, `pfctl -sn`, `zfs list` and user/helper state for zero
epair/bridge/anchor/lease residue after failure injection and teardown.

## 📦 Package Bootstrap and Build VNET

Build a pristine base image with a `Jailfile` containing
`RUN pkg install -y curl` without `ASSUME_ALWAYS_YES`. Verify non-interactive
package install, cache-hit rebuilds without a build jail,
`ENV ASSUME_ALWAYS_YES=no` and `RUN env ASSUME_ALWAYS_YES=no ...` overrides
win, and `harry inspect` shows no injected variable in metadata/history/cache.
Force a package or VNET failure and confirm build jail, epair/lease, resolver
and working dataset cleanup leave prior tags/layers intact.

## 🧩 Typed Jail Capabilities and SysV IPC

Use a deterministic System V shared-memory/semaphore consumer or PostgreSQL 16
`initdb` inside an isolated FreeBSD 14.5 guest. Confirm the default jail fails
with `Function not implemented`/`ENOSYS` and renders no capability parameters.
Then request the closed capability through an unprivileged helper workflow:

```sh
bin/harry run -d --name cap-demo --cap-add sysvipc freebsd:14.5-RELEASE \
  /bin/sh -c '<ipc-consumer>'
bin/harry inspect cap-demo --format json
bin/harry restart cap-demo
bin/harry stop cap-demo
bin/harry start cap-demo
bin/harry rm cap-demo
```

Verify the helper-owned jail config contains only the granular `"new"` lines
(`sysvshm = "new";`, `sysvsem = "new";`, `sysvmsg = "new";`) and never
`allow.sysvipc` or `inherit`; `sysvipc` expands to all three canonical names,
which are persisted sorted and shown by `inspect`. Test granular
`--cap-add sysvshm --cap-add sysvsem`, duplicate tokens, comma-separated
whitespace, and `--cap-drop sysvmsg` winning over an aggregate add. Confirm
unknown, mixed-case, blank, `ALL`, `inherit`, raw `allow.*` and `update`
requests fail before mutation; remove a capability from
`policy.allowed_capabilities` in a test host policy and confirm the helper
returns `unauthorized` before mutation; check audit detail records canonical
names and no residue remains after removal. Record PostgreSQL 16 initialisation
and PostGIS availability as clean-host or pinned-package evidence rather than a
network-dependent CI step.

## 📣 Live Build `RUN` Output

Build an isolated fixture with a timed `RUN` step that writes to stdout and
stderr, for example `RUN sh -c 'echo start; echo err >&2; sleep 1; echo done'`.
Verify `bin/harry build -t output-demo .` in an interactive terminal shows a
bounded dynamic tail while the step runs, clears/collapses successful output on
completion, and leaves only the step result; assert no output appears in
`builds.json`, `events.jsonl`, image history/config/cache or any log file.
Repeat with a failing `RUN` and confirm bounded redacted output is always
retained in the terminal and error, including under `--keep-run-output`.
Verify `bin/harry build --keep-run-output -t output-demo .` commits successful
lines to terminal scrollback without persisting them, and check
`--progress=plain`, `--progress=rawjson` (valid NDJSON `log` records with
`step`, `total`, `stream`, `data` and optional `truncated`) and `--quiet`
suppresses live output and takes precedence over `--keep-run-output`. Build a
step emitting image ENV values, ANSI/CR/control/binary bytes, long/unterminated
lines and large output; confirm secrets are `***`, terminal controls are
stripped/sanitised, lines/tail are bounded and cache hits emit no `RUN` output.
Cancel a build and close stdout mid-step; confirm errors are explicit and no
build jail, resolver, lease, working dataset or state residue remains.

## 🧪 Automated Verification and Exit Criteria

Run the repository checks in [`DEVELOPMENT.md`](../../DEVELOPMENT.md):
documentation links, spelling, formatting, YAML extension, file lengths,
inline programs, Docker compatibility, PR size, vet, race tests, coverage
gate and FreeBSD `amd64`/`arm64` cross-builds. On the isolated guest run
`make e2e` and rootless/helper/VNET scenarios; then run extended
`scripts/phase-exit.sh prepare`, `run`, reboot, `resume` and `clean` on clean
`amd64` and `arm64` hosts and record identical results and platform
differences in the Phase 4 exit report.

## 📋 Phase 4 Exit Report

Recorded on 2 January 2027 by running the scripted Phase 4 clean-host cycle (`prepare`, `run`, reboot, `resume`, `clean`) on fresh FreeBSD `14.5-RELEASE` cloud guests for `amd64` and `arm64`. The scripts and helper rc.d template are commit `23853cd`; guests had no git binary, so transcript branch and commit fields are `unknown`, and the prebuilt CLI binaries were built from that commit. Evidence is tracked in [#590](https://github.com/geo-gaussian/harry/issues/590); no expiring workflow run, job or artefact link is used.

| Environment item | amd64 | arm64 |
| :--- | :--- | :--- |
| Architecture and release | `amd64`, `14.5-RELEASE` | `arm64`, `14.5-RELEASE` |
| Emulator and network | QEMU 11.1.4 `qemu-system-x86_64`, TCG, `q35`, `-cpu max`, 4 vCPU, 4 GiB, edk2 UEFI; `vtnet0` user-mode network | QEMU 11.1.4 `qemu-system-aarch64`, `virt,accel=hvf`, `-cpu host`, 4 vCPU, 4 GiB, edk2 UEFI; `vtnet0` user-mode network |
| Host baseline | ZFS root with `rollback-14.5`, `pf_enable=YES`, `/etc/pf.conf` `pass all`, `kern.racct.enable=1`, `vmm_load=YES`; no git or Go | ZFS root with `rollback-14.5`, `pf_enable=YES`, `/etc/pf.conf` `pass all`, `kern.racct.enable=1`; no git or Go |
| Base image identity | `freebsd:14.5-RELEASE@sha256:d16b68fe0e9e` | `freebsd:14.5-RELEASE@sha256:4b7a61ed4ddb` |
| Host checker | `PASS: all automated checks passed, 1 warning(s)`; `bhyve` present and optional `vm-bhyve` warning | `PASS: all automated checks passed, 0 warning(s)`; bhyve is not checked on arm64 |

| Check | amd64 | arm64 |
| :--- | :--- | :--- |
| `phase-exit.sh prepare` | exit `0`; created the operator, private paths and nested configuration | exit `0`; same result |
| `phase-exit.sh run` | exit `0`; `10:41:00Z`–`10:53:03Z` | exit `0`; `10:27:00Z`–`10:30:52Z` |
| Reboot and auto-start | `shutdown -r now`; SSH returned after `37s`; `potter` socket ready | `shutdown -r now`; SSH returned after `19s`; `potter` socket ready |
| `phase-exit.sh resume` | exit `0`; `10:53:50Z`; repaired bridge and network anchor, removed `reboot-demo` and base image | exit `0`; `10:31:17Z`; same reconciliation |
| `phase-exit.sh clean` | exit `0`; `10:53:56Z`; clean-host verification passed | exit `0`; `10:31:18Z`; clean-host verification passed |

- Helper bootstrap and rootless access: `helper setup --dry-run` planned the policy, runtime directories, rc.d script, rc.conf flag and service; apply created them with the socket `root:harry` `0660`; repeat setup was idempotent, unprivileged setup failed with `requires root`, and `host-setup` failed closed while the helper was stopped. Legacy `data_dir`, root state path and `HARRY_DATA_DIR` inputs were rejected, and operator private directories were `0700`.
- Host-setup, pull, Phase 2 build, Phase 3 operational and Phase 4 checks passed on both hosts: operator builds and cache-hit/rebuild layers, lifecycle, mounts, volumes, commit/export/import and pruning; deterministic package-bootstrap overrides with cache hits and no injected variable leakage; typed capability expansion to `sysvshm = "new";`, `sysvsem = "new";` and `sysvmsg = "new";`, IPC probe success, restart/start persistence, invalid and policy-denied rejection and audit detail; plain, `rawjson`, quiet and failing live `RUN` output redaction, sanitisation, cache-hit silence and no persisted output; VNET IPAM, internal-network isolation, overlap, IPv6 and internal-publish rejection, static addresses, aliases, connect/disconnect, default-network protection and bridge, anchor, lease and epair cleanup.
- Reboot found `potter` running via the `# PROVIDE: potter` / `# REQUIRE: NETWORKING` rc.d template. `resume` recreated the helper-managed bridge and `harry/net-*` anchor, reconciled `reboot-demo` to `stopped` and removed it, removed the base image, and verified empty state, datasets, jails and anchors. `clean` restored `/etc/pf.conf`, removed the managed devfs block, pool, helper, operator and group, flushed `harry/*` sub-anchors, destroyed bridges and epairs, removed configuration, state, log and temporary files, and printed `clean host verification passed`.
- Unverified items: the full automated E2E suite was not rerun for this cycle; published-port checks ran through the root CLI on root-owned explicit networks because unprivileged CLI-side pf redirect application is still a product gap; attached foreground `run -i` is represented by detached/exec checks; real `pkg.FreeBSD.org` package installation and pinned PostgreSQL 16/PostGIS evidence were not rerun.

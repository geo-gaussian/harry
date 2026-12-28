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

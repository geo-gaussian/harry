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
previous state, and removal clears the jail's limits.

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

## ✅ Phase 3 Evidence

Before closing Phase 3, record:

- the clean-host `amd64` and `arm64` checklist results from
  [docs/test-host.md](../../docs/test-host.md) with any architecture-specific
  differences called out explicitly;
- the full automated E2E result and the 100% per-package coverage gate;
- the documentation audit confirming README status, compatibility badge and
  rows, CLI reference, test-host runbook and this quickstart match verified
  behaviour.

The identical clean-host exit evidence and final Phase 3 report belong in the
phase-exit ticket and this document after exit verification; do not claim
architecture parity for an unverified item.

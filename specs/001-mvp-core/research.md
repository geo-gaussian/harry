# 🔬 Phase 0 Research: Phase 1 — MVP Core

**Feature**: `001-mvp-core` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md)

**Captured on**: the reference host, FreeBSD `14.5-RELEASE-p5` amd64, on
2026-12-08, unless an item says otherwise.

Each item records the decision this plan adopts, why, what was rejected, and
the evidence still to capture in a spike. Items marked **proposed** are
architecturally settled but depend on a FreeBSD observation before the task is
closed; that observation is an explicit acceptance step, never a silent
assumption. Where this document says "verify", the corresponding issue must
record the command and its output under `testdata/` or in the issue body.

## 🧱 Platform and Tooling

### 🌐 R-1 — Jail start and stop mechanism

**Decision**: Each jail gets its own configuration file at
`<data_dir>/jails/<jail-id>.conf`, created with mode `0600`. Start with
`jail -f <file> -c` and stop with `jail -r <name>`. `jail -f <file> -r` without
a jail name is invalid and leaves the jail running, so the adapter always stops
by name. `/etc/jail.conf` is never read, written or edited.

**Rationale**: the file is the durable, inspectable record of the exact
parameters used to start the jail, so reconciliation and a future `start` in
Phase 3 can reuse it. Removal deletes the file, which leaves no host
configuration behind. The alternative of one shared `/etc/jail.conf` would
couple harry-potter to the operator's own jail configuration and require
merging.

**Alternatives considered**:

- inline arguments with `jail -c name=... path=...`: rejected because the
  parameter set is long, hard to inspect and must be rebuilt on every start;
- append to `/etc/jail.conf`: rejected because it mutates host configuration
  and conflicts with existing entries.

**Evidence captured**: the `vmactions` FreeBSD 14.5 guest, with the evidence in
the [spike/HP-058 tag](https://github.com/geo-gaussian/harry-potter/tree/spike/HP-058)
and its [Discussion](https://github.com/geo-gaussian/harry-potter/discussions/110),
and the verdict in [#65](https://github.com/geo-gaussian/harry-potter/issues/65),
started a jail from a file using `host.hostname`,
`path`, `ip4.addr`, `devfs_ruleset`, `exec.start` and `exec.stop`; `jls` showed
it; `jail -f <file> -r` printed usage and left it running; `jail -r hp-probe`
stopped it. A malformed `ip4.addr` failed before creation with `jls` unchanged.
The file mode was `0600`, and `exec.stop` must name a valid FreeBSD path.

### 🧪 R-2 — Loopback persistence across reboot

**Decision**: `host-setup` persists the loopback through
`/etc/rc.conf.d/netif`, not `/etc/rc.conf.d/harry-potter`, and applies the same
change live. `rc.conf.d` files are loaded per rc script by `load_rc_config`,
and only the `netif` script reads `cloned_interfaces`; a file named after a
service that has no rc script is never sourced.

The managed block contains `cloned_interfaces="lo1"` and
`ifconfig_lo1_alias0="inet <address>/<prefix>"`, where the address is the
configured gateway address of the block (`10.0.0.1/24` by default). Because
`/etc/rc.conf.d/netif` is a file the operator may also use, `host-setup` manages
a delimited block, preserves every other line and refuses with the exact lines
to add when an existing `cloned_interfaces` value would be overwritten. The
file is created or updated idempotently.

**Rationale**: a live `ifconfig lo1 alias` disappears on reboot, and a jail
host with no address block is broken until `host-setup` runs again. `netif` is
the rc script that consumes `cloned_interfaces`, so its `rc.conf.d` file is read
by the standard boot sequence without editing `/etc/rc.conf` or adding a new
boot script. A managed block keeps the file removable and the operator's own
lines intact.

**Alternatives considered**:

- `/etc/rc.conf.d/harry-potter`: rejected by the spike because no
  `rc.d/harry-potter` script calls `load_rc_config harry-potter`, so the file is
  never sourced and `lo1` is absent after boot;
- live-only aliasing: rejected because it silently breaks after reboot;
- `sysrc` into `/etc/rc.conf`: rejected because it edits a shared file, is
  harder to remove cleanly and is overridden by a later service-specific file;
- a dedicated `/etc/rc.d/harry-potter` boot script: rejected as more moving
  parts that duplicate the live-apply logic.

**Evidence captured**: three guest runs, recorded in the
[spike/HP-057 tag](https://github.com/geo-gaussian/harry-potter/tree/spike/HP-057)
and its [Discussion](https://github.com/geo-gaussian/harry-potter/discussions/109).
The first wrote `/etc/rc.conf.d/harry-potter`, rebooted and found
`ifconfig: interface lo1 does not exist`; the second wrote
`/etc/rc.conf.d/netif`, and `lo1` and its gateway alias survived the reboot, but
a jail could not reach the gateway until the jail's own address was added to
`lo1`; the third repeated the `netif` candidate with `10.0.0.2` on `lo1` and
the jail pinged `10.0.0.1` with 0% loss.

### 🔗 R-3 — Orchestration layer boundary

**Decision**: orchestration lives in `internal/lifecycle` as services that
depend on adapter interfaces. `command/` parses flags, resolves configuration,
calls one service method and formats output; it owns no business rules.

**Rationale**: services can be tested without Cobra, which keeps the 100%
per-package gate meaningful and lets the shorthand commands and management
groups share exactly one implementation.

**Alternatives considered**: logic directly in `command/` — rejected because
Cobra's flag and argument handling would dominate the tests and the coverage
gate would reward testing the framework, not the behaviour.

**Evidence to capture**: the first service (`rm`) is implemented once and
called from both the top-level and management-group commands, with a unit test
that proves a single call path.

### 🔢 R-4 — Address allocation order

**Decision**: allocate the lowest free address in the configured block,
excluding the network address, the broadcast address, the loopback's own
gateway address, any address recorded in `ports.json` and any address already
present on the host. Allocation is a pure function over the block and the set
of reserved addresses.

**Rationale**: deterministic output makes tests and fixtures stable, and the
exclusion set matches the only addresses that cannot be handed to a jail.

**Alternatives considered**: hash-based allocation — rejected as
non-deterministic; highest-free — rejected without a benefit over lowest-free.

**Evidence to capture**: unit tests for the first, last, gap, exhausted and
out-of-subnet cases, plus an assertion that a freed address is reusable.

### 🔥 R-5 — `pf` anchor management

**Decision**: render rules for one jail and load them with
`pfctl -a harry-potter/<jail-id> -f -`, reading the rules from standard input.
Remove them with `pfctl -a harry-potter/<jail-id> -F all`. The parent anchor
`harry-potter` is verified, never created by editing `/etc/pf.conf`.

**Rationale**: a sub-anchor per jail makes removal independent and idempotent,
and keeps the parent anchor the single inclusion point the operator adds once.
`-f -` avoids a temporary rule file on disk and keeps secrets out of the
filesystem.

**Alternatives considered**: one flat anchor with a table keyed by jail —
rejected because removal requires rewriting the whole set and a partial write
can drop other jails' rules.

**Evidence to capture**: on the guest, load two jails' rules, flush one
sub-anchor, and confirm the other still redirects; confirm the main ruleset is
unchanged with `pfctl -sr`.

### 🔒 R-6 — State locking primitive

**Decision**: an exclusive, non-blocking `flock` on `<data_dir>/state.lock`
using `syscall.Flock` from the standard library. A concurrent invocation fails
immediately with a message naming the lock file.

**Rationale**: `flock` is released automatically when the process exits, so a
crash cannot leave a permanent lock, unlike an `O_EXCL` lock file. It needs no
new module dependency on FreeBSD.

**Alternatives considered**: lock-file creation with `O_EXCL` — rejected
because a crash leaves a stale lock; a lock directory — the same problem;
blocking `flock` — rejected because a hidden wait is worse than a clear
failure for a CLI.

**Evidence to capture**: two processes started together, one wins and the
other fails; after killing the winner, the next invocation acquires the lock.
Use a build-tagged file so the package still compiles and tests on non-FreeBSD
development hosts.

## 🚀 Runtime Behaviour

### 🏁 R-7 — Entry-point exit detection without a daemon

**Decision**: in `entry-point` mode the jail's `exec.start` runs the user
command and writes its status to a small file inside the jail root, for
example `/.harry-potter-exit`. The CLI records `running` once the jail is up;
the next `ps`, `rm` or reconcile reads the file if the jail has stopped and
records the exit code. `run --rm` removes the jail after recording the status.

**Rationale**: the CLI is not a supervisor, so it cannot wait on a process it
does not own after `-d` returns. Writing the status from inside the jail is the
only durable way to keep the exit code, and the file lives in the jail dataset,
so removing the jail removes the evidence too.

**Alternatives considered**: polling `jls` and inferring the code — rejected
because the host does not retain the exit status; keeping the CLI attached
after `-d` — rejected because it turns `-d` into a foreground command; a
wrapper daemon — rejected by the execution model.

**Evidence to capture**: run `/bin/sh -c 'exit 7'` in `entry-point` mode,
confirm the file contains `7`, the jail stops, and `ps -a` reports `exited`
with code 7 after a restart of the CLI. Also confirm a non-zero status does not
prevent `--rm`.

### 🖥️ R-8 — TTY and interactive `exec`

**Decision**: `run -it` and `exec` inherit the host's standard input, output
and error. A pseudo-terminal is not allocated explicitly: when the host stdin
is a terminal, `jexec` and `jail -c` inherit it directly. `-t` requires a
terminal and fails clearly otherwise; raw-mode handling is not added in Phase 1.

**Rationale**: this satisfies FR-025 and FR-030 without a new dependency, and
it matches how `jexec` behaves. Raw mode and window resizing can be revisited
if a real workload needs them.

**Alternatives considered**: `golang.org/x/term` raw mode — deferred to avoid a
dependency for a feature no Phase 1 story requires; a pty proxy — rejected as
a daemon-like component.

**Evidence to capture**: interactive `jexec` in the guest forwards Ctrl-C and
the exit code; `-t` on a pipe exits with a clear error.

### 📦 R-9 — `base.txz` extraction

**Decision**: decompress `base.txz` with the base-system `xz -dc` through
`CommandRunner`, then extract the tar stream with the standard library
`archive/tar`, streaming entries after a validation pass that rejects absolute
paths, `..` traversal, device nodes and entries outside the target dataset.
Ownership, mode, hard links and symbolic links are restored; `dev` entries are
skipped as FR-013 requires. If a measured pull is unacceptably slow, fall back
to `tar -xpf` through `CommandRunner` with the same pre-validation.

**Rationale**: `base.txz` is xz-compressed, so decompression is an explicit
step rather than an assumed tar stream. An in-process extractor is fully
testable and cannot be talked into a shell escape, which directly serves FR-014
and the 100% coverage gate. The system `tar` preserves flags such as `schg` more
exactly, so the fallback remains available.

**Alternatives considered**: `tar` only — rejected as the default because the
validation would still need a second implementation; `libarchive` bindings —
rejected because they need cgo.

**Evidence captured**: the `vmactions` FreeBSD 14.5 guest, with the evidence in
the [spike/HP-059 tag](https://github.com/geo-gaussian/harry-potter/tree/spike/HP-059)
and its [Discussion](https://github.com/geo-gaussian/harry-potter/discussions/111),
and the verdict in [#66](https://github.com/geo-gaussian/harry-potter/issues/66),
extracted the 155 MB xz archive: `tar -xpf` took 5 s;
`xz -dc` took 2 s and the in-process `archive/tar` pass 1 s. `/bin/sh` from the
in-process tree ran; ownership and modes matched; symlinks and hard links were
present; `dev` was empty; a crafted traversal entry was rejected before writing.
The probe used `../../tmp/hp-evil-escaped` instead of `../../etc/passwd` to avoid
damaging the disposable guest.

### 🔐 R-10 — Mirror checksum layout

**Decision**: resolve `freebsd:<release>` to the configured official mirror and
the host architecture at `<mirror>/<arch>/<machine>/<release>/`, with
`amd64/amd64` and `arm64/aarch64`. Fetch `base.txz` and the release `MANIFEST`,
parse the tab-separated `base.txz` line and take its second field as the SHA256;
require the checksum before extraction. A missing, duplicate or malformed line
is an error.

**Rationale**: the release directory publishes `MANIFEST`, not a
`CHECKSUM.SHA256` file, and FR-012 makes a missing checksum fatal. Parsing the
published index by name avoids guessing a separate checksum filename.

**Alternatives considered**: a `CHECKSUM.SHA256` file — rejected because the
release directory does not publish one; trusting a digest embedded in the image
tag — rejected because the tag does not carry one; skipping verification —
forbidden.

**Evidence captured**: the official mirror serves `MANIFEST` for
`.../amd64/amd64/14.5-RELEASE/` and `.../arm64/aarch64/14.5-RELEASE/`. The
`base.txz` SHA256 is
`d16b68fe0e9e136ce67ab1084042c848bbffecd1eb295f206bd1c6785deb45a4` on amd64 and
`4b7a61ed4ddbd598b5048d5800898ba0d43dcba4cdb12ba58302e0202eaa26aa` on arm64. The
captured files are under `testdata/image/14.5-RELEASE/` with provenance.

### 🧩 R-11 — `devfs` ruleset for jails

**Decision**: `host-setup` ensures a dedicated `devfs` ruleset named for
harry-potter exists, and every jail references it with `devfs_ruleset`. If the
ruleset is missing, `host-setup` reports the exact `/etc/devfs.rules` lines and
makes no change, mirroring the `pf` anchor behaviour.

**Phase 2 supersession (#177)**: Phase 2 FR-098/OD-17 and the reviewed
constitution amendment permit only `host-setup` to manage delimited
`harry-potter` blocks in `/etc/pf.conf` and `/etc/devfs.rules`. `host-setup`
reuses an existing `[harry-potter=N]` ruleset or chooses an unused number,
creates one retained `<path>.pre-harry-potter` backup before its first change,
validates and reloads, rolls back on failure, and requires confirmation or
`-y`/`--yes`. Every other command keeps the Phase 1 prohibition.

**Rationale**: jails need a minimal `/dev` and the ruleset must be visible to
the kernel before a jail starts. Refusing to guess avoids silently granting
more device access than intended; the Phase 2 managed block remains bounded by
the same narrow device set, backup, validation and rollback.

**Alternatives considered**: the default ruleset — rejected because it exposes
more devices than a base jail needs; an ad hoc ruleset per jail — rejected as
unnecessary duplication.

**Evidence to capture**: create the ruleset, start a jail with it, confirm the
expected nodes exist and an unrelated device does not.

### 🌍 R-12 — Host-local reachability through `pf`

**Decision**: publish rules for two paths: a redirect on the configured
external interface for other hosts, and a redirect that also covers traffic
arriving on `lo0` for the host itself. The E2E test asserts both the host-local
and the external path at the hardware run (OD-8).

**Rationale**: a redirect bound only to the external NIC does not see traffic
that the host sends to its own published port, so a single rule would fail
SC-004 on the reference host.

**Alternatives considered**: a single external redirect — rejected because it
breaks host-local access; a proxy process — rejected by the execution model.

**Evidence to capture**: from the host, fetch `http://127.0.0.1:<port>`; from a
second host, fetch the LAN address; record both in the phase-exit report.

## 🧪 Engineering Practices

### 📊 R-13 — Per-package coverage gate

**Decision**: a `make coverage-gate` target runs `go test -coverprofile` for
each package and fails when a non-excluded package is below 100%. Excluded
packages are exactly the module root (`main.go`), generated code and
`osExecRunner`.

**Rationale**: a repository-wide percentage hides a well-covered core behind a
poorly covered adapter, which is the failure mode FR-064 exists to prevent.

**Alternatives considered**: `go tool cover -func` total — rejected because it
aggregates; third-party coverage services — usable for reporting, not for the
gate.

**Evidence to capture**: a deliberately under-covered package fails the gate,
then passes when tests are added; the CI job logs the per-package table.

### 🗂️ R-14 — Golden-fixture provenance

**Decision**: store fixtures under `testdata/<tool>/<release>/`, with a
`PROVENANCE.md` in each directory naming the release, architecture, command,
date and the host that produced it. Adapter tests read the fixture by name, so
a version bump is one reviewed change.

**Rationale**: FR-065 requires the version and command to be recorded, and a
per-tool directory keeps `zfs`, `jail`, `jls`, `pfctl` and the version probes
independent.

**Alternatives considered**: a single flat `testdata/` — rejected because
provenance and refresh scope become ambiguous; inline fixture strings —
rejected because they are hard to refresh from a real host.

**Evidence to capture**: capture the probe, `zfs -H -p`, `jls --libxo json`
and `pfctl` outputs on `14.5-RELEASE-p5` and show the stamps.

### ⚙️ R-15 — Configuration precedence

**Decision**: resolve settings as command-line flag, environment variable,
configuration file, built-in default, using Viper `BindPFlag` so a flag always
wins over `HARRY_POTTER_*`. The network configuration splits into
`network.loopback_interface` (`lo1`), `network.loopback_subnet`
(`10.0.0.0/24`) and `network.external_interface` (used only by `pf`).

**Rationale**: FR-001 fixes the order, and the split prevents the external NIC
from ever being used for jail addressing (FR-004).

**Alternatives considered**: Viper's default precedence without explicit
binding — rejected because environment overrides can win unexpectedly; a
single interface field — rejected because it conflates two roles.

**Evidence to capture**: unit tests for all four layers and for a flag winning
over a set environment variable.

### 🧭 R-16 — Reconciliation identity

**Decision**: match a state record to a running jail by its stored jail name
and JID, and confirm the dataset exists with `zfs list`. A missing jail process
or dataset marks the record stopped, error or partial; the dataset path is
never used to infer identity. Corrections are appended to `events.jsonl`.

**Rationale**: the dataset path is derived and may change when the encoding
version advances (SC-010), so it cannot be an identity key. The canonical
identity stays in state and in `harry-potter:identity`.

**Alternatives considered**: path-based identity — rejected because a rename
during migration would look like a deletion; JID-only identity — rejected
because JIDs are reused.

**Evidence to capture**: rename a dataset as the encoding migration would,
remove a jail with `jail -r` behind the CLI's back, and confirm `ps -a` reports
the truth in both cases.

### ✅ R-17 — E2E environment proof

**Decision**: prove the chosen E2E environment before depending on it. The
`vmactions` guest must demonstrate `zfs`, `jail`/`jexec` and `pf` inside the
VM; if it cannot, fall back to a self-hosted 14.5 runner. The bhyve guest is
the isolated amd64 environment, and one direct host run happens per phase exit.

**Rationale**: FR-066 requires a real FreeBSD environment, and a VM that cannot
create a pool or load `pf` rules would give false confidence.

**Alternatives considered**: unit tests only — rejected by the spec; nested
jails — rejected because `pf`, `lo1` and `zpool` are host-level operations.

**Evidence captured**: the `vmactions/freebsd-vm@v1` guest with FreeBSD
`14.5-RELEASE` amd64 proved that `mdconfig`, `zpool`/`zfs`, `jail`/`jexec` and
`pfctl -a` all work as root. The no-process jail parameter is `persist`, not
`persistent`; the correction is recorded in
[#63](https://github.com/geo-gaussian/harry-potter/issues/63). The fallback is
not needed, so the E2E design stands. The evidence is in the
[spike/HP-056 tag](https://github.com/geo-gaussian/harry-potter/tree/spike/HP-056)
and its [Discussion](https://github.com/geo-gaussian/harry-potter/discussions/108).

## 📌 Resolved Inputs

The specification already settles these, so no research remains:

- the pinned release and patch-level policy (OD-1);
- the host version-check mechanism and its captured output (OD-2);
- the dataset-name encoding and its version (OD-3);
- the CI and E2E environments (OD-4, R-17);
- `lo1` and `10.0.0.0/24` defaults (OD-5);
- the runtime-mode flag and synonyms (OD-6);
- the 10-character lowercase hexadecimal identifier (OD-7);
- redirect scope (OD-8, R-12);
- `rm` refusing a running jail (OD-9);
- the state file split and `schema_version: 1` (OD-10).

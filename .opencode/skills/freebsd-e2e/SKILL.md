---
name: freebsd-e2e
description: Use when preparing isolated FreeBSD guests or dedicated test hosts, running the E2E suite, injecting failures, verifying residue, capturing golden fixtures, reading E2E diagnostics or cleaning up test environments.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout; privileged E2E and fixture capture require root in an isolated FreeBSD 14.5 guest or dedicated test host.
---

# 🧪 FreeBSD E2E Acceptance Workflow

Use this skill when exercising privileged jail, ZFS, network or state
behaviour on FreeBSD. Read [AGENTS.md](../../../AGENTS.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md) and the
[test-host runbook](../../../docs/test-host.md) first; they remain the
canonical safety and verification rules.

## 🛡️ Safety Boundary

- Run privileged E2E work only inside an isolated FreeBSD `14.5-RELEASE`
  guest or on a dedicated disposable test host, as root inside that
  environment. Never run it on a developer workstation, production host or
  shared network.
- The scripts refuse non-FreeBSD and non-root hosts and confine state to
  names starting with `hp-test`, datasets inside that pool and anchors under
  `harry-potter/test`. Do not bypass those guards or point test configuration
  at production pools, interfaces or `pf` rules.
- Keep a console session available before changing `pf` or network settings.
  Use the runbook's boot-environment rollback and test-host checks rather than
  modifying host networking by hand.
- Follow the `pull-request-lifecycle` skill for ticket, branch, draft PR,
  checks and maintainer-merge rules. Keep `.github/skills/` reserved for
  managed Spec Kit assets; project skills live under `.opencode/skills/`.

## 🖥️ Guest Environments

Start with the [test-host runbook](../../../docs/test-host.md) for boot
environments, the dedicated test host and console recovery.

### 💾 Shared File-Backed Test Pool

`scripts/test-env.sh` manages the shared file-backed `md(4)` pool used by
adapter and integration work:

```sh
scripts/test-env.sh setup
scripts/test-env.sh verify
scripts/test-env.sh status
scripts/test-env.sh teardown
```

Defaults are pool `hp-test`, dataset `hp-test/azkaban`, image
`/tmp/harry-potter-test.img`, size `2g`, anchor `harry-potter/test` and state
file `/var/run/harry-potter-test.env`. Set `HP_TEST_MANAGE_PF=1` when the suite
needs the managed test anchor loaded. `teardown` removes only the shared
environment; it does not remove per-run E2E resources.

### 🛰️ bhyve Guest

On a dedicated host with `vm-bhyve`, `scripts/bhyve-test-env.sh` provides the
disposable guest lifecycle:

```sh
scripts/bhyve-test-env.sh create
scripts/bhyve-test-env.sh status
scripts/bhyve-test-env.sh console
scripts/bhyve-test-env.sh e2e
scripts/bhyve-test-env.sh stop
scripts/bhyve-test-env.sh start
scripts/bhyve-test-env.sh destroy
```

Defaults are VM `freebsd145`, switch `test` at `10.1.10.1/24`, guest
`10.1.10.10`, dataset `<boot-pool>/vm` mounted at `/vm`, 2 vCPUs, 2G memory and
the official FreeBSD 14.5 `BASIC-CLOUDINIT` ZFS VM image. `e2e` waits for SSH,
installs `git`, `go127` and `ca_root_nss` when missing, clones or updates the
repository, builds the CLI and runs `scripts/e2e.sh`. `stop` and `start`
preserve the guest; `destroy` removes the guest but keeps the switch and
dataset. If cloud-init fails, use `console` and inspect
`/var/log/nuageinit.log`.

### 🍏 QEMU arm64 Guest

On arm64 development hosts with QEMU and Vagrant, `scripts/qemu-arm64-test-env.sh`
builds a checksum-pinned FreeBSD 14.5 arm64 box and manages a disposable guest:

```sh
scripts/qemu-arm64-test-env.sh box
scripts/qemu-arm64-test-env.sh up
scripts/qemu-arm64-test-env.sh provision
scripts/qemu-arm64-test-env.sh ssh
scripts/qemu-arm64-test-env.sh status
scripts/qemu-arm64-test-env.sh halt
scripts/qemu-arm64-test-env.sh destroy
scripts/qemu-arm64-test-env.sh reset
```

The work directory defaults to `~/.harry-potter/qemu-arm64`. The verified HVF
and WHPX accelerated arm64 environments are fallback hosts when no native
arm64 host is available; they do not replace the identical clean-host
amd64/arm64 phase-exit evidence. See the
[QEMU arm64 section](../../../docs/test-host.md#-local-qemu-arm64-guest) for
prerequisites, hashes and troubleshooting.

## 🚀 Running the E2E Suite

Run the canonical wrapper inside the isolated FreeBSD guest as root:

```sh
HP_E2E=1 scripts/e2e.sh
```

The bhyve wrapper runs the same suite through
`scripts/bhyve-test-env.sh e2e`. Relevant overrides:

- `HP_E2E_CLI` selects an existing CLI binary; otherwise the wrapper builds
  `bin/harry-potter`.
- `HP_E2E_BINARY` selects a prebuilt FreeBSD E2E test binary.
- `HP_E2E_TIMEOUT` sets the Go test timeout (default `15m`);
  `HP_E2E_ATTEMPTS` sets attempts (default 2). Timed-out suites are not
  retried.
- `HP_E2E_MIRROR` selects the official FreeBSD release mirror used for base
  image downloads.
- `HP_E2E_ARTEFACTS` changes the log directory (default `artefacts/e2e`).
- `HP_E2E=1` is required; tests otherwise skip, and E2E tests are FreeBSD-only.

The harness creates a unique file-backed pool, dataset, state file, anchor and
base-image seed per run, then always tears them down and verifies no residue.
Run focused Go unit tests locally; run privileged or FreeBSD-specific tests
only in an isolated guest or CI, and report anything not verified. The CI E2E
job may skip only allowlisted non-runtime changes through
`scripts/quality-checks/e2e-scope.sh`; do not route around that classifier.

## 💥 Failure and Residue Verification

Add focused subtests alongside `e2e/failure_test.go` for failure injection and
crash recovery, and assert both observable outcomes and absence of residue.
Cover relevant failures such as pull, clone, start, stop, destroy, host-setup
rollback, interrupted builds and crashed state records.

For every scenario verify:

- the command returns the expected non-zero result or explicit error, and
  state/events reflect the partial or reconciled outcome;
- no orphaned ZFS dataset or snapshot, running jail, config file, state file,
  mount, address, `pf` anchor/rule or limit remains;
- the next reconcile or command can recover partial state without touching
  unrelated jails or resources; and
- teardown is bounded and completes even after a failing test.

The harness `TestMain` cleanup and `verifyTeardown` run after the suite; the
wrapper also removes stale per-run pools, `md` devices, seed directories,
anchors and loopback interfaces left by a timed-out attempt. Prefer extending
these helpers over ad hoc host cleanup.

## 🧾 Fixture Capture

Golden fixtures are captured from a real FreeBSD host, never generated by
tests. Read [testdata/README.md](../../../testdata/README.md) before changing
fixtures.

1. Prepare an isolated FreeBSD 14.5 guest or dedicated test host with `pf`
   enabled and the test anchor loaded, for example:

   ```sh
   HP_TEST_MANAGE_PF=1 scripts/test-env.sh setup
   ```

2. Run the capture script as root:

   ```sh
   scripts/capture-fixtures.sh
   ```

   It writes `testdata-capture/` by default; `HP_FIXTURE_OUT` overrides the
   destination. Output includes `PROVENANCE.md` files recording release,
   architecture, capture time, source and commands for host, network, ZFS and
   jail fixtures.

3. Review the diff and commit fixture refreshes separately from behaviour
   changes. Tests only read committed `testdata/` fixtures. The manual
   `capture-fixtures` CI job is dispatched only to collect the artefact for
   review; it never commits fixtures on its own.

## 🩺 Diagnostics and Troubleshooting

- `scripts/e2e.sh` writes `e2e-attempt-N.log` and
  `guest-diagnostics.txt` under `artefacts/e2e/`. Each attempt streams live,
  records its elapsed time and status, and logs bounded guest fields such as
  release, `uname`, CPU model/count, memory and `vm_guest`.
- `scripts/e2e-runner-diagnostics.sh [OUTPUT_FILE]` records bounded runner OS,
  architecture, CPU, memory, KVM device state, hypervisor and QEMU version.
  CI writes `runner-diagnostics.txt` beside the guest logs and uploads
  `artefacts/e2e/` as the E2E logs artefact.
- Diagnostic values are trimmed to 160 printable characters and must never
  include hostnames, addresses, secrets or unbounded output. Keep committed
  summaries free of sensitive host detail.
- For guest boot failures use `scripts/bhyve-test-env.sh console` and inspect
  `/var/log/nuageinit.log`; if `vm console` reports busy ports, stop the stale
  console process. If the guest becomes contaminated, destroy and recreate it
  rather than repairing production-like state by hand.

## 🧹 Cleanup and Reporting

Always leave the environment clean: run `scripts/test-env.sh teardown` for the
shared test pool, `scripts/bhyve-test-env.sh destroy` for the bhyve guest, and
`scripts/qemu-arm64-test-env.sh halt` or `destroy` for the Vagrant guest. Use
the wrapper to remove stale per-run resources only after confirming it is the
isolated test environment. Never delete unrelated datasets, jails or rules.

Report validation truthfully in the draft pull request and ticket: local unit,
race, coverage and cross-build results, which isolated FreeBSD guest or CI
path exercised E2E, and any platform coverage not run here. Link ticket and
commit evidence rather than CI workflow runs, jobs or expiring artefacts, and
update this skill if the scripts, runbook or safety rules change.

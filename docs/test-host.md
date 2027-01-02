# 🧪 FreeBSD Test Host Safety

<!-- cspell:ignore groupmod groupdel sysvshm sysvsem sysvmsg sysvipc -->

This runbook prepares the dedicated FreeBSD test host for privileged work. It
keeps the previous boot environment for rollback, confines datasets to a
file-backed `hp-test` pool, and uses a bhyve guest for disposable E2E runs.
Production datasets, the live `pf` ruleset and the host's normal SSH access are
never used for testing.

Run root bootstrap, helper repair, phase-exit automation and host teardown as
root. Run normal `harry` commands as an unprivileged operator in group `harry`
through the narrow `potter` helper service. Keep a console session open before
changing the network or `pf`.

An existing v0.1.0 test host or guest must follow the
[v0.1.0 to v0.2.0 migration guide](migration-v0.1-to-v0.2.md) before using this
runbook; the renamed scripts do not reuse old pools, anchors, configuration
paths or dataset layouts. An existing v0.2.0 host must follow the
[v0.2.0 to v0.3.0 migration guide](migration-v0.2-to-v0.3.md) for the rootless
helper, nested configuration schema, private state paths and VNET changes.

## 🎯 Scope

The host preparation has nine parts:

1. create a boot environment and record the rollback procedure;
2. upgrade to FreeBSD `14.5-RELEASE` while retaining the previous environment;
3. create the file-backed `hp-test` pool and dataset root;
4. provide a bhyve guest with its own kernel, ZFS and `pf`;
5. bootstrap the narrow root-owned `potter` helper service and add an
   unprivileged operator to group `harry`;
6. run `host-setup` as the operator so the helper owns the managed `harry`
   block in `/etc/pf.conf` and verifies SSH;
7. let the same `host-setup` run own the `harry` `devfs` ruleset block in
   `/etc/devfs.rules`;
8. confirm serial, IPMI or physical console access;
9. point the operator test configuration at `hp-test` and private `~/.harry`
   paths, never production.

`scripts/quality-checks/test-host.sh` verifies the automatable parts. Console
access and a fresh SSH session after the `pf` reload remain manual checks.

## 🧰 Prerequisites

- A dedicated FreeBSD host, not a production file server or a workstation.
- A known console path: serial console, IPMI, or physical keyboard and display.
- Root access for helper setup/repair, phase-exit automation and teardown, plus
  an unprivileged operator account in group `harry` for normal `harry`
  commands.
- A backup of `/etc/pf.conf` and any host-specific configuration.
- Enough free space for the file-backed test pool and the bhyve disk image.
- The repository checked out on the host, or a copy of `scripts/test-env.sh`,
  `scripts/quality-checks/test-host.sh`, `docs/test-host-config.yaml` and
  `internal/helper/templates/potter.yaml.in`.
- Network access to the official FreeBSD release mirror for the guest and the
  base image.

Do not start until console access works. A failed `pf` or network change can
lock out SSH.

## 💾 Boot Environment and Rollback

Create a boot environment before any upgrade or host change:

```sh
bectl list
bectl create pre-14.5
bectl list
```

`bectl list` must show both the active environment and `pre-14.5`. Keep
`pre-14.5` until the Phase 1 exit run is recorded and reviewed. Do not destroy
it during routine cleanup.

Record the rollback procedure now:

```sh
bectl activate pre-14.5
reboot
freebsd-version -kru
```

If the system does not boot normally, select `pre-14.5` from the boot loader
menu or use the console to run `bectl activate pre-14.5` from single-user mode
and reboot. If `bectl` is unavailable, use `beadm` with the same environment
names.

## ⬆️ Upgrade to 14.5-RELEASE

Apply the current security updates first, then upgrade the release branch:

```sh
freebsd-update fetch install
freebsd-update -r 14.5-RELEASE upgrade
freebsd-update install
shutdown -r now
freebsd-update install
```

After the reboot, verify all three authoritative probes:

```sh
freebsd-version -k
freebsd-version -r
freebsd-version -u
uname -K
uname -U
```

The kernel, running kernel and userland must all report `14.5-RELEASE` with an
optional `-pN` patch level. `uname -K` and `uname -U` report the numeric form
`1405000`.

Create a second boot environment for the upgraded system and activate it:

```sh
bectl create 14.5-RELEASE-clean
bectl activate 14.5-RELEASE-clean
reboot
bectl list
```

Keep `pre-14.5` as the rollback point and `14.5-RELEASE-clean` as the known-good
environment. If `/boot` is on a separate dataset, snapshot or include it in the
rollback plan before the upgrade.

## 🧪 Dedicated Test Pool

The test pool is a file-backed `md(4)` pool managed by `scripts/test-env.sh`:

```sh
scripts/test-env.sh setup
scripts/test-env.sh verify
scripts/test-env.sh status
```

The defaults are pool `hp-test`, dataset `hp-test/harry`, image
`/tmp/harry-test.img`, size `2g` and anchor `harry/test`. The
script refuses a pool that does not start with `hp-test`, a dataset outside
that pool and an anchor outside `harry/test`. It never points at a
production pool.

The pool is backed by an `md(4)` device and is not attached automatically
after a reboot. Reattach it with `mdconfig -a -t vnode -f
/tmp/harry-test.img` and `zpool import hp-test` before using it again.

Run `scripts/test-env.sh teardown` when the test environment is no longer
needed. The pool is deliberately disposable.

## 🖥️ bhyve Guest

The bhyve guest is the isolated E2E environment. It has its own kernel, ZFS and
`pf`, and its disk is a file on the host. Do not run E2E in a jail; `pf`,
`lo1` aliasing and `zpool` creation are host-level operations.

Check that bhyve is available on the host:

```sh
kldload vmm
kldstat -m vmm
command -v bhyve
sysctl hw.vmm.maxcpu
```

`/dev/vmm` is created when a VM exists; `hw.vmm.maxcpu` greater than zero is
the check before the first guest.

The lifecycle is scripted. `scripts/bhyve-test-env.sh` creates a ZFS dataset, a
private NAT switch, the `pf` NAT rules and the guest, then starts it:

```sh
scripts/bhyve-test-env.sh create
scripts/bhyve-test-env.sh status
scripts/bhyve-test-env.sh console
scripts/bhyve-test-env.sh e2e
scripts/bhyve-test-env.sh stop
scripts/bhyve-test-env.sh start
scripts/bhyve-test-env.sh destroy
```

The defaults are VM `freebsd145`, switch `test` at `10.1.10.1/24`, guest
`10.1.10.10`, ZFS dataset `<boot-pool>/vm` mounted at `/vm`, 2 vCPUs, 2G memory
and the official FreeBSD 14.5 `BASIC-CLOUDINIT` ZFS VM image. The script
requires `pf` to be enabled with the `harry` anchor already present.

`create` generates cloud-init network configuration and user data, injects the
SSH public key from `/root/.ssh/id_ed25519` (the key is generated if missing),
creates the guest and waits for SSH. The guest uses `nuageinit`; its first-boot
log is `/var/log/nuageinit.log`. Override the key with `HP_VM_SSH_KEY` and the
resolver with `HP_VM_DNS`; otherwise the resolver is taken from the host's
`/etc/resolv.conf`.

`e2e` waits for SSH, installs `git go127 ca_root_nss` when they are missing,
clones or updates the repository at `/root/harry` to the host
repository's current branch (override with `HP_VM_REPO_REF`), builds the CLI
and runs `scripts/e2e.sh`. `stop` and `start` preserve the configured guest.
`destroy` waits for shutdown, falls back to `vm poweroff -f`, deletes the guest
and keeps the switch and dataset; the next `create` provisions a fresh guest
automatically.

If cloud-init or SSH does not come up, attach with `console` and inspect
`/var/log/nuageinit.log`. The FreeBSD 14.5 `nuageinit` does not apply the
`routes:` form generated by `vm-bhyve` and may not update `/etc/resolv.conf`;
the script adds cloud-init `runcmd` entries for `resolvconf -u`, `defaultrouter`,
`service routing restart`, copying `/home/freebsd/.ssh/authorized_keys` to
`/root/.ssh/authorized_keys`, setting `PermitRootLogin prohibit-password` and
restarting `sshd`. `e2e` rechecks the route and resolver before installing
packages. `create` prints its SSH wait progress and fails after
`HP_VM_SSH_TIMEOUT` seconds. A recreated guest has a new SSH host key; the
script ignores `known_hosts` for the disposable guest. For interactive SSH,
remove the stale entry with `ssh-keygen -R 10.1.10.10`.

The console can be detached with `~`, then `+`, then `Ctrl-D`. If `vm console`
reports `all ports busy`, a previous console process still holds the nmdm
device; find it with:

```sh
ps -ax | grep -E '[c]u |[v]m console'
```

Exit or kill that process before attaching again. If you need to run the
suite manually on the console:

```sh
cd /root/harry
make build
HP_E2E=1 scripts/e2e.sh
```

A failed attempt is retried once by `scripts/e2e.sh`, except a timed-out suite
is not retried; each attempt streams live, logs its elapsed duration in seconds
and is still retained under `artefacts/e2e/`. Documented shell examples each
have a 3-minute timeout, kill their process group on expiry and log their
elapsed time alongside file, line, heading and command context.

The wrapper records bounded guest diagnostics to
`artefacts/e2e/guest-diagnostics.txt` and the start of every attempt log:
`freebsd_version`, `uname`, `cpu_model`, `cpu_count`, `memory_bytes` and
`vm_guest` (`kvm` means accelerated; `qemu`, `generic` or `unavailable`
indicates emulation or an unreadable probe). CI records
`artefacts/e2e/runner-diagnostics.txt` before booting the guest with
`runner_os`, `runner_arch`, `runner_cpu_model`, `runner_cpu_count`,
`runner_memory_bytes`, `runner_kvm_device` (`present_read_write`,
`present_unusable` or `absent`), `runner_hypervisor` and
`runner_qemu_version`; when available those lines are echoed into each attempt
log. Values are bounded to 160 printable characters and omit hostnames,
addresses and secrets.

The harness pulls `base.txz` once per run and clones that seed image for each
scenario environment. The suite covers the Phase 1 lifecycle and port flows,
the Phase 2 build, cache, directive, failure and recovery scenarios, and the
Phase 3 lifecycle, observability, structured-output, volume and mount, limit,
jail-to-image, runtime-directive, prune and build-progress scenarios, including
failure cleanup and residue checks. `HP_E2E_TIMEOUT` overrides the 15-minute
Go test timeout. The script also removes stale E2E pools, `md` devices, anchors,
seed directories and loopback interfaces left by a timed-out attempt.
`scripts/test-env.sh teardown` only manages the shared `hp-test` pool, not the
per-run E2E resources. The guest is disposable: destroy it and recreate it if
the platform is contaminated.

### 💻 Local QEMU arm64 guest

On arm64 development hosts with QEMU, Vagrant and the `vagrant-qemu` provider,
`scripts/qemu-arm64-test-env.sh` builds a reproducible FreeBSD 14.5 arm64 box
from the pinned official `BASIC-CLOUDINIT` cloud image and manages a disposable
guest. The verified Apple Silicon and Windows arm64 QEMU+Vagrant environments
are the fallback arm64 verification hosts when a native arm64/Graviton host is
unavailable. The runner is a local development and arm64 verification enabler;
it is not a replacement for the identical amd64/arm64 exit checklist and
side-by-side report recorded in the
[Phase 2 exit report](../specs/002-declarative-builds/quickstart.md#-phase-2-exit-report).

Prerequisites are `vagrant`, `vagrant-qemu`, `qemu-img`,
`qemu-system-aarch64`, `curl`, `xz`, `tar` and an ISO tool (`hdiutil` on an
Apple Silicon host, or `genisoimage`, `mkisofs` or `xorriso` on Linux and
Windows hosts). Allow several gigabytes for the cached source image, box
archive and installed Vagrant box. The script actions are:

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

- `box` downloads the pinned
  `FreeBSD-14.5-RELEASE-arm64-aarch64-BASIC-CLOUDINIT-ufs.qcow2.xz` image,
  verifies the official archive SHA256
  `8c0309f7aaa69674c3e657eb4d4642d5eef816094aea3c7c0b0b505a7049f0ca` and the
  unpacked base image SHA256
  `a632f2d9c3648a12cbc9ab93292a387b1ad11e3078cec75b003bc92884f3c7b3`,
  creates a cloud-init seed ISO, boots the base image once and packages the
  reusable `freebsd-14.5-arm64` Vagrant box. It writes provenance (source URL,
  checksums, box size and SHA256, host and build time) to
  `~/.harry/qemu-arm64/provenance.txt`; pass `--force` to rebuild an
  existing box.
- `up` boots a disposable VM from the box with a 20 GiB primary disk and runs
  `provision`. Provisioning grows the guest GPT partition and root filesystem,
  installs `sudo` with passwordless access for the `vagrant` user and installs
  `rsync`, verifies `sudo -n id`, selects the first non-loopback guest network
  interface (normally `vtnet0`), and writes a test-host configuration with that
  `network.published-interface` to `~/.harry/qemu-arm64/test-host.yaml` and
  `/home/vagrant/test-host.yaml`.
- `reset` destroys the VM and boots a fresh one from the reusable box.
  `vagrant-qemu` does not implement snapshots; destroy and recreate is the
  clean reset path.
- Environment overrides include `HP_QEMU_WORKDIR`, `HP_QEMU_BOX`,
  `HP_QEMU_DISK_SIZE`, `HP_QEMU_SSH_PORT`, `HP_QEMU_MEMORY`, `HP_QEMU_SMP`,
  `HP_QEMU_IMAGE_URL` (checksums still enforced), `HP_QEMU_BOX_SSH_PORT`,
  `HP_QEMU_ARCH`, `HP_QEMU_MACHINE`, `HP_QEMU_CPU`, `HP_QEMU_BIN`,
  `HP_QEMU_DIR`, `HP_QEMU_NO_DAEMONIZE`, `HP_QEMU_CONTROL_PORT` and
  `HP_QEMU_DEBUG_PORT`.

After `up` or `reset`, the guest is a minimal base image. Install `go127` and
`ca_root_nss` (`pkg install -y go127 ca_root_nss` with
`/usr/local/go127/bin` on `PATH`) and copy or clone the repository into the
guest before running `make build`, `scripts/e2e.sh` or `scripts/phase-exit.sh`.
`scripts/phase-exit.sh prepare` writes the test configuration in the guest as
root.

#### 🪟 Windows arm64 host

Windows 11 arm64 can run the same POSIX runner from Git Bash or MSYS2 against
a QEMU Windows-on-ARM build with WHPX enabled. The runner detects MSYS/Git
Bash, selects `arch=aarch64`, `machine=virt,highmem=on,accel=whpx`,
`cpu=host`, `no_daemonize=1` and TCP monitor/serial ports, converts the work
directory, base-image and seed-ISO paths to Windows paths for Vagrant and
QEMU, and locates the QEMU firmware directory next to `qemu-img`. It passes
POSIX paths to MSYS2 `xorriso` when building the cloud-init seed ISO, and the
cloud-init configuration disables `firstboot_freebsd_update` so WHPX guests
reach SSH without the first-boot update reboot. Override the defaults with
`HP_QEMU_ARCH`, `HP_QEMU_MACHINE`, `HP_QEMU_CPU`, `HP_QEMU_BIN`,
`HP_QEMU_DIR`, `HP_QEMU_NO_DAEMONIZE`, `HP_QEMU_CONTROL_PORT` and
`HP_QEMU_DEBUG_PORT`.

Prerequisites on Windows arm64 are Windows 11 24H2 or later with the April
2025 optional or May 2025 security updates, the Windows Hypervisor Platform
feature enabled, a QEMU Windows-on-ARM build that reports `whpx` as an
accelerator, Vagrant 2.4.3 or newer with `vagrant-qemu` 0.8.0, and Git Bash or
MSYS2 with `curl`, `xz`, `tar`, `sha256sum` and an ISO tool (`genisoimage`,
`mkisofs` or `xorriso`) on `PATH`. Vagrant and Git Bash run under x64 emulation
on arm64 Windows while QEMU, WHPX and the guest are native arm64; set
`HP_QEMU_BIN` to the `qemu-system-aarch64.exe` path if it is not found
automatically. Provenance reads the machine architecture from the Windows
environment rather than the emulated Git Bash process.

Windows 11 arm64 with native QEMU WHPX is verified by the checked-in runner:
the box built with `accel=whpx` provenance, the FreeBSD 14.5-RELEASE arm64 guest
booted, provisioned and reset cleanly, `scripts/test-env.sh` passed, and the
full Phase 2 E2E suite passed on attempt 1 in 677.637s (894s wall time
including setup and build). Because first-boot `freebsd-update` is disabled for
WHPX boots, the guest reports `14.5-RELEASE` (p0), which `test-host.sh`
accepts alongside `14.5-RELEASE-pN`; see the
[HP-081 spike page](./spikes/hp-081.md).

Supported host matrix:

| Host | Status | Notes |
| :--- | :--- | :--- |
| Apple Silicon arm64 host with QEMU HVF and `vagrant-qemu` 0.8.0 | Verified | Boot, clean reset, SSH/scp/rsync/root provisioning, `scripts/test-env.sh`, ZFS, `jail`, `pf`, `lo1`, manual `harry` and the full Phase 2 E2E suite passed in 4m16s; see the [HP-081 spike page](./spikes/hp-081.md). |
| Linux hosts | Not in the supported matrix | No Linux host test was run in the spike; use a native arm64/Graviton host for arm64 verification when available, otherwise fall back to the verified Apple Silicon or Windows arm64 QEMU hosts. |
| Windows arm64 hosts with QEMU WHPX (native) | Verified | Box build and provenance, clean boot and reset, SSH/rsync/root provisioning, `scripts/test-env.sh` and the full Phase 2 E2E suite passed on attempt 1 in 677.637s (894s wall time); WSL2/Prism was not pursued because of performance; see the [HP-081 spike page](./spikes/hp-081.md). |
| FreeBSD hosts | Not in the supported matrix | QEMU+Vagrant on a FreeBSD host was not tested; use the bhyve guest workflow above for local FreeBSD E2E, and fall back to the verified Apple Silicon or Windows arm64 QEMU hosts for arm64 verification when a native arm64 FreeBSD/Graviton host is unavailable. |

The runner is functional-parity evidence on the verified Apple Silicon and
Windows arm64 hosts, not a performance or timing claim. The desktop host is not
a supported runtime or test platform.

## 🔥 pf Anchor and SSH

`host-setup` owns the delimited managed block in `/etc/pf.conf`. It inserts
these lines before the first filter rule and preserves every unrelated line:

```pf
# BEGIN harry
nat-anchor "harry/*"
rdr-anchor "harry/*"
anchor "harry/*"
# END harry
```

On the first change it keeps one retained `/etc/pf.conf.pre-harry`
backup, writes a candidate, validates it with `pfctl -nf`, atomically replaces
the file, reloads with `pfctl -f` and restores the backup if validation or
reload fails. By default it displays the exact plan and asks for confirmation,
including with `--dry-run`; non-TTY input without `-y`/`--yes` refuses with no
changes, and `--dry-run` never writes files. If both exact anchor lines already
exist outside the managed block it accepts them unchanged; partial or duplicate
anchors are refused without edits. Every other command never edits
`/etc/pf.conf`, and all `pf` rules stay inside the `harry` anchor.

Keep the console session open. Review the plan and apply it:

```sh
harry --config ~/.harry/test-host.yaml host-setup --dry-run
harry --config ~/.harry/test-host.yaml host-setup
```

From a second terminal, open a new SSH session and verify that it still works.
Then verify the anchor:

```sh
pfctl -sA
pfctl -sn
pfctl -sr
```

`pfctl -sA` must list `harry`, `pfctl -sn` must show
`nat-anchor "harry/*"` and `rdr-anchor "harry/*"`, and `pfctl -sr` must show
`anchor "harry/*"`. External VNET networks add NAT/pass rules in
`harry/net-<networkID>`, while per-jail redirects stay in
`harry/<jailID>`. If SSH fails, use the console to restore
`/etc/pf.conf.pre-harry` and reload `pf`:

```sh
cp -p /etc/pf.conf.pre-harry /etc/pf.conf
pfctl -nf /etc/pf.conf
pfctl -f /etc/pf.conf
```

If no backup exists because `/etc/pf.conf` was created from absence, remove
that managed file instead of restoring a backup.

## 🧱 devfs Ruleset

Every jail uses the `harry` `devfs` ruleset, and `host-setup` owns its
delimited block in `/etc/devfs.rules`:

```conf
# BEGIN harry
[harry=10]
add include $devfsrules_hide_all
add include $devfsrules_unhide_basic
add include $devfsrules_unhide_login
# END harry
```

`host-setup` reuses an existing `[harry=N]` set or chooses the lowest
unused ruleset number starting at `10`, keeps one retained
`/etc/devfs.rules.pre-harry` backup before its first change, writes the
managed block atomically and reloads `devfs`. A second run makes no changes;
neither `host-setup` nor any other command rewrites unrelated lines.

`service devfs restart` loads the numbered ruleset and jails reference the
numeric id. To roll back, restore `/etc/devfs.rules.pre-harry` if it exists,
otherwise remove the managed block (or the file if it was created from
absence), and run `service devfs restart`.

## 🖨️ Console Access

Confirm the console path before the upgrade and again after the `pf` reload:

- serial console: record the device and baud rate;
- IPMI or remote management: record the address and credentials location;
- physical: confirm the keyboard and display are available.

The checker cannot verify console access. Record the method and the last
successful test in the ticket.

## 🔐 Helper Bootstrap and Operator Access

Create or choose a dedicated unprivileged operator. Bootstrap the helper as
root from a trusted checkout:

```sh
harry helper setup --dry-run
harry helper setup -y
service potter status
ls -l /var/run/harry/potter.sock
test "$(stat -f '%Sp:%Su:%Sg' /var/run/harry/potter.sock)" = "srw-rw----:root:harry"
pw groupmod harry -m <operator>
```

`helper setup` is idempotent and creates or repairs the `harry` group,
`/usr/local/etc/harry/potter.yaml` (`0600`), `/var/db/potter/` (`0700`),
`/var/run/harry/jails/` (`0700`), `/usr/local/etc/rc.d/potter`,
`/etc/rc.conf.d/potter` and the managed dataset roots in policy. On a
disposable test host, ensure policy `managed.datasets` includes `hp-test/harry`
instead of a production dataset, `managed.published_interfaces` names the host
NIC, and `managed.runtime_dirs` includes the operator's private `.harry` parent
so helper-backed `host-setup` can validate the state directory. Never add a
production dataset or unrelated host path. Re-run `helper setup --dry-run` and
restart `service potter` after deliberate policy edits. Use
`harry helper repair --dry-run`/`-y` (root only) for explicit reconciliation of
ownership, leases, journals, interfaces, bridges, anchors and datasets; normal
commands never call it automatically.

The helper is the only background service: a narrow foreground
`harry helper serve` process that rc.d starts through `/usr/sbin/daemon`. There
is no general-purpose container daemon, remote API or observability collector.
Keep the console open while changing `pf` or network policy.

## ⚙️ Test Configuration

As the operator, create private directories and copy the example configuration:

```sh
install -d -m 0700 ~/.harry ~/.harry/state ~/.harry/logs
cp docs/test-host-config.yaml ~/.harry/test-host.yaml
```

Adjust `network.published-interface` to the host NIC used by `pf` redirects
and VNET outbound NAT, and `network.jail.cidr` if `10.0.0.0/24` overlaps the
LAN. Keep the dataset on `hp-test` and the state/log paths operator-private:

```yaml
paths:
  state: ~/.harry/state
  log: ~/.harry/logs
zfs:
  dataset: hp-test/harry
network:
  jail:
    interface: lo1
    cidr: 10.0.0.0/24
  published-interface: em0
```

Use the test configuration explicitly as the operator in group `harry`:

```sh
harry --config ~/.harry/test-host.yaml host-setup --dry-run
harry --config ~/.harry/test-host.yaml host-setup
harry --config ~/.harry/test-host.yaml pull freebsd:14.5-RELEASE
```

`host-setup` runs through the helper, shows the exact plan and asks for
confirmation by default (even with `--dry-run`); pass `-y`/`--yes` to skip
prompts in non-interactive runs. `--dry-run` never writes files. Normal
commands fail closed if the helper is stopped, unauthorised or incompatible;
there is no automatic root fallback or service start.

Never copy the test configuration over the production
`~/.harry/config.yaml`.

## ✅ Verification

Run the read-only host checker as root:

```sh
HP_TEST_CONFIG=/home/<operator>/.harry/test-host.yaml scripts/quality-checks/test-host.sh
```

The checker verifies:

- FreeBSD `14.5-RELEASE` on the kernel, running kernel and userland;
- at least two boot environments, including the rollback environment;
- the `hp-test` pool is file-backed and contains `hp-test/harry`;
- on amd64 hosts, bhyve is available (`vmm`, `bhyve` and `hw.vmm.maxcpu`
  greater than zero; `/dev/vmm` appears while a VM exists); arm64 hosts report
  that bhyve is not checked because bhyve guests require an amd64 host;
- the `harry` anchor, `nat-anchor` and `rdr-anchor` are active;
- the `harry` `devfs` ruleset is defined in `/etc/devfs.rules`;
- `sshd` is running and listening;
- the root helper policy exists, the `potter` service is running and
  `/var/run/harry/potter.sock` is `root:harry` with mode `0660`;
- the test configuration points at `hp-test` and operator-private
  `.harry/state` and `.harry/logs` paths.

It prints a pass or fail line for each check and exits non-zero on failure. Save
the output in the ticket. Console access and a fresh SSH session remain manual
checks.

## 🚦 Phase-Exit Hardware Run

The scripted cycle below records the historical Phase 1–3 root-oriented exit
flow and remains valid against its retained v0.2.0 configuration. Phase 4
extends the automated E2E suite with the rootless helper, VNET, capability,
package-bootstrap and live-output scenarios; use the
[Phase 4 quickstart](../specs/004-rootless-virtual-networking/quickstart.md)
and E2E suite for Phase 4 validation until the scripted Phase 4 clean-host
cycle is recorded.

Run the operator flow once directly on the pinned host after the checker
passes. Use the test configuration and the disposable `hp-test` pool, never the
production configuration. Start with no jails or images under `hp-test/harry`
and no clean test state in the configured private state paths; clean only
leftover test resources before starting.

The cycle is scripted with `scripts/phase-exit.sh`:

```mermaid
flowchart LR
  Prepare[prepare validates config] --> Run[run executes host-setup and Phase 1-3 checks]
  Run --> Reboot[reboot guest or host]
  Reboot --> Resume[resume reconciles after reboot]
  Resume --> Clean[clean tears down and checks residue]
```

```sh
scripts/phase-exit.sh prepare
scripts/phase-exit.sh run
# after it prints the reboot instruction:
shutdown -r now
# after SSH returns:
scripts/phase-exit.sh resume
scripts/phase-exit.sh clean
```

`prepare` writes and validates `~/.harry/test-host.yaml` from
`docs/test-host-config.yaml` with `network.published-interface` set to the
default-route NIC. It does not edit `/etc/pf.conf` or `/etc/devfs.rules`: during `run`,
`host-setup -y` owns those managed blocks (with retained backups, `pfctl -nf`
validation, rollback and confirmation rules) alongside the datasets and
loopback setup, then a second run verifies idempotence. `prepare` logs to its
own `prepare-*` directory.

`run` performs the Phase 1 host, image, lifecycle and port checks, the Phase 2
build flow and the Phase 3 operational parity flow below before preparing the
reboot; `resume` verifies the base image and empty `images`, `jails`, `layers`,
`build` and volume datasets after reboot. Every `prepare`, `run` and `resume`
transcript records the `uname -m`
architecture and `freebsd-version -kru` release, records the branch and commit
when the checkout includes Git metadata, and writes the same values to the run
`meta` file so the retained transcripts can be compared across architectures.

The complete clean-host Phase 2 exit for each architecture has two independent
passes, each starting from a clean host or a freshly reset disposable guest:

1. Run the automated E2E suite from the repository root:

   ```sh
   make build
   HP_E2E=1 scripts/e2e.sh
   ```

   The suite exercises the full Phase 2 matrix, including failure injection at
   working clones, apply, snapshots, rename, publish, build-jail start,
   resolver/network, host-setup rollback and interrupted-build recovery. The
   harness resets `/etc/pf.conf` to its own permissive baseline before testing
   `host-setup`, so run it as a separate clean-host pass rather than during a
   `phase-exit.sh` run.
2. Run the scripted hardware and lifecycle cycle above (`prepare`, `run`,
   reboot, `resume`, `clean`).

The same commands run unchanged on the pinned FreeBSD 14.5 `amd64` host and on
a FreeBSD 14.5 `arm64` environment (native or emulated): record the
environment, hypervisor or emulator, patch level, commands, outputs, exit
codes and expected architecture-specific differences (`uname -m`, base archive
checksum/digest and package paths) side by side in the
[Phase 2 exit report](../specs/002-declarative-builds/quickstart.md#-phase-2-exit-report),
and do not claim parity for any unverified item. `host-setup` owns every managed
host prerequisite in both runs; `prepare` never edits `/etc/pf.conf` or
`/etc/devfs.rules`.

### 🧭 Phase 3 validation

The automated E2E suite also covers the complete Phase 3 surface: lifecycle
commands and `STOPSIGNAL` handling, logs, stats, events, system overview,
structured table/JSON/template output, volumes and mounts, resource limits and
updates, jail-to-image commit/diff/export/import, runtime directives, image,
system and volume pruning, and live build progress with quiet and all progress
modes. The operator validation flow, expected output, failure cases and
evidence checklist are maintained in the
[Phase 3 quickstart](../specs/003-operational-parity/quickstart.md).

`scripts/phase-exit.sh` now runs the Phase 3 build-output, lifecycle,
observability, volume/mount, jail-to-image, runtime-directive and pruning
scenarios after the Phase 2 build checks, then verifies post-reboot
reconciliation and full teardown. The historical clean-host pass above remains
the Phase 2 exit evidence. The complete clean-host Phase 3 exit uses two
independent passes from a freshly reset guest: the automated E2E suite, then
the scripted `prepare`/`run`/reboot/`resume`/`clean` cycle. Prepare the clean
baseline with `pf_enable=YES`, `/etc/pf.conf` set to `pass all`, ZFS root with a
retained rollback boot environment, and `kern.racct.enable=1` in
`/boot/loader.conf` so memory/CPU/process limits are exercised as well as
`cpuset`. The identical clean-host Phase 3 `amd64`/`arm64` runs, environment
details, results and any unverified item are recorded in the
[Phase 3 exit report](../specs/003-operational-parity/quickstart.md#-phase-3-exit-report).

### 🧭 Phase 4 validation

The automated E2E suite also covers Phase 4: helper setup/idempotence and
fail-closed recovery, peer authentication and path confinement, configuration
migration diagnostics, VNET network lifecycle/IPAM/NAT/pf and residue, typed
private-namespace capabilities, build-jail VNET/package bootstrap and live
build `RUN` output across terminal, plain, rawjson, quiet, cache-hit, failure,
cancellation, closed-stdout and helper-disconnect cases. Follow the
[Phase 4 quickstart](../specs/004-rootless-virtual-networking/quickstart.md)
for the rootless helper, VNET, capability, package-bootstrap and live-output
operator flow. Root helper setup/repair and teardown run as root; normal
commands run as the unprivileged operator in group `harry`, with private state
and logs under that operator's `~/.harry/state` and `~/.harry/logs`.

When using the local QEMU arm64 guest, run
`scripts/qemu-arm64-test-env.sh reset` before each clean pass so the E2E suite
and the phase-exit cycle each start from a fresh disposable guest. Copy or
clone the repository and install the guest toolchain as described for E2E, then
run the same commands from the repository root inside the guest. The Apple
Silicon QEMU HVF and Windows arm64 QEMU WHPX hosts are the fallback arm64
verification environments when no native arm64/Graviton host is available.

Set `HP_EXIT_ROLLBACK_BE=<dated rollback environment>` if the script cannot
auto-detect it. `run` checks the repository, builds the CLI, resets any partial
previous run, runs the checker, runs the pre-reboot flow and prompts for the
second LAN host fetch. After a failure, fix the cause and rerun
`scripts/phase-exit.sh run`; it resets the test state and starts over.
Transcripts are written under `artefacts/phase-exit/`. The manual commands
below document what the script performs and remain available for recovery.

On the host, the manual procedure is:

```sh
cd ~/harry
make build
harry=bin/harry
cfg=~/.harry/test-host.yaml
freebsd-version -kru
uname -K -U -m
```

Save the checker output from the Verification section. An expected host is
`14.5-RELEASE-p5` on `amd64` or `arm64`.

### 🛠️ Host setup and image

```sh
$harry --config "$cfg" host-setup --dry-run
$harry --config "$cfg" host-setup
$harry --config "$cfg" host-setup
ifconfig lo1
pfctl -sA

$harry --config "$cfg" pull freebsd:14.5-RELEASE
$harry --config "$cfg" images
zfs list -t snapshot -o name
```

Use the image dataset path printed by `pull`:

```sh
zfs get -H -o value harry:identity <image-dataset>
zfs get -H -o value harry:encoding <image-dataset>
$harry --config "$cfg" pull freebsd:14.5-RELEASE
```

Expected: the dry run lists the missing datasets (including `layers` and
`build`), data directory, loopback and managed `pf.conf`/`devfs.rules` changes
and writes nothing; the first real run creates them, validates and reloads
`pf.conf` and `devfs`, keeps the `.pre-harry` backups, and exits `0`; the
second run prints no `change:` lines and exits `0` (SC-005); `lo1` shows the
configured block; `pfctl -sA` lists `harry`; the pull prints the
identity and dataset, `@base` exists, the identity is canonical, the encoding
is `1`, and the repeated pull prints the same output without changing state.
This accepts `14.5-RELEASE-p5` on real hardware (SC-009).

### 🏗️ Phase 2 build flow

The script exercises the Phase 2 build surface before the lifecycle checks,
using the fixtures under `e2e/testdata/phase2/`. The commands below document
that flow for recovery or a manual run:

```sh
init_dir=/tmp/hp-phase2-init
rm -rf "$init_dir"
mkdir -p "$init_dir"
(cd "$init_dir" && "$harry" --config "$cfg" init)
(cd "$init_dir" && "$harry" --config "$cfg" init) || echo "refused existing Jailfile"
(cd "$init_dir" && "$harry" --config "$cfg" init --force)

$harry --config "$cfg" build -t phase2-exit:selection e2e/testdata/phase2/selection/precedence
$harry --config "$cfg" rmi phase2-exit:selection
$harry --config "$cfg" build -t phase2-exit:explicit \
  -f e2e/testdata/phase2/selection/explicit/custom.docker e2e/testdata/phase2/selection/explicit
$harry --config "$cfg" rmi phase2-exit:explicit
$harry --config "$cfg" build -t phase2-exit:strict --strict-docker-mode \
  e2e/testdata/phase2/selection/precedence
$harry --config "$cfg" rmi phase2-exit:strict
$harry --config "$cfg" build -t phase2-exit:conflict --strict-docker-mode --strict-bsd-mode \
  e2e/testdata/phase2/selection/precedence || echo "conflicting mode flags rejected"

ctx=/tmp/hp-phase2-context
rm -rf "$ctx"
cp -R e2e/testdata/phase2/context "$ctx"
$harry --config "$cfg" build -t phase2-exit:app "$ctx"
$harry --config "$cfg" build -t phase2-exit:app "$ctx"
printf 'ignored change\n' >> "$ctx/payload/app.tmp"
$harry --config "$cfg" build -t phase2-exit:app "$ctx"
printf 'changed\n' > "$ctx/files/a.txt"
$harry --config "$cfg" build -t phase2-exit:app-v2 "$ctx"
$harry --config "$cfg" build --no-cache -t phase2-exit:app-v2 "$ctx"
$harry --config "$cfg" tag phase2-exit:app-v2 phase2-exit:alias
$harry --config "$cfg" history phase2-exit:app-v2
$harry --config "$cfg" run -i --name phase2-exit-app phase2-exit:app-v2
$harry --config "$cfg" rm phase2-exit-app
$harry --config "$cfg" rmi phase2-exit:alias
$harry --config "$cfg" rmi phase2-exit:app-v2
$harry --config "$cfg" rmi phase2-exit:app

$harry --config "$cfg" build -t phase2-exit:directives e2e/testdata/phase2/deferred
$harry --config "$cfg" inspect --format json phase2-exit:directives
$harry --config "$cfg" rmi phase2-exit:directives
$harry --config "$cfg" build -t phase2-exit:phase6 e2e/testdata/phase2/invalid/phase6 || echo "Phase 6 rejected"
$harry --config "$cfg" build -t phase2-exit:fail e2e/testdata/phase2/failure/run-only || echo "failed RUN rejected"

printf 'HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok' > /tmp/hp-phase2-probe.txt
nc -4 -l 18999 < /tmp/hp-phase2-probe.txt &
probe_pid=$!
$harry --config "$cfg" build -t phase2-exit:network e2e/testdata/phase2/network
kill "$probe_pid" 2>/dev/null || true
$harry --config "$cfg" build -t phase2-exit:network e2e/testdata/phase2/network
$harry --config "$cfg" rmi phase2-exit:network
rm -f /tmp/hp-phase2-probe.txt

$harry --config "$cfg" build -t phase2-exit:web e2e/testdata/phase2/web
$harry --config "$cfg" run -d --name phase2-exit-web -p 8081:80 phase2-exit:web
fetch -q -o - http://127.0.0.1:8081/
$harry --config "$cfg" ps
$harry --config "$cfg" exec phase2-exit-web /bin/sh -c 'test -x /usr/local/bin/server.sh && echo ok'
$harry --config "$cfg" stop phase2-exit-web
fetch -q -o - http://127.0.0.1:8081/ || echo "closed on host"
$harry --config "$cfg" rm phase2-exit-web
$harry --config "$cfg" rmi phase2-exit:web
zfs list -H -o name -r hp-test/harry/layers
zfs list -H -o name -r hp-test/harry/build
rm -rf "$ctx" "$init_dir"
```

Expected:

- `init` writes the starter `Jailfile`, refuses a second run and replaces it
  with `--force`; discovery selects `Jailfile` in BSD mode, explicit
  `custom.docker` and `--strict-docker-mode` select strict Docker mode, and the
  conflicting mode flags fail before mutation.
- The context build applies the `COPY`/`ADD` modifiers, `WORKDIR`, `USER`,
  `SHELL`, `ENV`, `LABEL` and `MAINTAINER`; repeat and excluded-file changes
  keep the identity, changing `files/a.txt` changes the digest while earlier
  layers stay reusable, and `--no-cache` reuses an identical immutable layer.
- `tag` aliases share layers, `history` shows the ordered chain with
  `ENV <redacted>` and no secret value, and the built image prints
  `1:1:/opt/app:/opt/app:yes` under its custom shell, working directory, user
  and environment. Removing the alias leaves the image usable; removing both
  tags leaves no layer datasets below `hp-test/harry/layers`.
- The runtime-directive fixture builds `VOLUME`, `STOPSIGNAL` and
  `HEALTHCHECK` metadata without deferred warnings; inspection exposes the
  metadata. Phase 6 syntax and the failing network `RUN` exit non-zero without
  an image, layer, build jail, config or lease residue.
- The local probe build succeeds on a cache miss and its repeat succeeds as a
  cache hit with the probe stopped; `/etc/resolv.conf` is unchanged afterwards.
- The built web image publishes `8081->80/tcp`, returns `ok` from the host,
  runs `exec`, closes the port on `stop`, and leaves no jail, tag, layer or
  working dataset after `rm`/`rmi`. `builds.json` has no active transaction and
  `ps -a` lists no `hp-build-` jail. Replace `8081` with `HP_EXIT_PORT+1` if
  the default port is overridden.

### 🧭 Phase 3 operational flow

After the Phase 2 build checks, the script exercises the Phase 3 surface with
`e2e/testdata/phase3/output` and `e2e/testdata/directives/parent`:

- **Build progress and modes**: plain cache miss, cache hit, `--no-cache`
  rebuild, warning and redacted `ENV` output; quiet identity-only output taking
  precedence over `--progress rawjson`; JSON object records for plan, cache,
  step, warning and result; `auto`/`tty` non-terminal plain fallback; and
  invalid `--progress` rejection before image mutation.
- **Lifecycle and output**: `create` with limits, `start`, `pause`, `unpause`,
  `rename`, `cp`, `top`, `ps --format json`, `inspect --format json`, `update`,
  invalid-limit rejection preserving state, `restart`, `stop`, `rm`, `wait`,
  `kill` and `jail prune`, including clone, address and state removal.
- **Observability**: captured logs with timestamp/detail filters, `stats
  --no-stream --format json`, `system df --verbose`, `system info --format json`
  and `system events --since 1m --format json`.
- **Volumes, mounts and directives**: named volume create/inspect, read-only
  bind mount and write refusal, in-use `volume rm` protection,
  `--volumes-from` inheritance, `volume prune --all --force`, anonymous
  image-`VOLUME` mounts and `VOLUME`/`STOPSIGNAL`/`HEALTHCHECK` inspection.
- **Jail-to-image transfer**: `diff`, `commit`, history, running the committed
  image, `export -o`, `import`, imported history/run and cleanup of jobs,
  layers and working datasets with the exported archive kept only in the
  transcript directory.
- **Pruning**: label-filtered `image prune --all --force`, combined
  `system prune --force --volumes` removing a stopped jail and reporting
  reclaimed space, volume pruning, `rmi` cleanup and final no-residue checks.

Expected results match the Phase 2 checks: every successful command exits `0`
with the stated output, expected redactions hold, rejected operations fail
non-zero before mutation, running and in-use resources remain protected, and
no image, tag, layer, build, jail, volume, address, config or state residue
remains. The full operator flow and expected outcomes are in the
[Phase 3 quickstart](../specs/003-operational-parity/quickstart.md). The
scripted flow accepts `HP_EXIT_LAN_CONFIRMED=1` for an isolated QEMU guest when
no second LAN host is available and detects `kern.racct.enable` so memory
limits are verified when RACCT is enabled while `cpuset` limits are always
exercised. On a guest without Go or git, supply a prebuilt CLI at `bin/harry`
or via `HP_EXIT_CLI` and set `HP_EXIT_SKIP_BUILD=1`.

### 🚀 Lifecycle

```sh
$harry --config "$cfg" run -d --name demo freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
$harry --config "$cfg" ps
$harry --config "$cfg" exec demo /bin/sh -c 'exit 7'; echo $?
$harry --config "$cfg" run -d --name oneshot freebsd:14.5-RELEASE /bin/sh -c 'exit 3'
$harry --config "$cfg" ps -a
$harry --config "$cfg" rm oneshot

printf 'hello\n' | $harry --config "$cfg" run -i --name interactive \
  freebsd:14.5-RELEASE /bin/sh -c 'read line; echo $line; exit 5'; echo $?
$harry --config "$cfg" rm interactive

$harry --config "$cfg" run -d --name rc --runtime rc freebsd:14.5-RELEASE
$harry --config "$cfg" exec rc /usr/sbin/sysrc -f /etc/rc.conf cron_enable=YES
$harry --config "$cfg" exec rc /usr/sbin/service cron status
jexec rc /bin/ps -ax | grep cron
$harry --config "$cfg" stop rc
$harry --config "$cfg" rm rc

$harry --config "$cfg" rm demo
$harry --config "$cfg" stop demo
$harry --config "$cfg" exec demo /bin/sh -c 'true'
$harry --config "$cfg" rm demo
$harry --config "$cfg" rm demo
```

Expected: `demo` has an id, is listed running with an address, and `exit 7`
returns `7`; `oneshot` reports `exited (3)` in `ps -a`; the interactive run
prints `hello` and returns `5`; the run-control jail shows `cron` running and
stops cleanly; `rm demo` refuses while running and names `stop`; `exec` on the
stopped jail fails; the second `rm demo` reports not found and exits non-zero.

### 🌐 Published port and LAN path

Save the main rulesets before publishing:

```sh
pfctl -sr > /tmp/hp-pf-sr-before
pfctl -sn > /tmp/hp-pf-sn-before
id=$($harry --config "$cfg" run -d --name web -p 8080:80 freebsd:14.5-RELEASE \
  /bin/sh -c 'while true; do printf "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok" | /usr/bin/nc -4 -l 80; done')
ext=$(awk '/^[[:space:]]+published-interface:/ {print $2}' "$cfg")
host_ip=$(ifconfig "$ext" | awk '/inet / {print $2}')
printf 'host: http://127.0.0.1:8080/  LAN: http://%s:8080/\n' "$host_ip"
fetch -q -o - http://127.0.0.1:8080/
```

From a second host on the LAN, fetch `http://<host-lan-address>:8080/` using
the address printed above and confirm it returns `ok` within 5 seconds. Then
check the rules and main rulesets:

```sh
pfctl -a "harry/$id" -sn
pfctl -sr > /tmp/hp-pf-sr-during
pfctl -sn > /tmp/hp-pf-sn-during
cmp /tmp/hp-pf-sr-before /tmp/hp-pf-sr-during
cmp /tmp/hp-pf-sn-before /tmp/hp-pf-sn-during
```

Expected: the sub-anchor shows `rdr pass on <network.published-interface>` and
`rdr pass on lo0` for port `8080` to the jail address and port `80`, and the
main filter and translation rulesets are unchanged. Stop and remove the jail,
then confirm the port is refused from both the host and the second host and the
sub-anchor is empty:

```sh
$harry --config "$cfg" stop web
fetch -q -o - http://127.0.0.1:8080/ || echo "closed on host"
pfctl -a "harry/$id" -sn
$harry --config "$cfg" rm web
pfctl -a "harry/$id" -sn
```

### 🔁 Reconciliation and state survival

Each `harry` invocation is a new CLI process, so the `ps` and `exec` checks above
already demonstrate that state survives a CLI restart. Exercise out-of-band
removal and a reboot as well.

Out-of-band removal:

```sh
$harry --config "$cfg" run -d --name oob freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
jail -r oob
$harry --config "$cfg" ps -a
$harry --config "$cfg" rm oob
```

Expected: `ps -a` reports `oob` stopped or in error, never running; `rm` cleans
its clone, address and state.

Prepare the reboot check, then reboot the host from the console or with
`shutdown -r now`:

```sh
$harry --config "$cfg" run -d --name reboot-demo freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
shutdown -r now
```

After the host comes back and SSH works, reattach the file-backed pool first.
The `md(4)`-backed `hp-test` pool does not attach at boot, and reconciliation
of an entry-point jail reads its exit status from the dataset, so `ps -a`
fails while the dataset is absent:

```sh
ifconfig lo1
mdconfig -a -t vnode -f /tmp/harry-test.img
zpool import hp-test
$harry --config "$cfg" ps -a
$harry --config "$cfg" rm reboot-demo
```

Expected: `lo1` still shows the configured block without re-running
`host-setup`, `ps -a` reports `reboot-demo` stopped or in error, never running,
and `rm` leaves no clone or allocation.

### 🧹 Final teardown and residue

```sh
$harry --config "$cfg" rmi freebsd:14.5-RELEASE
$harry --config "$cfg" ps -a
$harry --config "$cfg" images
jls
zfs list -r -o name hp-test/harry
ifconfig lo1
pfctl -a harry -sA
pfctl -a harry -sr
cat ~/.harry/state/jails.json
cat ~/.harry/state/ports.json
cat ~/.harry/state/images.json
cat ~/.harry/state/builds.json
```

Expected: no jails, images or port allocations remain; `jls` lists no test
jails; no image, jail, layer or working datasets remain below
`hp-test/harry`; `lo1`
shows no jail addresses; no per-jail sub-anchors or rules remain; the state
files contain empty lists.

Record the commands and output in the phase-exit ticket and copy the summary
into the phase's phase-exit report. The `14.4-RELEASE` refusal is covered by the
unit tests with the synthetic fixture; repeat it on a real 14.4 host or guest
only if one is available.

With the host clean and the phase's tickets closed, complete the tracker
phase-exit audit in [DEVELOPMENT.md](../DEVELOPMENT.md) before closing the phase
epics and milestone.

Then run the **Full Clean-Host Teardown** below so no test state, pool,
configuration, anchor, `devfs` ruleset, loopback block, guest or installed
binary remains for the next phase.

## ↩️ Rollback

If the upgrade, network or `pf` change fails:

1. use the console to activate `pre-14.5` and reboot;
2. restore `/etc/pf.conf.pre-harry` and reload `pf` if needed (or remove
   the managed block if no backup exists);
3. restore `/etc/devfs.rules.pre-harry` and reload `devfs` if needed (or
   remove the managed block if no backup exists);
4. verify SSH from a new session;
5. run `scripts/test-env.sh teardown`;
6. destroy the bhyve guest if its disk is contaminated;
7. remove `~/.harry/test-host.yaml` if the test host is being retired.

Do not destroy `pre-14.5` until the rollback is no longer needed.

## 🧼 Full Clean-Host Teardown

Every phase exit starts on a clean FreeBSD `14.5-RELEASE` host with no
harry artefacts. After recording the results, remove everything the
phase created; do not reuse the pool, test configuration, anchors, `devfs`
ruleset, loopback block or guest in the next phase.

`scripts/phase-exit.sh clean` performs this teardown after a confirmation
prompt and records the clean-state verification. It flushes the test anchors
after restoring the backup and, if FreeBSD still lists an empty `harry`
anchor node, unloads and reloads the `pf` module, re-enables `pf` and reloads
the restored ruleset before verifying the clean host. Run the manual steps
below only for recovery or if the script fails.

Keep the console session open before reloading `pf`. Save the current ruleset,
flush the test anchors, restore the pre-harry backup and verify SSH from
a new session:

```sh
cp -p /etc/pf.conf /tmp/pf.conf.pre-cleanup
pfctl -a harry -F all 2>/dev/null || true
pfctl -a harry/test -F all 2>/dev/null || true
if [ -f /etc/pf.conf.pre-harry ]; then
  cp -p /etc/pf.conf.pre-harry /etc/pf.conf
fi
pfctl -nf /etc/pf.conf
pfctl -f /etc/pf.conf
```

If the backup is missing (for example, the host had no `/etc/pf.conf` before
the managed block was added), `scripts/phase-exit.sh clean` removes only the
managed `harry` and `10.1.10.0/24` lines and the bhyve `pass out` line;
if nothing else remains it leaves an empty `/etc/pf.conf` and keeps
`pf_enable` in `/etc/rc.conf` unchanged. For a manual recovery, remove the
`# BEGIN harry` to `# END harry` block and those lines from
`/etc/pf.conf` by hand. From a second terminal, verify SSH still
works; if it fails, use the console to restore `/tmp/pf.conf.pre-cleanup`,
reload `pf` and investigate before continuing.

Restore `/etc/devfs.rules` and reload `devfs`:

```sh
if [ -f /etc/devfs.rules.pre-harry ]; then
  cp -p /etc/devfs.rules.pre-harry /etc/devfs.rules
fi
service devfs restart
```

If `/etc/devfs.rules` did not exist before the managed block was added, remove
the `# BEGIN harry` to `# END harry` block from the file (or
remove the file if nothing else remains) and reload `devfs`.

Destroy the bhyve guest, its switch and test dataset. Confirm the dataset
contains only the test guest disk before destroying it:

```sh
scripts/bhyve-test-env.sh destroy
vm switch destroy test
zfs list -r <boot-pool>/vm
# zfs destroy -r <boot-pool>/vm
```

Remove the file-backed test pool, its `md(4)` device, operator state,
configuration and helper service on the disposable test host:

```sh
scripts/test-env.sh teardown
service potter stop 2>/dev/null || true
rm -f /usr/local/etc/rc.d/potter /etc/rc.conf.d/potter
rm -rf /usr/local/etc/harry /var/db/potter /var/run/harry
rm -rf /home/<operator>/.harry/state /home/<operator>/.harry/logs
rm -f /home/<operator>/.harry/test-host.yaml
```

Remove the `harry` group only if you created it for this test host and no
operator still needs it (`pw groupdel harry`).

Remove the managed loopback block and interface, keeping any unrelated lines
in `/etc/rc.conf.d/netif`:

```sh
if [ -f /etc/rc.conf.d/netif ]; then
  awk '/^# BEGIN harry$/ {skip=1; next} /^# END harry$/ {skip=0; next} !skip' \
    /etc/rc.conf.d/netif > /tmp/netif.clean
  if [ -s /tmp/netif.clean ]; then
    cp /tmp/netif.clean /etc/rc.conf.d/netif
  else
    rm -f /etc/rc.conf.d/netif
  fi
  rm -f /tmp/netif.clean
fi
ifconfig lo1 destroy 2>/dev/null || true
```

Remove temporary files and the installed binary and aliases, if present:

```sh
rm -f /tmp/hp-pf-sr-before /tmp/hp-pf-sn-before
rm -f /tmp/hp-pf-sr-during /tmp/hp-pf-sn-during
make uninstall 2>/dev/null || true
make clean
```

Confirm the host is clean and record the output in the phase-exit ticket:

```sh
freebsd-version -kru
zpool list hp-test 2>&1 || true
mdconfig -l
jls
ifconfig lo1 2>&1 || true
grep -n 'harry' /etc/pf.conf /etc/devfs.rules || true
grep -n 'harry' /etc/rc.conf.d/netif 2>/dev/null || true
pfctl -sA | grep -n 'harry' || true
pfctl -sr | grep -n 'harry' || true
pfctl -sn | grep -n 'harry' || true
test ! -e /home/<operator>/.harry/state && echo "operator state removed"
test ! -e /home/<operator>/.harry/test-host.yaml && echo "test configuration removed"
test ! -e /usr/local/etc/harry/potter.yaml && echo "helper policy removed"
test ! -e /var/db/potter && echo "helper state removed"
test ! -e /var/run/harry/potter.sock && echo "helper socket removed"
```

Expected: FreeBSD `14.5-RELEASE`, no `hp-test` pool or `md` attachment, no
jails, no `lo1`, no `harry` entries in `/etc/pf.conf`,
`/etc/devfs.rules`, `/etc/rc.conf.d/netif`, live `pf` rules or anchors, no
`potter` service or socket, and no test state or configuration. Keep console
and SSH access and the retained rollback boot environment; the next phase
starts from this clean host.

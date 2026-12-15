# 🧪 FreeBSD Test Host Safety

This runbook prepares the dedicated FreeBSD test host for privileged work. It
keeps the previous boot environment for rollback, confines datasets to a
file-backed `hp-test` pool, and uses a bhyve guest for disposable E2E runs.
Production datasets, the live `pf` ruleset and the host's normal SSH access are
never used for testing.

Run every command on the test host as root. Keep a console session open before
changing the network or `pf`.

## 🎯 Scope

The host preparation has seven parts:

1. create a boot environment and record the rollback procedure;
2. upgrade to FreeBSD `14.5-RELEASE` while retaining the previous environment;
3. create the file-backed `hp-test` pool and dataset root;
4. provide a bhyve guest with its own kernel, ZFS and `pf`;
5. add the `harry-potter` anchor to `/etc/pf.conf` once and verify SSH;
6. confirm serial, IPMI or physical console access;
7. point the test configuration at `hp-test`, never production.

`scripts/check-test-host.sh` verifies the automatable parts. Console access and
a fresh SSH session after the `pf` reload remain manual checks.

## 🧰 Prerequisites

- A dedicated FreeBSD host, not a production file server or a workstation.
- A known console path: serial console, IPMI, or physical keyboard and display.
- A backup of `/etc/pf.conf` and any host-specific configuration.
- Enough free space for the file-backed test pool and the bhyve disk image.
- The repository checked out on the host, or a copy of `scripts/test-env.sh`,
  `scripts/check-test-host.sh` and `docs/test-host-config.yaml`.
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

The defaults are pool `hp-test`, dataset `hp-test/azkaban`, image
`/tmp/harry-potter-test.img`, size `2g` and anchor `harry-potter/test`. The
script refuses a pool that does not start with `hp-test`, a dataset outside
that pool and an anchor outside `harry-potter/test`. It never points at a
production pool.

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
requires `pf` to be enabled with the `harry-potter` anchor already present.

`create` generates cloud-init network configuration and user data, injects the
SSH public key from `/root/.ssh/id_ed25519` (the key is generated if missing),
creates the guest and waits for SSH. The guest uses `nuageinit`; its first-boot
log is `/var/log/nuageinit.log`. Override the key with `HP_VM_SSH_KEY` and the
resolver with `HP_VM_DNS`; otherwise the resolver is taken from the host's
`/etc/resolv.conf`.

`e2e` waits for SSH, installs `git go127 ca_root_nss` when they are missing,
clones or updates the repository at `/root/harry-potter` to the host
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
cd /root/harry-potter
make build
HP_E2E=1 scripts/e2e.sh
```

A failed attempt is retried once by `scripts/e2e.sh`; each attempt streams live
and is still logged. The harness pulls `base.txz` once per run and clones that
seed image for the failure and crash-recovery subtests.
`HP_E2E_TIMEOUT` overrides the 25-minute Go test timeout. The script also
removes stale E2E pools, `md` devices, anchors, seed directories and loopback
interfaces left by a timed-out attempt. `scripts/test-env.sh teardown` only manages the shared
`hp-test` pool, not the per-run E2E resources. The guest is disposable: destroy
it and recreate it if the platform is contaminated.

## 🔥 pf Anchor and SSH

Add the anchor to `/etc/pf.conf` once, by hand. Back up the file first:

```sh
cp -p /etc/pf.conf /etc/pf.conf.pre-harry-potter
```

Place these lines in the translation section, before any filter rules:

```pf
rdr-anchor "harry-potter/*"
anchor "harry-potter/*"
```

Check the syntax and reload:

```sh
pfctl -nf /etc/pf.conf
pfctl -f /etc/pf.conf
```

Keep the console session open. From a second terminal, open a new SSH session
and verify that it still works. Then verify the anchor:

```sh
pfctl -sA
pfctl -sn
pfctl -sr
```

`pfctl -sA` must list `harry-potter`, `pfctl -sn` must show
`rdr-anchor "harry-potter/*"`, and `pfctl -sr` must show
`anchor "harry-potter/*"`. If SSH fails, use the console to restore
`/etc/pf.conf.pre-harry-potter` and reload `pf`.

The CLI's `host-setup` verifies the anchor but never edits `/etc/pf.conf`.

## 🖨️ Console Access

Confirm the console path before the upgrade and again after the `pf` reload:

- serial console: record the device and baud rate;
- IPMI or remote management: record the address and credentials location;
- physical: confirm the keyboard and display are available.

The checker cannot verify console access. Record the method and the last
successful test in the ticket.

## ⚙️ Test Configuration

Copy the example configuration to the test host:

```sh
mkdir -p ~/.harry-potter
cp docs/test-host-config.yaml ~/.harry-potter/test-host.yaml
```

Adjust `network.external_interface` to the host NIC used for `pf` redirects and
`network.loopback_subnet` if `10.0.0.0/24` overlaps the LAN. The dataset and
data directory must stay on `hp-test`:

```yaml
data_dir: /var/db/harry-potter-test
zfs:
  dataset: hp-test/azkaban
```

Use the test configuration explicitly:

```sh
hp --config ~/.harry-potter/test-host.yaml host-setup --dry-run
hp --config ~/.harry-potter/test-host.yaml host-setup
hp --config ~/.harry-potter/test-host.yaml pull freebsd:14.5-RELEASE
```

Never copy the test configuration over the production
`~/.harry-potter/config.yaml`.

## ✅ Verification

Run the read-only host checker as root:

```sh
HP_TEST_CONFIG=~/.harry-potter/test-host.yaml scripts/check-test-host.sh
```

The checker verifies:

- FreeBSD `14.5-RELEASE` on the kernel, running kernel and userland;
- at least two boot environments, including the rollback environment;
- the `hp-test` pool is file-backed and contains `hp-test/azkaban`;
- bhyve is available (`vmm`, `bhyve` and `/dev/vmm`);
- the `harry-potter` anchor and `rdr-anchor` are active;
- `sshd` is running and listening;
- the test configuration points at `hp-test` and the test data directory.

It prints a pass or fail line for each check and exits non-zero on failure. Save
the output in the ticket. Console access and a fresh SSH session remain manual
checks.

## ↩️ Rollback

If the upgrade, network or `pf` change fails:

1. use the console to activate `pre-14.5` and reboot;
2. restore `/etc/pf.conf.pre-harry-potter` and reload `pf` if needed;
3. verify SSH from a new session;
4. run `scripts/test-env.sh teardown`;
5. destroy the bhyve guest if its disk is contaminated;
6. remove `~/.harry-potter/test-host.yaml` if the test host is being retired.

Do not destroy `pre-14.5` until the rollback is no longer needed.

## 🧹 Teardown

Routine cleanup:

```sh
scripts/test-env.sh teardown
vm stop 14.5
vm destroy 14.5
```

Keep `pre-14.5` and the production datasets. Remove only the disposable test
pool, the guest disk and the test configuration.

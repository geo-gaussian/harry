# 🧪 Spike HP-081: Local QEMU+Vagrant FreeBSD arm64 E2E environment

<!-- cspell:ignore virt accel qcow gpart vtbd growfs rootfs doas WHPX qcow2 -->

## ❓ Question

Can a reusable FreeBSD 14.5 arm64 QEMU box managed by Vagrant provide a
reproducible local guest for manual tests, the E2E suite and the Phase 2 arm64
exit checklist when native arm64 hardware or a cloud instance is not used?

## ✅ Verdict

**Yes, viable on an Apple Silicon arm64 development host using QEMU HVF
virtualisation and the `vagrant-qemu` provider.** A fresh disposable VM boots
from the reusable box through a checked-in Vagrantfile in about 17 seconds,
clean reset takes about 27 seconds (`vagrant destroy -f` plus `vagrant up`),
root/SSH/rsync/scp provisioning works, `scripts/test-env.sh` manages ZFS, the
test anchor and teardown, `lo1` and a manual `hp` command work, and the full
FreeBSD 14.5 E2E suite passed on the first attempt in 4 minutes 16 seconds.

The workflow is suitable as a local arm64 exit enabler for Phase 2 on this host
class. It is not a replacement for the identical amd64/arm64 exit checklist and
side-by-side record required by #178. Linux, Windows and FreeBSD hosts were not
exercised in this spike; native arm64/Graviton remains the fallback if another
host class is required. No performance or timing parity is claimed from
virtualised HVF execution.

## 🧾 Environment and provenance

- Base commit: `dcd79a32568ac75abaa0662ba55554e54ee9dd8a`.
- Host: Apple Silicon arm64 development host with 36 GiB RAM, QEMU 11.1.4
  with HVF (`virt,accel=hvf`, `cpu=host`, 2 vCPUs, 4 GiB guest RAM),
  Vagrant 2.4.9, global `vagrant-qemu` 0.8.0 and EDK2 aarch64 firmware
  (`edk2-aarch64-code.fd`, 67108864 bytes).
- Reusable box: `freebsd-14.5-arm64` (libvirt format, provider 0, arm64),
  packaged from the official FreeBSD 14.5-RELEASE arm64
  `BASIC-CLOUDINIT-ufs.qcow2` cloud image. The local box file is 1717541962
  bytes with SHA256
  `7e0cb91bdf8b59422a4dd5c72e4cfef67b62e7efda6a74252aa750721a729c1c`;
  its qcow2 virtual size is 6.03 GiB and the installed box occupies 3.49 GiB.
  The official `CHECKSUM.SHA256` for the compressed base image lists
  `8c0309f7aaa69674c3e657eb4d4642d5eef816094aea3c7c0b0b505a7049f0ca`; the
  unpacked base qcow2 SHA256 was
  `a632f2d9c3648a12cbc9ab93292a387b1ad11e3078cec75b003bc92884f3c7b3`.
- Guest: `FreeBSD freebsd145 14.5-RELEASE-p5 ... arm64`, kernel, running
  kernel and userland all `14.5-RELEASE-p5`, `uname -K -U -m` reported
  `arm64 1405000 1405000`.
- The box and official-image provenance checksum were supplied locally; this
  spike did not add a box-build script or check the box into the repository.
  The follow-up runner should script reproducible box creation from a pinned
  official image with checksum verification and record the box checksum.

## 🧪 Experiments and findings

1. **Fresh VM from reusable box.** A temporary Vagrant project with box
   `freebsd-14.5-arm64`, `qe.ssh_port = "50023"`, 4 GiB RAM, 2 vCPUs and
   `config.vm.disk :disk, primary: true, size: "20GB"` ran `vagrant up
   --provider qemu` in about 17 seconds. The provider grew the primary disk
   from 6.03 GiB to 20 GiB virtual. The guest's GPT backup table and root UFS
   filesystem were not grown automatically, so the runbook needs
   `gpart recover vtbd0`, `gpart resize -i 4 vtbd0` and
   `growfs -y /dev/gpt/rootfs`; those steps produced an 18 GiB root filesystem
   with about 14 GiB free. Boot, disk and guest details are in
   [`logs/up.log`](logs/up.log) and
   [`logs/guest-provision.log`](logs/guest-provision.log).

2. **Provisioning and tools.** Vagrant replaced the insecure SSH key and
   connected; passwordless root access through `sudo -n` worked; `scp` and
   `rsync` transfers from the host succeeded after installing the `rsync`
   package with `pkg install -y rsync` (about 4 seconds). The base box has
   `ssh`, `scp` and `sudo` but no `rsync`, `git` or `doas`; the follow-up runner
   should install `rsync` or pre-bake it into the box. See
   [`logs/scp-rsync-probe.txt`](logs/scp-rsync-probe.txt) and
   [`logs/pkg-rsync.log`](logs/pkg-rsync.log).

3. **Clean reset.** `vagrant snapshot` is not supported by `vagrant-qemu`
   (`This provider doesn't support snapshots`). Clean reset is
   `vagrant destroy -f` (about 10 seconds) followed by `vagrant up --provider
   qemu` (about 17 seconds); the fresh guest returned to its original 4.8 GiB
   root filesystem and required the same disk-grow step. See
   [`logs/clean-reset.log`](logs/clean-reset.log).

4. **Test environment, ZFS, jail, pf and loopback.**
   `HP_TEST_MANAGE_PF=1 sh scripts/test-env.sh setup`, `verify`, `status` and
   `teardown` all succeeded in the guest. `verify` confirmed the file-backed
   `hp-test` pool, `md0`, `hp-test/azkaban` dataset, the `harry-potter/test`
   anchor and the FreeBSD arm64 version; `teardown` removed the pool, image
   and anchor. Creating `lo1`, adding `10.0.0.1/24`, inspecting it and
   destroying it all worked, and `jls`/`jail` are present. `pf` accepted a rule
   naming `em0` even though the QEMU guest NIC is `vtnet0`; the E2E host-local
   path uses `lo0`, but the phase-exit LAN path must set
   `network.external_interface: vtnet0` (or the actual guest NIC) rather than
   the template's `em0`. See [`logs/test-env.log`](logs/test-env.log),
   [`logs/loopback-pf.log`](logs/loopback-pf.log) and
   [`logs/pf-interface-probe.log`](logs/pf-interface-probe.log).

5. **Manual `hp` command.** A `freebsd/arm64` build of the CLI at the base
   commit reported `OS/Arch: freebsd/arm64`; `host-setup --dry-run -y` with the
   test host configuration reported the guest as `FreeBSD 14.5-RELEASE-p5 on
   arm64` and planned the datasets, data directory, managed `pf.conf` and
   `devfs.rules` blocks and `lo1` changes without writing them. See
   [`logs/hp-host-setup-dry.log`](logs/hp-host-setup-dry.log).

6. **Full E2E suite and Phase 2 feasibility.** The arm64 CLI and E2E test
   binary built at the base commit were copied into the guest and run through
   `scripts/e2e.sh` with `HP_E2E_MIRROR` set to the official Princeton FreeBSD
   mirror. Attempt 1 passed in about 4 minutes 16 seconds: all Phase 2
   failure-injection, command-matrix, network RUN/cache, selection/modes,
   directives/modifiers, cache invalidation, Phase 1 failure injection, crash
   recovery, harness and quickstart tests passed, with no residue. See
   [`logs/arm64-e2e.log`](logs/arm64-e2e.log). This demonstrates that the
   complete Phase 2 E2E acceptance suite is practical on a clean virtualised
   arm64 guest; it does not replace the separate #178 amd64/arm64 exit report
   and side-by-side evidence gate.

## 🧭 Host matrix and limits

- Verified: Apple Silicon arm64 development host with QEMU HVF and
  `vagrant-qemu`. This is virtualised execution on matching architecture;
  functional parity only, not a performance claim.
- Not exercised in this spike: Linux KVM, Windows/WHPX, WSL2 and FreeBSD host
  QEMU setups. Earlier Discussion notes recorded WSL2 performance concerns and
  Windows Prism uncertainty; those remain unverified.
- The reusable box currently lives outside the repository. The follow-up
  implementation should check in the Vagrantfile and a reproducible box-build
  or pinned-download procedure, automate disk growth, NIC selection and
  `rsync` installation, and document the supported host matrix.

## 🛠️ Reproduce

At base commit `dcd79a32568ac75abaa0662ba55554e54ee9dd8a`:

```sh
git apply --check spike-HP-081.patch
git apply spike-HP-081.patch
```

The patch adds the disposable Vagrantfile under `spike/HP-081/`. With a local
`freebsd-14.5-arm64` box installed, run `vagrant up --provider qemu` in that
directory, grow the guest root filesystem with `gpart recover vtbd0`,
`gpart resize -i 4 vtbd0` and `growfs -y /dev/gpt/rootfs`, install `rsync`
with `pkg install -y rsync`, and copy the repository plus a `freebsd/arm64`
CLI and E2E test binary over SSH/rsync. Run `scripts/test-env.sh` and the E2E
suite as recorded in the logs; destroy the VM and scratch project when done.

## 🔭 Follow-ups

- Wire the QEMU+Vagrant arm64 runner into the phase-exit procedure and
  document box creation, disk growth, NIC selection, rsync provisioning and
  host support in #201 (T058), and record the identical amd64/arm64 exit
  checklist evidence in #178.
- Keep native arm64/Graviton as the fallback for hosts where QEMU HVF or
  `vagrant-qemu` is unavailable or unsuitable.

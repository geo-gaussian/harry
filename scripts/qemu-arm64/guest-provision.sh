#!/bin/sh

# Provision the disposable FreeBSD arm64 QEMU guest as root.
# Grows the mounted root filesystem, installs sudo and rsync, and records the
# guest network interface selected for host configuration.

set -eu

disks=$(sysctl -n kern.disks 2>/dev/null || true)
disk=
for candidate in $disks; do
  case "$candidate" in
    vtbd[0-9]*)
      disk=$candidate
      break
      ;;
  esac
done
[ -n "$disk" ] || disk=vtbd0
printf 'disk: %s\n' "$disk"

if command -v gpart >/dev/null 2>&1 && gpart show "$disk" >/dev/null 2>&1; then
  gpart recover "$disk" >/dev/null 2>&1 || true
  part=$(gpart show "$disk" | awk '$4 == "freebsd-ufs" { print $3; exit }')
  if [ -n "${part:-}" ]; then
    gpart resize -i "$part" "$disk" >/dev/null 2>&1 || true
  fi
fi
rootdev=$(df -h / | awk 'NR == 2 { print $1 }')
if [ -n "${rootdev:-}" ] && command -v growfs >/dev/null 2>&1; then
  growfs -y "$rootdev" >/dev/null 2>&1 || true
fi
df -h /

if ! command -v sudo >/dev/null 2>&1; then
  env ASSUME_ALWAYS_YES=yes pkg install -y sudo
fi
mkdir -p /usr/local/etc/sudoers.d
printf 'vagrant ALL=(ALL) NOPASSWD: ALL\n' > /usr/local/etc/sudoers.d/vagrant
chmod 0440 /usr/local/etc/sudoers.d/vagrant
command -v sudo >/dev/null 2>&1 || {
  printf 'sudo installation failed\n' >&2
  exit 1
}

if ! command -v rsync >/dev/null 2>&1; then
  env ASSUME_ALWAYS_YES=yes pkg install -y rsync
fi
command -v rsync >/dev/null 2>&1 || {
  printf 'rsync installation failed\n' >&2
  exit 1
}
rsync --version | head -n 1

nic=$(ifconfig -l | tr ' ' '\n' | awk '$0 !~ /^lo/ { print; exit }')
[ -n "$nic" ] || nic=vtnet0
printf 'external_interface=%s\n' "$nic" > /home/vagrant/hp-guest.env
printf 'guest NIC: %s\n' "$nic"

#!/bin/sh
# Shared defaults and helpers sourced by scripts/bhyve-test-env.sh.

vm_name=${HP_VM_NAME:-freebsd145}
vm_switch=${HP_VM_SWITCH:-test}
vm_gateway_cidr=${HP_VM_GATEWAY_CIDR:-10.1.10.1/24}
vm_gateway=${vm_gateway_cidr%/*}
vm_network=${HP_VM_NETWORK:-10.1.10.0/24}
vm_guest=${HP_VM_GUEST:-10.1.10.10}
vm_dir=${HP_VM_DIR:-/vm}
vm_size=${HP_VM_SIZE:-32g}
vm_cpus=${HP_VM_CPUS:-2}
vm_memory=${HP_VM_MEMORY:-2G}
vm_image_url=${HP_VM_IMAGE_URL:-https://download.freebsd.org/releases/VM-IMAGES/14.5-RELEASE/amd64/Latest/FreeBSD-14.5-RELEASE-amd64-BASIC-CLOUDINIT-zfs.raw.xz}
vm_image=${HP_VM_IMAGE:-FreeBSD-14.5-RELEASE-amd64-BASIC-CLOUDINIT-zfs.raw}
vm_repo=${HP_VM_REPO:-/root/harry-potter}
host_repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
host_ref=$(git -C "$host_repo" rev-parse --abbrev-ref HEAD 2>/dev/null || true)
[ -n "$host_ref" ] && [ "$host_ref" != "HEAD" ] || host_ref=main
vm_repo_ref=${HP_VM_REPO_REF:-$host_ref}
vm_ssh_key=${HP_VM_SSH_KEY:-/root/.ssh/id_ed25519}
vm_ssh_timeout=${HP_VM_SSH_TIMEOUT:-180}
vm_template=harry-potter-e2e
vm_prefix=${vm_gateway_cidr#*/}
vm_dns=${HP_VM_DNS:-$(awk '/^nameserver[[:space:]]+/ && $2 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ {print $2; exit}' /etc/resolv.conf 2>/dev/null || true)}
[ -n "$vm_dns" ] || vm_dns=$vm_gateway

boot_pool=$(zfs list -H -o name 2>/dev/null | sed -n 's#/ROOT/default$##p' | head -n 1 || true)
[ -n "$boot_pool" ] || boot_pool=zroot
vm_dataset=${HP_VM_DATASET:-$boot_pool/vm}

die() {
  printf 'bhyve-test-env: %s\n' "$*" >&2
  exit 1
}

case "$vm_ssh_timeout" in
  '' | *[!0-9]* | 0) die "HP_VM_SSH_TIMEOUT must be a positive integer" ;;
esac

require_freebsd() {
  [ "$(uname -s)" = FreeBSD ] || die "this script runs only on FreeBSD"
}

require_root() {
  [ "$(id -u)" -eq 0 ] || die "this script must run as root"
}

require_vm_bhyve() {
  command -v vm >/dev/null 2>&1 || die "vm-bhyve is not installed"
  command -v zfs >/dev/null 2>&1 || die "zfs is not available"
  command -v pfctl >/dev/null 2>&1 || die "pfctl is not available"
}

vm_running() {
  vm list 2>/dev/null | awk -v name="$vm_name" -f "$host_repo/scripts/awk/bhyve-vm-running.awk"
}

vm_exists() {
  vm list 2>/dev/null | awk -v name="$vm_name" -f "$host_repo/scripts/awk/bhyve-vm-exists.awk"
}

ensure_vm_dir() {
  sysrc vm_enable=YES >/dev/null
  sysrc vm_dir="zfs:$vm_dataset" >/dev/null
  sysrc gateway_enable=YES >/dev/null
  sysctl net.inet.ip.forwarding=1 >/dev/null

  if ! zfs list -H -o name "$vm_dataset" >/dev/null 2>&1; then
    zfs create -o mountpoint="$vm_dir" "$vm_dataset"
  else
    current=$(zfs get -H -o value mountpoint "$vm_dataset")
    if [ "$current" != "$vm_dir" ]; then
      zfs set mountpoint="$vm_dir" "$vm_dataset"
    fi
    zfs mount "$vm_dataset" 2>/dev/null || true
  fi

  vm init >/dev/null
  mkdir -p "$vm_dir/.templates"
  if [ ! -f "$vm_dir/.templates/freebsd-zvol.conf" ]; then
    cp /usr/local/share/examples/vm-bhyve/freebsd-zvol.conf "$vm_dir/.templates/"
  fi
  sed "s/network0_switch=.*/network0_switch=\"$vm_switch\"/" \
    "$vm_dir/.templates/freebsd-zvol.conf" >"$vm_dir/.templates/$vm_template.conf"
}

ensure_ssh_key() {
  if [ ! -f "$vm_ssh_key" ]; then
    mkdir -p "$(dirname "$vm_ssh_key")"
    ssh-keygen -t ed25519 -f "$vm_ssh_key" -N "" >/dev/null
  fi
  if [ ! -f "$vm_ssh_key.pub" ]; then
    ssh-keygen -y -f "$vm_ssh_key" >"$vm_ssh_key.pub"
  fi
  [ -s "$vm_ssh_key.pub" ] || die "SSH public key $vm_ssh_key.pub is empty"
}

ssh_guest() {
  ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=no \
    -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
    "root@$vm_guest" "$@"
}

ssh_probe() {
  timeout 6 ssh -o BatchMode=yes -o ConnectTimeout=3 -o StrictHostKeyChecking=no \
    -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
    "root@$vm_guest" true
}

wait_ssh() {
  printf 'waiting for root SSH on %s (up to %ss)...\n' "$vm_guest" "$vm_ssh_timeout"
  start=$(date +%s)
  deadline=$((start + vm_ssh_timeout))
  last_report=$start
  while :; do
    if ssh_probe >/dev/null 2>&1; then
      return 0
    fi
    now=$(date +%s)
    [ "$now" -lt "$deadline" ] || return 1
    if [ $((now - last_report)) -ge 30 ]; then
      printf 'still waiting for root SSH on %s...\n' "$vm_guest"
      last_report=$now
    fi
    sleep 2
  done
}

stop_vm() {
  if ! vm_running; then
    return
  fi
  vm stop "$vm_name" || true
  elapsed=0
  while vm_running && [ "$elapsed" -lt 30 ]; do
    sleep 1
    elapsed=$((elapsed + 1))
  done
  if vm_running; then
    vm poweroff -f "$vm_name" || true
    elapsed=0
    while vm_running && [ "$elapsed" -lt 10 ]; do
      sleep 1
      elapsed=$((elapsed + 1))
    done
  fi
}

ensure_switch() {
  if ! vm switch list 2>/dev/null | awk 'NR > 1 {print $1}' | grep -qx "$vm_switch"; then
    vm switch create -a "$vm_gateway_cidr" "$vm_switch"
  fi
}

ensure_pf_nat() {
  pfctl -sA >/dev/null 2>&1 || die "pf is not enabled; enable pf and the harry-potter anchor first"

  ext_if=$(route -n get default | awk '/interface:/ {print $2; exit}')
  [ -n "$ext_if" ] || die "no IPv4 default route"

  need_nat=1
  if pfctl -sn 2>/dev/null | grep -F "nat on $ext_if" | grep -F "from $vm_network" >/dev/null; then
    need_nat=0
  fi
  need_out=1
  if pfctl -sr 2>/dev/null | grep -F "pass out on $ext_if" >/dev/null; then
    need_out=0
  fi
  need_in=1
  if pfctl -sr 2>/dev/null | grep -F "pass in on $ext_if" | grep -F "$vm_network" >/dev/null; then
    need_in=0
  fi
  if [ "$need_nat" -eq 0 ] && [ "$need_out" -eq 0 ] && [ "$need_in" -eq 0 ]; then
    return
  fi

  cp -p /etc/pf.conf /etc/pf.conf.pre-bhyve-nat
  if [ "$need_nat" -eq 1 ]; then
    grep -Fq 'rdr-anchor "harry-potter/*"' /etc/pf.conf ||
      die "add rdr-anchor \"harry-potter/*\" to /etc/pf.conf first"
    awk -v ext="$ext_if" -v net="$vm_network" -f "$host_repo/scripts/awk/bhyve-nat-pf.awk" \
      /etc/pf.conf >/tmp/pf.conf.bhyve
  else
    cp /etc/pf.conf /tmp/pf.conf.bhyve
  fi
  if [ "$need_out" -eq 1 ]; then
    printf 'pass out on %s inet from any to any keep state\n' "$ext_if" >>/tmp/pf.conf.bhyve
  fi
  if [ "$need_in" -eq 1 ]; then
    printf 'pass in on %s inet from any to %s keep state\n' "$ext_if" "$vm_network" >>/tmp/pf.conf.bhyve
  fi
  pfctl -nf /tmp/pf.conf.bhyve || {
    rm -f /tmp/pf.conf.bhyve
    die "pf.conf validation failed; backup is /etc/pf.conf.pre-bhyve-nat"
  }
  mv /tmp/pf.conf.bhyve /etc/pf.conf
  pfctl -f /etc/pf.conf
}

ensure_image() {
  if [ ! -f "$vm_dir/.img/$vm_image" ]; then
    vm img "$vm_image_url"
  fi
}

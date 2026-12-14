#!/bin/sh

# Manage the isolated bhyve E2E guest on the dedicated FreeBSD test host.
#
# Usage: scripts/bhyve-test-env.sh create|start|stop|status|console|e2e|destroy
#
# The script uses vm-bhyve with a ZFS dataset, a private NAT switch and the
# official FreeBSD 14.5 ZFS VM image. It never touches production datasets.
#
# Environment overrides:
#   HP_VM_NAME          VM name (default freebsd145)
#   HP_VM_SWITCH        vm-bhyve switch name (default test)
#   HP_VM_GATEWAY_CIDR  host bridge address (default 10.1.10.1/24)
#   HP_VM_NETWORK       guest network (default 10.1.10.0/24)
#   HP_VM_GUEST         guest address (default 10.1.10.10)
#   HP_VM_DIR           dataset mountpoint (default /vm)
#   HP_VM_DATASET       ZFS dataset (default <boot-pool>/vm)
#   HP_VM_SIZE          VM disk size (default 32g)
#   HP_VM_CPUS          vCPUs (default 2)
#   HP_VM_MEMORY        memory (default 2G)
#   HP_VM_IMAGE_URL     FreeBSD VM image URL
#   HP_VM_IMAGE         uncompressed image filename
#   HP_VM_REPO          repository path inside the guest (/root/harry-potter)

set -eu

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
vm_image_url=${HP_VM_IMAGE_URL:-https://download.freebsd.org/releases/VM-IMAGES/14.5-RELEASE/amd64/Latest/FreeBSD-14.5-RELEASE-amd64-zfs.raw.xz}
vm_image=${HP_VM_IMAGE:-FreeBSD-14.5-RELEASE-amd64-zfs.raw}
vm_repo=${HP_VM_REPO:-/root/harry-potter}

boot_pool=$(zfs list -H -o name 2>/dev/null | sed -n 's#/ROOT/default$##p' | head -n 1 || true)
[ -n "$boot_pool" ] || boot_pool=zroot
vm_dataset=${HP_VM_DATASET:-$boot_pool/vm}

usage() {
  cat >&2 <<'EOF'
usage: scripts/bhyve-test-env.sh create|start|stop|status|console|e2e|destroy
EOF
  exit 2
}

die() {
  printf 'bhyve-test-env: %s\n' "$*" >&2
  exit 1
}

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
  vm list 2>/dev/null | awk -v name="$vm_name" '
    NR > 1 && $1 == name && /Running/ { found = 1 }
    END { exit !found }
  '
}

vm_exists() {
  vm list 2>/dev/null | awk -v name="$vm_name" '
    NR > 1 && $1 == name { found = 1 }
    END { exit !found }
  '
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
    awk -v ext="$ext_if" -v net="$vm_network" '
      { print }
      /rdr-anchor "harry-potter\/\*"/ && !done {
        print "nat on " ext " from " net " to any -> (" ext ")"
        done = 1
      }
    ' /etc/pf.conf >/tmp/pf.conf.bhyve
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

create() {
  require_freebsd
  require_root
  require_vm_bhyve
  ensure_vm_dir
  ensure_switch
  ensure_pf_nat
  ensure_image
  if ! vm_exists; then
    vm create -t freebsd-zvol -s "$vm_size" -c "$vm_cpus" -m "$vm_memory" -i "$vm_image" "$vm_name"
  fi
  vm_running || vm start "$vm_name"
  printf 'guest ready: root@%s, gateway %s\n' "$vm_guest" "$vm_gateway"
  printf 'attach with: %s console\n' "$0"
}

start() {
  require_freebsd
  require_root
  require_vm_bhyve
  vm_running || vm start "$vm_name"
  printf 'guest running: root@%s\n' "$vm_guest"
}

stop() {
  require_freebsd
  require_root
  require_vm_bhyve
  if vm_running; then
    vm stop "$vm_name" || vm poweroff -f "$vm_name"
  fi
}

status() {
  require_freebsd
  require_root
  require_vm_bhyve
  vm list
  vm switch info "$vm_switch"
  pfctl -sn
  ifconfig "vm-$vm_switch"
}

console() {
  require_freebsd
  require_root
  require_vm_bhyve
  vm console "$vm_name"
}

run_e2e() {
  require_freebsd
  require_root
  require_vm_bhyve
  vm_running || die "guest $vm_name is not running"
  ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=no \
    "root@$vm_guest" true 2>/dev/null ||
    die "SSH root access to $vm_guest is not configured; add a key in the console first"
  ssh -o BatchMode=yes -o StrictHostKeyChecking=no "root@$vm_guest" \
    "export PATH=/usr/local/go127/bin:\$PATH; cd $vm_repo && HP_E2E=1 scripts/e2e.sh"
}

destroy() {
  require_freebsd
  require_root
  require_vm_bhyve
  if vm_running; then
    vm stop "$vm_name" || vm poweroff -f "$vm_name"
  fi
  if vm_exists; then
    vm destroy -f "$vm_name"
  fi
  printf 'guest %s destroyed; switch %s and dataset %s kept\n' "$vm_name" "$vm_switch" "$vm_dataset"
}

[ "$#" -eq 1 ] || usage

case "$1" in
  create)
    create
    ;;
  start)
    start
    ;;
  stop)
    stop
    ;;
  status)
    status
    ;;
  console)
    console
    ;;
  e2e)
    run_e2e
    ;;
  destroy)
    destroy
    ;;
  *)
    usage
    ;;
esac

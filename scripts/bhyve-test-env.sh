#!/bin/sh

# Manage the isolated bhyve E2E guest on the dedicated FreeBSD test host.
#
# Usage: scripts/bhyve-test-env.sh create|start|stop|status|console|e2e|destroy
#
# The script uses vm-bhyve with a ZFS dataset, a private NAT switch and the
# official FreeBSD 14.5 BASIC-CLOUDINIT ZFS VM image. nuageinit supplies the
# static network and SSH key on first boot. It never touches production
# datasets.
#
# Environment overrides:
#   HP_VM_NAME          VM name (default freebsd145)
#   HP_VM_SWITCH        vm-bhyve switch name (default test)
#   HP_VM_GATEWAY_CIDR  host bridge address (default 10.1.10.1/24)
#   HP_VM_NETWORK       guest network (default 10.1.10.0/24)
#   HP_VM_GUEST         guest address (default 10.1.10.10)
#   HP_VM_DNS           guest resolver (default first IPv4 nameserver on host)
#   HP_VM_DIR           dataset mountpoint (default /vm)
#   HP_VM_DATASET       ZFS dataset (default <boot-pool>/vm)
#   HP_VM_SIZE          VM disk size (default 32g)
#   HP_VM_CPUS          vCPUs (default 2)
#   HP_VM_MEMORY        memory (default 2G)
#   HP_VM_IMAGE_URL     FreeBSD VM image URL
#   HP_VM_IMAGE         uncompressed image filename
#   HP_VM_SSH_KEY       SSH private key used for guest access
#                       (default /root/.ssh/id_ed25519)
#   HP_VM_SSH_TIMEOUT   seconds to wait for SSH after boot (default 180)
#   HP_VM_REPO          repository path inside the guest
#                       (default /root/harry-potter)
#   HP_VM_REPO_REF      branch cloned into the guest (default current host
#                       repository branch, or main when detached)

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
  vm list 2>/dev/null | awk -v name="$vm_name" '
    NR > 1 && $1 == name && /Running|Stopping|Locked/ { found = 1 }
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
  ensure_ssh_key

  user_data=$(mktemp /tmp/harry-potter-user-data.XXXXXX)
  trap 'rm -f "$user_data"' EXIT INT TERM
  {
    printf '#cloud-config\n'
    printf 'disable_root: false\n'
    printf 'ssh_pwauth: false\n'
    printf 'ssh_authorized_keys:\n'
    printf '  - %s\n' "$(cat "$vm_ssh_key.pub")"
    printf 'runcmd:\n'
    printf '  - resolvconf -u\n'
    printf '  - sysrc defaultrouter=%s\n' "$vm_gateway"
    printf '  - service routing restart\n'
    printf '  - install -d -m 700 /root/.ssh\n'
    printf '  - install -m 600 /home/freebsd/.ssh/authorized_keys /root/.ssh/authorized_keys\n'
    printf "  - 'sed -i \"\" \"s/^#*PermitRootLogin.*/PermitRootLogin prohibit-password/\" /etc/ssh/sshd_config'\n"
    printf '  - sysrc sshd_enable=YES\n'
    printf '  - service sshd restart\n'
  } >"$user_data"

  if ! vm_exists; then
    vm create -t "$vm_template" -s "$vm_size" -c "$vm_cpus" -m "$vm_memory" \
      -i "$vm_image" -C \
      -n "interface=vtnet0;ip=$vm_guest/$vm_prefix;gateway4=$vm_gateway;nameservers=$vm_dns;hostname=$vm_name" \
      -u "$user_data" "$vm_name"
  fi
  rm -f "$user_data"
  trap - EXIT INT TERM

  vm_running || vm start "$vm_name"
  printf 'guest started: root@%s, gateway %s, dns %s\n' "$vm_guest" "$vm_gateway" "$vm_dns"
  if wait_ssh; then
    printf 'SSH is ready: root@%s\n' "$vm_guest"
  else
    printf 'SSH is not ready after %ss; attach with %s console and check /var/log/nuageinit.log\n' \
      "$vm_ssh_timeout" "$0" >&2
    return 1
  fi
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
  stop_vm
}

status() {
  require_freebsd
  require_root
  require_vm_bhyve
  vm list
  vm switch info "$vm_switch"
  pfctl -sn
  ifconfig "vm-$vm_switch"
  if ssh_probe 2>/dev/null; then
    printf 'SSH:        ready (root@%s)\n' "$vm_guest"
  else
    printf 'SSH:        not ready (root@%s)\n' "$vm_guest"
  fi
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
  wait_ssh ||
    die "SSH root access to $vm_guest is not ready; attach with $0 console and check /var/log/nuageinit.log"

  ssh_guest sh -s <<EOF
set -eu
if ! route -n get default >/dev/null 2>&1; then
  sysrc defaultrouter=$vm_gateway
  service routing restart >/dev/null 2>&1 || route add default $vm_gateway
fi
resolvconf -u >/dev/null 2>&1 || true
if ! grep -q '^nameserver[[:space:]]' /etc/resolv.conf 2>/dev/null; then
  printf 'nameserver %s\n' "$vm_dns" > /etc/resolv.conf
fi
if ! command -v git >/dev/null 2>&1 || ! command -v go >/dev/null 2>&1; then
  pkg bootstrap -y
  pkg install -y git go127 ca_root_nss
fi
export PATH=/usr/local/go127/bin:\$PATH
if [ ! -d "$vm_repo/.git" ]; then
  git clone --branch "$vm_repo_ref" https://github.com/geo-gaussian/harry-potter.git "$vm_repo"
else
  git -C "$vm_repo" fetch origin "$vm_repo_ref"
  git -C "$vm_repo" checkout "$vm_repo_ref"
  git -C "$vm_repo" pull --ff-only
fi
cd "$vm_repo"
make build
HP_E2E=1 scripts/e2e.sh
EOF
}

destroy() {
  require_freebsd
  require_root
  require_vm_bhyve
  stop_vm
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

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
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$script_dir/bhyve-test-env/common.sh"

usage() {
  cat >&2 <<'EOF'
usage: scripts/bhyve-test-env.sh create|start|stop|status|console|e2e|destroy
EOF
  exit 2
}
case "$#" in
  1) ;;
  *) usage ;;
esac

case "$1" in
  create)
    . "$script_dir/bhyve-test-env/create.sh"
    create
    ;;
  start)
    . "$script_dir/bhyve-test-env/start.sh"
    start
    ;;
  stop)
    . "$script_dir/bhyve-test-env/stop.sh"
    stop
    ;;
  status)
    . "$script_dir/bhyve-test-env/status.sh"
    status
    ;;
  console)
    . "$script_dir/bhyve-test-env/console.sh"
    console
    ;;
  e2e)
    . "$script_dir/bhyve-test-env/e2e.sh"
    run_e2e
    ;;
  destroy)
    . "$script_dir/bhyve-test-env/destroy.sh"
    destroy
    ;;
  *)
    usage
    ;;
esac

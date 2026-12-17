#!/bin/sh
# E2e subcommand for scripts/bhyve-test-env.sh.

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

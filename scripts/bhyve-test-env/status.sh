#!/bin/sh
# Status subcommand for scripts/bhyve-test-env.sh.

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

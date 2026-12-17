#!/bin/sh
# Destroy subcommand for scripts/bhyve-test-env.sh.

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

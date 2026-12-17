#!/bin/sh
# Start subcommand for scripts/bhyve-test-env.sh.

start() {
  require_freebsd
  require_root
  require_vm_bhyve
  vm_running || vm start "$vm_name"
  printf 'guest running: root@%s\n' "$vm_guest"
}

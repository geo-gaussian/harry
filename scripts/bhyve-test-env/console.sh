#!/bin/sh
# Console subcommand for scripts/bhyve-test-env.sh.

console() {
  require_freebsd
  require_root
  require_vm_bhyve
  vm console "$vm_name"
}

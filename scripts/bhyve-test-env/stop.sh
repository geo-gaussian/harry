#!/bin/sh
# Stop subcommand for scripts/bhyve-test-env.sh.

stop() {
  require_freebsd
  require_root
  require_vm_bhyve
  stop_vm
}

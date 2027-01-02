#!/bin/sh

# Run and clean up a hardware phase-exit cycle (Phase 1–4 checks) on the dedicated test host.
#
# Usage:
#   scripts/phase-exit.sh prepare
#   scripts/phase-exit.sh run
#   scripts/phase-exit.sh resume
#   scripts/phase-exit.sh clean [-y]
#
# `prepare` creates the operator account, private paths and nested test
# configuration on a clean host. `run` preflights the test host, builds the CLI,
# bootstraps the root potter helper, resets any partial previous run, runs
# host-setup as the unprivileged operator, runs the host checker and performs
# the pre-reboot flow including Phase 2 builds, Phase 3 operational parity and
# Phase 4 rootless helper, capability, VNET, package-bootstrap and live output
# scenarios.
# `resume` runs after the reboot, verifies helper/operator reconciliation and
# cleans the test resources. `clean` restores the host to a clean FreeBSD 14.5
# state with no harry artefacts.
#
# Environment:
#   HP_EXIT_CONFIG          test configuration (default <operator>/.harry/test-host.yaml)
#   HP_EXIT_CLI             CLI binary (default bin/harry)
#   HP_EXIT_OPERATOR        dedicated unprivileged operator (default harryexit)
#   HP_EXIT_ROLLBACK_BE     retained rollback boot environment (auto-detected when unset)
#   HP_EXIT_PORT            published host port (default 8080; built-image smoke uses port+1)
#   HP_EXIT_ARTEFACTS       transcript directory (default artefacts/phase-exit)
#   HP_EXIT_SKIP_BUILD      set to 1 to reuse bin/harry
#   HP_EXIT_LAN_CONFIRMED   set to 1 after the second LAN host fetch succeeds
#   HP_EXIT_YES             set to 1 to skip clean confirmation and SSH prompt

set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$script_dir/phase-exit/common.sh"
. "$script_dir/phase-exit/checks.sh"
. "$script_dir/phase-exit/build.sh"
. "$script_dir/phase-exit/phase3.sh"
. "$script_dir/phase-exit/phase4.sh"
. "$script_dir/phase-exit/phase4-build.sh"
. "$script_dir/phase-exit/phase4-network.sh"

usage() {
  cat >&2 <<'EOF'
usage: scripts/phase-exit.sh prepare|run|resume|clean [-y]
EOF
  exit 2
}

action=
while [ "$#" -gt 0 ]; do
  case "$1" in
    prepare | run | resume | clean)
      [ -z "$action" ] || usage
      action=$1
      ;;
    -y | --yes)
      yes=1
      ;;
    *)
      usage
      ;;
  esac
  shift
done
[ -n "$action" ] || usage
case "$action" in
  prepare)
    . "$script_dir/phase-exit/prepare.sh"
    prepare_cycle
    ;;
  run)
    . "$script_dir/phase-exit/run.sh"
    run_cycle
    ;;
  resume)
    . "$script_dir/phase-exit/resume.sh"
    resume_cycle
    ;;
  clean)
    . "$script_dir/phase-exit/clean.sh"
    clean_cycle
    ;;
  *)
    usage
    ;;
esac

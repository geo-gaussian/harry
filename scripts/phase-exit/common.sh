#!/bin/sh
# Shared configuration and helpers sourced by scripts/phase-exit.sh.

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
config=${HP_EXIT_CONFIG:-${HOME:-/root}/.harry-potter/test-host.yaml}
cli=${HP_EXIT_CLI:-bin/harry-potter}
port=${HP_EXIT_PORT:-8080}
artefacts=${HP_EXIT_ARTEFACTS:-$repo_root/artefacts/phase-exit}
yes=${HP_EXIT_YES:-0}

log_file=
run_dir=

die() {
  printf 'phase-exit: %s\n' "$*" >&2
  if [ -n "$log_file" ]; then
    printf 'phase-exit: %s\n' "$*" >>"$log_file" 2>/dev/null || true
  fi
  exit 1
}

say() {
  if [ -n "$log_file" ]; then
    printf '%s\n' "$*" | tee -a "$log_file"
  else
    printf '%s\n' "$*"
  fi
}

require_freebsd() {
  [ "$(uname -s)" = FreeBSD ] || die "this script runs only on FreeBSD"
}

require_root() {
  [ "$(id -u)" -eq 0 ] || die "this script must run as root"
}

setup_new_run() {
  mkdir -p "$artefacts"
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  run_dir="$artefacts/$stamp"
  suffix=1
  while [ -e "$run_dir" ]; do
    run_dir="$artefacts/$stamp-$suffix"
    suffix=$((suffix + 1))
  done
  mkdir -p "$run_dir"
  log_file="$run_dir/phase-exit.log"
  : >"$log_file"
  printf '%s\n' "$run_dir" >"$artefacts/latest"
}

load_latest_run() {
  [ -f "$artefacts/latest" ] || die "no previous run; run '$0 run' first"
  run_dir=$(sed -n '1p' "$artefacts/latest")
  [ -d "$run_dir" ] || die "latest run directory $run_dir is missing"
  log_file="$run_dir/phase-exit.log"
  : >>"$log_file"
}

setup_clean_log() {
  if [ -f "$artefacts/latest" ]; then
    candidate=$(sed -n '1p' "$artefacts/latest")
    if [ -d "$candidate" ]; then
      run_dir=$candidate
      log_file="$run_dir/phase-exit.log"
      : >>"$log_file"
      return
    fi
  fi
  setup_new_run
}

setup_prepare_log() {
  mkdir -p "$artefacts"
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  run_dir="$artefacts/prepare-$stamp"
  suffix=1
  while [ -e "$run_dir" ]; do
    run_dir="$artefacts/prepare-$stamp-$suffix"
    suffix=$((suffix + 1))
  done
  mkdir -p "$run_dir"
  log_file="$run_dir/phase-exit.log"
  : >"$log_file"
}

write_meta() {
  printf '%s=%s\n' "$1" "$2" >>"$run_dir/meta"
}

meta_value() {
  [ -f "$run_dir/meta" ] || return 0
  sed -n "s/^$1=//p" "$run_dir/meta" | tail -n 1
}

load_meta() {
  config=$(meta_value config)
  cli=$(meta_value cli)
  dataset=$(meta_value dataset)
  data_dir=$(meta_value data_dir)
  log_dir=$(meta_value log_dir)
  lo_if=$(meta_value loopback_interface)
  lo_subnet=$(meta_value loopback_subnet)
  ext_if=$(meta_value external_interface)
  pool=${dataset%%/*}
  port=$(meta_value port)
  rollback_be=$(meta_value rollback_be)
  image_identity=$(meta_value image_identity)
  image_dataset=$(meta_value image_dataset)
  jail_address=$(meta_value jail_address)
  reboot_id=$(meta_value reboot_id)
}

capture_streams() {
  stderr_file="$run_dir/.last-stderr"
  : >"$stderr_file"
  set +e
  if [ "$1" = input ]; then
    input_value=$2
    shift 2
    last_stdout=$(printf '%s\n' "$input_value" | "$@" 2>"$stderr_file")
  else
    last_stdout=$("$@" 2>"$stderr_file")
  fi
  last_code=$?
  set -e
  last_stderr=$(cat "$stderr_file")
  rm -f "$stderr_file"
  if [ -n "$last_stdout" ]; then
    printf '%s\n' "$last_stdout" | tee -a "$log_file"
  fi
  if [ -n "$last_stderr" ]; then
    printf '%s\n' "$last_stderr" | tee -a "$log_file"
  fi
  if [ -n "$last_stdout" ] && [ -n "$last_stderr" ]; then
    last_output=$(printf '%s\n%s' "$last_stdout" "$last_stderr")
  elif [ -n "$last_stdout" ]; then
    last_output=$last_stdout
  else
    last_output=$last_stderr
  fi
}

execute() {
  say "\$ $*"
  capture_streams "$@"
}

execute_input() {
  input_value=$1
  shift
  say "\$ printf '%s\\n' '<input>' | $*"
  capture_streams input "$input_value" "$@"
}

run_ok() {
  execute "$@"
  [ "$last_code" -eq 0 ] || die "command failed with status $last_code: $*"
}

run_expect() {
  expected=$1
  shift
  execute "$@"
  [ "$last_code" -eq "$expected" ] ||
    die "command exited $last_code, want $expected: $*"
}

require_output() {
  case "$last_output" in
    *"$1"*) ;;
    *) die "output missing '$1'" ;;
  esac
}

require_not_output() {
  case "$last_output" in
    *"$1"*) die "output unexpectedly contains '$1'" ;;
  esac
}

require_empty_output() {
  if [ -n "$(printf '%s' "$last_output" | tr -d '[:space:]')" ]; then
    die "output was not empty"
  fi
}

confirm_yes() {
  if [ "$yes" -eq 1 ] || [ "${HP_EXIT_YES:-0}" = 1 ]; then
    return 0
  fi
  while :; do
    printf 'phase-exit: %s Type yes to continue: ' "$1" >&2
    IFS= read -r answer || return 1
    case "$answer" in
      y | Y | yes | YES)
        say "operator confirmed: $1"
        return 0
        ;;
    esac
  done
}

config_value() {
  awk -v key="$1" -f "$repo_root/scripts/awk/phase-exit-config-value.awk" "$config"
}

load_test_config() {
  [ -f "$config" ] || die "test configuration $config is missing"
  dataset=$(config_value dataset)
  data_dir=$(config_value data_dir)
  log_dir=$(config_value log_dir)
  lo_if=$(config_value loopback_interface)
  lo_subnet=$(config_value loopback_subnet)
  ext_if=$(config_value external_interface)
  [ -n "$dataset" ] && [ -n "$data_dir" ] && [ -n "$log_dir" ] &&
    [ -n "$lo_if" ] && [ -n "$lo_subnet" ] && [ -n "$ext_if" ] ||
    die "test configuration $config is missing required keys"
  pool=${dataset%%/*}
  validate_test_values
}

validate_test_values() {
  case "$dataset" in
    hp-test/*) ;;
    *) die "refusing dataset '$dataset': it must be inside hp-test" ;;
  esac
  [ "$pool" = "hp-test" ] || die "refusing pool '$pool': it must be hp-test"
  [ "$data_dir" = "/var/db/harry-potter-test" ] ||
    die "refusing data directory '$data_dir': it must be /var/db/harry-potter-test"
  [ "$log_dir" = "/var/log/harry-potter-test" ] ||
    die "refusing log directory '$log_dir': it must be /var/log/harry-potter-test"
  case "$port" in
    '' | *[!0-9]*) die "HP_EXIT_PORT must be numeric" ;;
  esac
  [ "$port" -ge 1 ] && [ "$port" -le 65535 ] ||
    die "HP_EXIT_PORT must be between 1 and 65535"
}

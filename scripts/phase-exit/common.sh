#!/bin/sh
# Shared configuration and helpers sourced by scripts/phase-exit.sh.

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
operator=${HP_EXIT_OPERATOR:-harryexit}
operator_marker=/var/db/harry-exit-operator
operator_home= operator_harry= config=${HP_EXIT_CONFIG:-}
cli=${HP_EXIT_CLI:-bin/harry}
root_cli= port=${HP_EXIT_PORT:-8080} yes=${HP_EXIT_YES:-0}
artefacts=${HP_EXIT_ARTEFACTS:-$repo_root/artefacts/phase-exit}
helper_policy=/usr/local/etc/harry/potter.yaml
helper_state=/var/db/potter
helper_socket=/var/run/harry/potter.sock helper_runtime=/var/run/harry/jails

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

require_operator_name() {
  case "$operator" in
    '' | [!a-zA-Z_]* | *[!a-zA-Z0-9_-]*) die "invalid operator name '$operator'" ;;
  esac
}

operator_exists() { /usr/sbin/pw usershow -n "$operator" >/dev/null 2>&1; }

set_operator_paths() {
  require_operator_name
  operator_exists || return 1
  operator_home=$(/usr/sbin/pw usershow -n "$operator" | awk -F: '{ print $(NF-1) }')
  [ -n "$operator_home" ] || die "could not determine home for operator $operator"
  operator_harry="$operator_home/.harry"
  [ -n "${HP_EXIT_CONFIG:-}" ] || config="$operator_harry/test-host.yaml"
}

resolve_operator() {
  if [ -f "$operator_marker" ]; then
    marker_operator=$(sed -n 's/^operator=//p' "$operator_marker" | head -n 1)
    [ -n "$marker_operator" ] && operator=$marker_operator
  fi
  set_operator_paths || die "phase-exit operator $operator does not exist; run prepare first"
}

ensure_operator() {
  require_operator_name
  operator_created=0
  if ! operator_exists; then
    execute /usr/sbin/pw useradd -n "$operator" -g wheel -d "/home/$operator" -s /bin/sh -m
    [ "$last_code" -eq 0 ] || die "creating operator $operator failed"
    operator_created=1
  fi
  set_operator_paths || die "operator lookup failed after creation"
  harry_group_existed=0; /usr/sbin/pw groupshow harry >/dev/null 2>&1 && harry_group_existed=1
  in_harry_before=0
  if [ "$harry_group_existed" -eq 1 ] &&
    id -Gn "$operator" 2>/dev/null | tr ' ' '\n' | grep -qx harry; then
    in_harry_before=1
  fi
  printf 'operator=%s\ncreated=%s\nharry_group_existed=%s\nin_harry_before=%s\n' \
    "$operator" "$operator_created" "$harry_group_existed" "$in_harry_before" >"$operator_marker"
  chmod 0600 "$operator_marker"
  ensure_operator_private_dirs
}

ensure_operator_private_dirs() {
  [ -n "$operator_home" ] || die "operator home is not resolved"
  mkdir -p "$operator_home" "$operator_harry" "$operator_harry/state" "$operator_harry/logs"
  for path in "$operator_harry" "$operator_harry/state" "$operator_harry/logs"; do
    chown "$operator" "$path"; chmod 0700 "$path"
  done
}

export_operator_cli_env() {
  export HP_EXIT_OPERATOR="$operator" HP_EXIT_OPERATOR_HOME="$operator_home" HP_EXIT_REAL_CLI="$root_cli"
  export HP_EXIT_OPERATOR_PATH="$operator_home:$repo_root/bin:/bin:/sbin:/usr/bin:/usr/sbin:/usr/local/bin"
}

configure_operator_cli() {
  root_cli=$cli; cli="$repo_root/scripts/phase-exit/operator-cli.sh"
  [ -x "$cli" ] || die "operator CLI wrapper $cli is not executable"
  export_operator_cli_env
}

begin_root_publish_cli() {
  [ -n "$root_cli" ] || die "root CLI is not resolved"
  operator_wrapper_cli=$cli; chown -R root "$data_dir" "$log_dir"; cli=$root_cli
}

end_root_publish_cli() {
  chown -R "$operator" "$data_dir" "$log_dir"; cli=$operator_wrapper_cli; operator_wrapper_cli=
}

wait_for_helper_socket() {
  i=0; while [ "$i" -lt 30 ]; do [ -S "$helper_socket" ] && return 0; i=$((i + 1)); sleep 1; done
  die "helper socket $helper_socket did not appear"
}

wait_for_helper_stopped() {
  i=0; while [ "$i" -lt 30 ]; do [ ! -S "$helper_socket" ] && return 0; i=$((i + 1)); sleep 1; done
  die "helper socket $helper_socket is still present"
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
  root_cli=$(meta_value root_cli)
  operator=$(meta_value operator)
  operator_home=$(meta_value operator_home)
  operator_harry="$operator_home/.harry"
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
  [ -n "$operator_home" ] && [ -n "$config" ] || resolve_operator
  [ -f "$config" ] || die "test configuration $config is missing"
  dataset=$(config_value zfs.dataset)
  data_dir=$(config_value paths.state)
  log_dir=$(config_value paths.log)
  lo_if=$(config_value network.jail.interface)
  lo_subnet=$(config_value network.jail.cidr)
  ext_if=$(config_value network.published-interface)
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
  [ "$data_dir" = "$operator_harry/state" ] ||
    die "refusing data directory '$data_dir': it must be $operator_harry/state"
  [ "$log_dir" = "$operator_harry/logs" ] ||
    die "refusing log directory '$log_dir': it must be $operator_harry/logs"
  case "$port" in
    '' | *[!0-9]*) die "HP_EXIT_PORT must be numeric" ;;
  esac
  [ "$port" -ge 1 ] && [ "$port" -le 65535 ] ||
    die "HP_EXIT_PORT must be between 1 and 65535"
}

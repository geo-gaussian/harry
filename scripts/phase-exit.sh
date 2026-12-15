#!/bin/sh

# Run and clean up a Phase 1 exit hardware cycle on the dedicated test host.
#
# Usage:
#   scripts/phase-exit.sh prepare
#   scripts/phase-exit.sh run
#   scripts/phase-exit.sh resume
#   scripts/phase-exit.sh clean [-y]
#
# `prepare` recreates the Phase 1 operator-owned prerequisites on a clean host:
# the test configuration, the harry-potter pf anchors with a backup, and the
# devfs ruleset. `run` preflights the test host, builds the CLI, resets any
# partial previous run, runs the host checker and performs the pre-reboot
# hardware flow. `resume` runs after the reboot, verifies reconciliation and
# cleans the test resources. `clean` restores the host to a clean FreeBSD 14.5
# state with no harry-potter artefacts.
#
# Environment:
#   HP_EXIT_CONFIG          test configuration (default /root/.harry-potter/test-host.yaml)
#   HP_EXIT_CLI             CLI binary (default bin/harry-potter)
#   HP_EXIT_ROLLBACK_BE     retained rollback boot environment (auto-detected when unset)
#   HP_EXIT_PORT            published host port (default 8080)
#   HP_EXIT_ARTEFACTS       transcript directory (default artefacts/phase-exit)
#   HP_EXIT_SKIP_BUILD      set to 1 to reuse bin/harry-potter
#   HP_EXIT_LAN_CONFIRMED   set to 1 after the second LAN host fetch succeeds
#   HP_EXIT_YES             set to 1 to skip clean confirmation and SSH prompt

set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
config=${HP_EXIT_CONFIG:-${HOME:-/root}/.harry-potter/test-host.yaml}
cli=${HP_EXIT_CLI:-bin/harry-potter}
port=${HP_EXIT_PORT:-8080}
artefacts=${HP_EXIT_ARTEFACTS:-$repo_root/artefacts/phase-exit}
yes=${HP_EXIT_YES:-0}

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
  awk -v key="$1" '
    $1 == key ":" {
      value = $2
      gsub(/["\047]/, "", value)
      print value
      exit
    }' "$config"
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

resolve_cli() {
  case "$cli" in
    /*) ;;
    *) cli="$repo_root/$cli" ;;
  esac
  [ -x "$cli" ] || die "CLI $cli is not executable; run make build"
}

list_boot_environments() {
  if command -v bectl >/dev/null 2>&1; then
    bectl list -H 2>/dev/null || true
  elif command -v beadm >/dev/null 2>&1; then
    beadm list -H 2>/dev/null || true
  fi
}

resolve_rollback_be() {
  environments=$(list_boot_environments)
  if [ -z "${HP_EXIT_ROLLBACK_BE:-}" ]; then
    if printf '%s\n' "$environments" | awk '{print $1}' | grep -qx pre-14.5; then
      rollback_be=pre-14.5
    else
      rollback_be=$(printf '%s\n' "$environments" |
        awk '$1 ~ /^14\.4-RELEASE/ { print $1; exit }')
      [ -n "$rollback_be" ] ||
        die "set HP_EXIT_ROLLBACK_BE to the retained rollback environment (bectl list)"
    fi
  else
    rollback_be=$HP_EXIT_ROLLBACK_BE
    printf '%s\n' "$environments" | awk '{print $1}' | grep -qx "$rollback_be" ||
      die "rollback environment $rollback_be was not found (bectl list)"
  fi
}

check_repo_state() {
  if git -C "$repo_root" rev-parse --git-dir >/dev/null 2>&1; then
    [ "$(git -C "$repo_root" rev-parse --abbrev-ref HEAD 2>/dev/null || true)" = "HEAD" ] ||
      say "branch: $(git -C "$repo_root" rev-parse --abbrev-ref HEAD 2>/dev/null || true)"
    say "commit: $(git -C "$repo_root" rev-parse HEAD 2>/dev/null || true)"
    if [ -n "$(git -C "$repo_root" status --porcelain --untracked-files=no 2>/dev/null || true)" ]; then
      die "repository has uncommitted changes; commit or reset before running"
    fi
  fi
}

check_pf_anchor() {
  if ! /sbin/pfctl -sA 2>/dev/null | grep -Eq '^[[:space:]]*harry-potter[[:space:]]*$'; then
    die "pf anchor harry-potter is missing; add it to /etc/pf.conf once (Phase 1 manual prerequisite)"
  fi
  if ! /sbin/pfctl -sn 2>/dev/null | grep -Fq 'rdr-anchor "harry-potter/*"'; then
    die 'rdr-anchor "harry-potter/*" is missing from /etc/pf.conf'
  fi
  if ! /sbin/pfctl -sr 2>/dev/null | grep -Fq 'anchor "harry-potter/*"'; then
    die 'anchor "harry-potter/*" is missing from /etc/pf.conf'
  fi
}

ensure_devfs() {
  rules=/etc/devfs.rules
  backup=/etc/devfs.rules.pre-harry-potter
  marker=/etc/devfs.rules.harry-potter-created
  if grep -Eq '^[[:space:]]*\[harry-potter=[0-9]+\][[:space:]]*$' "$rules" 2>/dev/null; then
    say "devfs ruleset harry-potter is already defined"
    return 0
  fi
  if [ -f "$rules" ]; then
    if [ ! -f "$backup" ]; then
      cp -p "$rules" "$backup"
    fi
  else
    : >"$rules"
    : >"$marker"
  fi
  used=$(sed -n 's/^[[:space:]]*\[[^]]*=\([0-9][0-9]*\)\][[:space:]]*$/\1/p' "$rules" 2>/dev/null || true)
  number=10
  while printf '%s\n' "$used" | grep -qx "$number" 2>/dev/null; do
    number=$((number + 1))
  done
  {
    printf '\n[harry-potter=%s]\n' "$number"
    printf 'add include $devfsrules_hide_all\n'
    printf 'add include $devfsrules_unhide_basic\n'
    printf 'add include $devfsrules_unhide_login\n'
  } >>"$rules"
  run_ok /usr/sbin/service devfs restart
  say "added [harry-potter=$number] to $rules and reloaded devfs"
}

strip_netif_block() {
  netif=/etc/rc.conf.d/netif
  [ -f "$netif" ] || return 0
  awk '/^# BEGIN harry-potter$/ { skip=1; next }
       /^# END harry-potter$/ { skip=0; next }
       !skip { print }' "$netif" >"$netif.harry-potter.tmp"
  if [ -s "$netif.harry-potter.tmp" ]; then
    cp "$netif.harry-potter.tmp" "$netif"
  else
    rm -f "$netif"
  fi
  rm -f "$netif.harry-potter.tmp"
}

flush_jail_anchors() {
  for anchor in $(/sbin/pfctl -sA 2>/dev/null |
    awk 'substr($1, 1, 13) == "harry-potter/" && length($1) == 23 { print $1 }'); do
    /sbin/pfctl -a "$anchor" -F all 2>/dev/null || true
  done
}

stop_named_jails() {
  for jail_name in demo oneshot interactive rc web oob reboot-demo; do
    if /usr/sbin/jail -r "$jail_name" >/dev/null 2>&1; then
      say "removed leftover jail $jail_name"
    fi
  done
}

reset_test_state() {
  say "== resetting the disposable test state =="
  stop_named_jails
  flush_jail_anchors
  strip_netif_block
  /sbin/ifconfig "$lo_if" destroy 2>/dev/null || true
  run_ok "$repo_root/scripts/test-env.sh" teardown
  run_ok "$repo_root/scripts/test-env.sh" setup
  /bin/rm -rf "$data_dir" "$log_dir"
  /bin/rm -f /tmp/hp-pf-sr-before /tmp/hp-pf-sn-before \
    /tmp/hp-pf-sr-during /tmp/hp-pf-sn-during
  say "test state reset to clean pool $pool ($dataset)"
}

run_host_checker() {
  say "== host checker =="
  run_ok env HP_TEST_ROLLBACK_BE="$rollback_be" HP_TEST_CONFIG="$config" \
    "$repo_root/scripts/check-test-host.sh"
  require_output "PASS: all automated checks passed"
}

validate_id() {
  case "$1" in
    *[!0-9a-f]*) die "jail identifier '$1' is not lowercase hexadecimal" ;;
  esac
  [ "${#1}" -eq 10 ] || die "jail identifier '$1' is not 10 characters"
}

wait_ps_status() {
  wait_name=$1
  wait_status=$2
  wait_limit=${3:-10}
  wait_i=0
  while [ "$wait_i" -lt "$wait_limit" ]; do
    set +e
    wait_out=$("$cli" --config "$config" ps -a 2>&1)
    wait_code=$?
    set -e
    if [ "$wait_code" -eq 0 ] &&
      printf '%s\n' "$wait_out" | grep -F "$wait_name" | grep -F "$wait_status" >/dev/null; then
      printf '%s\n' "$wait_out" | tee -a "$log_file"
      last_output=$wait_out
      return 0
    fi
    wait_i=$((wait_i + 1))
    sleep 1
  done
  die "jail $wait_name did not reach '$wait_status'"
}

expect_dataset() {
  run_ok /sbin/zfs list -H -o name "$1"
  [ "$last_output" = "$1" ] || die "dataset $1 is missing"
}

expect_missing_dataset() {
  execute /sbin/zfs list -H -o name "$1"
  if [ "$last_code" -eq 0 ]; then
    die "dataset $1 still exists"
  fi
  say "dataset $1 is absent"
}

wait_fetch_ok() {
  fetch_url=$1
  deadline=$(($(date +%s) + 5))
  while :; do
    set +e
    fetch_out=$(/usr/bin/fetch -q -o - "$fetch_url" 2>&1)
    fetch_code=$?
    set -e
    if [ "$fetch_code" -eq 0 ] && printf '%s' "$fetch_out" | grep -qF 'ok'; then
      say "fetch $fetch_url returned ok"
      return 0
    fi
    [ "$(date +%s)" -lt "$deadline" ] ||
      die "published port was not reachable at $fetch_url within 5 seconds"
    sleep 1
  done
}

wait_fetch_closed() {
  fetch_url=$1
  deadline=$(($(date +%s) + 5))
  while :; do
    set +e
    fetch_out=$(/usr/bin/fetch -q -o - "$fetch_url" 2>&1)
    fetch_code=$?
    set -e
    if [ "$fetch_code" -ne 0 ]; then
      say "fetch $fetch_url refused after stop"
      return 0
    fi
    [ "$(date +%s)" -lt "$deadline" ] ||
      die "published port was still reachable at $fetch_url after 5 seconds"
    sleep 1
  done
}

perform_host_setup() {
  say "== host-setup =="
  run_ok "$cli" --config "$config" host-setup --dry-run
  require_output "would change: create dataset $dataset/potions"
  require_output "would change: create dataset $dataset/jails"
  require_output "would change: create data directory $data_dir"
  require_output "check: pf anchor: harry-potter"
  require_output "check: devfs ruleset: harry-potter"
  expect_missing_dataset "$dataset/potions"
  if [ -e "$data_dir" ]; then
    die "dry run created $data_dir"
  fi

  run_ok "$cli" --config "$config" host-setup
  require_output "change: create dataset $dataset/potions"
  require_output "change: create dataset $dataset/jails"
  require_output "change: create data directory $data_dir"
  expect_dataset "$dataset/potions"
  expect_dataset "$dataset/jails"
  [ -d "$data_dir" ] || die "host-setup did not create $data_dir"
  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "

  run_ok "$cli" --config "$config" host-setup
  require_output "check: datasets: $dataset is initialised"
  require_not_output "change:"
  require_not_output "would change:"
}

perform_image() {
  say "== pull and image checks =="
  run_ok "$cli" --config "$config" pull freebsd:14.5-RELEASE
  pull_output=$last_stdout
  identity=$(printf '%s\n' "$pull_output" | sed -n '1p')
  image_dataset=$(printf '%s\n' "$pull_output" | sed -n '2p')
  case "$identity" in
    freebsd:14.5-RELEASE@sha256:*) ;;
    *) die "unexpected pull identity '$identity'" ;;
  esac
  case "$image_dataset" in
    "$dataset"/potions/*) ;;
    *) die "unexpected image dataset '$image_dataset'" ;;
  esac
  write_meta image_identity "$identity"
  write_meta image_dataset "$image_dataset"

  run_ok "$cli" --config "$config" images
  require_output "freebsd:14.5-RELEASE"
  require_output "sha256:"

  run_ok /sbin/zfs list -H -o name -t snapshot "$image_dataset"
  require_output "$image_dataset@base"
  run_ok /sbin/zfs get -H -o value harry-potter:identity "$image_dataset"
  require_output "freebsd:14.5-RELEASE@sha256:"
  run_ok /sbin/zfs get -H -o value harry-potter:encoding "$image_dataset"
  [ "$last_output" = "1" ] || die "harry-potter:encoding is '$last_output', want 1"

  cp -p "$data_dir/images.json" "$run_dir/images-before-repeat.json"
  run_ok "$cli" --config "$config" pull freebsd:14.5-RELEASE
  [ "$last_stdout" = "$pull_output" ] || die "repeated pull output changed"
  cmp -s "$data_dir/images.json" "$run_dir/images-before-repeat.json" ||
    die "repeated pull changed images.json"
}

perform_lifecycle() {
  say "== lifecycle =="
  run_ok "$cli" --config "$config" run -d --name demo freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 300'
  demo_id=$last_output
  validate_id "$demo_id"
  run_ok "$cli" --config "$config" ps
  require_output "$demo_id"
  require_output "demo"
  require_output "freebsd:14.5-RELEASE"
  require_output "running"
  demo_address=$(printf '%s\n' "$last_output" | awk '$2 == "demo" { print $4; exit }')
  [ -n "$demo_address" ] || die "could not read the demo address from ps"
  write_meta jail_address "$demo_address"
  run_ok /sbin/ifconfig "$lo_if"
  require_output "$demo_address"
  run_expect 7 "$cli" --config "$config" exec demo /bin/sh -c 'exit 7'

  run_ok "$cli" --config "$config" run -d --name oneshot freebsd:14.5-RELEASE \
    /bin/sh -c 'exit 3'
  validate_id "$last_output"
  wait_ps_status oneshot "exited (3)" 10
  run_ok "$cli" --config "$config" rm oneshot

  execute_input hello "$cli" --config "$config" run -i --name interactive \
    freebsd:14.5-RELEASE /bin/sh -c 'read line; echo $line; exit 5'
  [ "$last_code" -eq 5 ] || die "interactive run exited $last_code, want 5"
  require_output "hello"
  run_ok "$cli" --config "$config" rm interactive

  run_ok "$cli" --config "$config" run -d --name rc --runtime rc freebsd:14.5-RELEASE
  validate_id "$last_output"
  wait_limit=30
  wait_i=0
  last_exec=
  while [ "$wait_i" -lt "$wait_limit" ]; do
    set +e
    last_exec=$("$cli" --config "$config" exec rc /bin/sh -c true 2>&1)
    exec_code=$?
    set -e
    [ "$exec_code" -eq 0 ] && break
    wait_i=$((wait_i + 1))
    sleep 1
  done
  if [ "$wait_i" -ge "$wait_limit" ]; then
    say "last rc exec error: $last_exec"
    execute "$cli" --config "$config" ps -a
    run_ok /usr/sbin/jls
    die "run-control jail rc did not accept exec"
  fi
  run_ok "$cli" --config "$config" exec rc /usr/sbin/sysrc -f /etc/rc.conf cron_enable=YES
  wait_i=0
  cron_found=0
  while [ "$wait_i" -lt "$wait_limit" ]; do
    processes=$(/usr/sbin/jexec rc /bin/ps -ax 2>/dev/null || true)
    case "$processes" in
      *cron*)
        cron_found=1
        break
        ;;
    esac
    wait_i=$((wait_i + 1))
    sleep 1
  done
  [ "$cron_found" -eq 1 ] || die "cron process did not appear in the run-control jail"
  say "run-control jail cron process is running"
  run_ok "$cli" --config "$config" exec rc /usr/sbin/service cron status
  run_ok "$cli" --config "$config" ps
  require_output "rc"
  require_output "running"
  run_ok "$cli" --config "$config" stop rc
  run_ok "$cli" --config "$config" rm rc

  execute "$cli" --config "$config" rm demo
  [ "$last_code" -ne 0 ] || die "rm removed a running jail"
  require_output "stop it first"
  run_ok "$cli" --config "$config" stop demo
  execute "$cli" --config "$config" exec demo /bin/sh -c 'true'
  [ "$last_code" -ne 0 ] || die "exec succeeded on a stopped jail"
  require_output "jail is not running"
  run_ok "$cli" --config "$config" ps -a
  require_output "demo"
  require_output "stopped"
  run_ok "$cli" --config "$config" rm demo
  execute "$cli" --config "$config" rm demo
  [ "$last_code" -ne 0 ] || die "second rm succeeded"
  require_output "not found"

  expect_missing_dataset "$dataset/jails/$demo_id"
  run_ok /sbin/ifconfig "$lo_if"
  require_not_output "$demo_address"
  run_ok "$cli" --config "$config" ps -a
  require_not_output "demo"
}

perform_port_checks() {
  say "== published port and LAN path =="
  run_ok /sbin/pfctl -sr
  printf '%s\n' "$last_output" >"$run_dir/pf-sr-before.txt"
  run_ok /sbin/pfctl -sn
  printf '%s\n' "$last_output" >"$run_dir/pf-sn-before.txt"

  run_ok "$cli" --config "$config" run -d --name web -p "$port:80" \
    freebsd:14.5-RELEASE /bin/sh -c 'while true; do printf "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok" | /usr/bin/nc -4 -l 80; done'
  web_id=$last_output
  validate_id "$web_id"
  wait_fetch_ok "http://127.0.0.1:$port/"

  run_ok "$cli" --config "$config" ps
  require_output "web"
  require_output "$port->80/tcp"
  web_address=$(printf '%s\n' "$last_output" | awk '$2 == "web" { print $4; exit }')
  [ -n "$web_address" ] || die "could not read the web address from ps"

  run_ok /sbin/pfctl -P -a "harry-potter/$web_id" -sn
  require_output "$ext_if"
  require_output "lo0"
  require_output "$web_address"
  require_output "$port"
  require_output "port 80"

  run_ok /sbin/pfctl -sr
  [ "$last_output" = "$(cat "$run_dir/pf-sr-before.txt")" ] ||
    die "publishing changed the main filter ruleset"
  run_ok /sbin/pfctl -sn
  [ "$last_output" = "$(cat "$run_dir/pf-sn-before.txt")" ] ||
    die "publishing changed the main translation ruleset"

  lan_ip=$(/sbin/ifconfig "$ext_if" | awk '/inet / { print $2; exit }')
  [ -n "$lan_ip" ] || die "no IPv4 address on $ext_if"
  lan_url="http://$lan_ip:$port/"
  say "Published URL for the second LAN host: $lan_url"
  if [ "${HP_EXIT_LAN_CONFIRMED:-0}" = 1 ]; then
    say "LAN confirmation supplied by HP_EXIT_LAN_CONFIRMED=1"
  else
    while :; do
      printf 'phase-exit: Fetch %s from a second LAN host and confirm it returns ok. Type yes to continue: ' "$lan_url" >&2
      IFS= read -r answer || die "LAN confirmation was not provided"
      case "$answer" in
        y | Y | yes | YES)
          say "operator confirmed the second LAN host fetch at $lan_url"
          break
          ;;
      esac
    done
  fi

  run_ok "$cli" --config "$config" stop web
  wait_fetch_closed "http://127.0.0.1:$port/"
  run_ok /sbin/pfctl -sA
  require_not_output "harry-potter/$web_id"
  say "jail sub-anchor harry-potter/$web_id is gone after stop"
  run_ok "$cli" --config "$config" rm web
  run_ok "$cli" --config "$config" ps -a
  require_not_output "web"
}

perform_out_of_band() {
  say "== out-of-band removal =="
  run_ok "$cli" --config "$config" run -d --name oob freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 300'
  oob_id=$last_output
  validate_id "$oob_id"
  run_ok /usr/sbin/jail -r oob
  run_ok "$cli" --config "$config" ps -a
  oob_row=$(printf '%s\n' "$last_output" | awk '$2 == "oob" { print; exit }')
  case "$oob_row" in
    *stopped* | *error*) ;;
    *) die "out-of-band jail was not reported stopped or in error: '$oob_row'" ;;
  esac
  case "$oob_row" in
    *running*) die "out-of-band jail was still reported running" ;;
  esac
  run_ok "$cli" --config "$config" rm oob
  expect_missing_dataset "$dataset/jails/$oob_id"
}

prepare_reboot() {
  say "== reboot preparation =="
  run_ok "$cli" --config "$config" run -d --name reboot-demo freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 300'
  reboot_id=$last_output
  validate_id "$reboot_id"
  write_meta reboot_id "$reboot_id"
  run_ok "$cli" --config "$config" ps
  require_output "reboot-demo"
  require_output "running"
  say "Pinned host flow prepared. Reboot the host now with: shutdown -r now"
  say "After SSH returns, run: $0 resume"
}

run_cycle() {
  require_freebsd
  require_root
  setup_new_run
  say "== phase-exit run ($(date -u +%Y-%m-%dT%H:%M:%SZ)) =="
  cd "$repo_root"
  check_repo_state
  load_test_config
  resolve_rollback_be
  write_meta config "$config"
  write_meta cli "$cli"
  write_meta dataset "$dataset"
  write_meta data_dir "$data_dir"
  write_meta log_dir "$log_dir"
  write_meta loopback_interface "$lo_if"
  write_meta loopback_subnet "$lo_subnet"
  write_meta external_interface "$ext_if"
  write_meta port "$port"
  write_meta rollback_be "$rollback_be"

  if [ "${HP_EXIT_SKIP_BUILD:-0}" != 1 ]; then
    run_ok make build
  fi
  resolve_cli
  require_interface_matches_default_route
  check_pf_anchor
  ensure_devfs
  reset_test_state
  run_host_checker
  perform_host_setup
  perform_image
  perform_lifecycle
  perform_port_checks
  perform_out_of_band
  prepare_reboot
  say "transcript: $log_file"
}

require_interface_matches_default_route() {
  default_if=$(/sbin/route -n get default 2>/dev/null |
    awk '/interface:/ { print $2; exit }')
  [ -n "$default_if" ] || die "no default route interface"
  [ "$default_if" = "$ext_if" ] ||
    die "external_interface is '$ext_if' but the default route uses '$default_if'"
}

resume_cycle() {
  require_freebsd
  require_root
  load_latest_run
  load_meta
  [ -n "${config:-}" ] && [ -n "${dataset:-}" ] || die "run metadata is incomplete"
  validate_test_values
  case "$cli" in
    /*) ;;
    *) cli="$repo_root/$cli" ;;
  esac
  say "== phase-exit resume ($(date -u +%Y-%m-%dT%H:%M:%SZ)) =="
  say "commit: $(git -C "$repo_root" rev-parse HEAD 2>/dev/null || true)"

  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "

  if ! /sbin/zpool list -H -o name "$pool" >/dev/null 2>&1; then
    [ -f /tmp/harry-potter-test.img ] ||
      die "pool $pool is absent and /tmp/harry-potter-test.img is missing; cannot reattach"
    run_ok /sbin/mdconfig -a -t vnode -f /tmp/harry-potter-test.img
    run_ok /sbin/zpool import "$pool"
  fi

  run_ok "$cli" --config "$config" ps -a
  reboot_row=$(printf '%s\n' "$last_output" | awk '$2 == "reboot-demo" { print; exit }')
  case "$reboot_row" in
    *stopped* | *error*) ;;
    *) die "reboot-demo was not reported stopped or in error: '$reboot_row'" ;;
  esac
  case "$reboot_row" in
    *running*) die "reboot-demo was still reported running after reboot" ;;
  esac
  run_ok "$cli" --config "$config" rm reboot-demo
  expect_missing_dataset "$dataset/jails/$reboot_id"
  run_ok "$cli" --config "$config" rmi freebsd:14.5-RELEASE
  expect_missing_dataset "$image_dataset"

  for name in demo oneshot interactive rc web oob reboot-demo; do
    run_ok "$cli" --config "$config" ps -a
    require_not_output "$name"
  done
  run_ok "$cli" --config "$config" images
  require_not_output "freebsd:14.5-RELEASE"
  run_ok /usr/sbin/jls
  require_not_output "azkaban/jails"
  run_ok /sbin/zfs list -r -H -o name "$dataset"
  require_output "$dataset"
  require_output "$dataset/potions"
  require_output "$dataset/jails"
  if printf '%s\n' "$last_output" | grep -Eq "^$dataset/(potions|jails)/"; then
    die "datasets remain below $dataset"
  fi
  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "
  if [ -n "${jail_address:-}" ]; then
    require_not_output "$jail_address"
  fi
  execute /sbin/pfctl -sA
  if printf '%s\n' "$last_output" | grep -Eq 'harry-potter/[0-9a-f]{10}'; then
    die "per-jail pf anchors remain"
  fi
  for state_file in jails.json ports.json images.json; do
    [ -f "$data_dir/$state_file" ] || continue
    say "--- $data_dir/$state_file"
    cat "$data_dir/$state_file" | tee -a "$log_file"
  done
  say "Phase 1 hardware exit run complete. Transcript: $log_file"
  say "Next, run: $0 clean"
}

strip_devfs_block() {
  rules=/etc/devfs.rules
  backup=/etc/devfs.rules.pre-harry-potter
  marker=/etc/devfs.rules.harry-potter-created
  if [ -f "$marker" ]; then
    rm -f "$rules" "$marker"
  elif [ -f "$backup" ]; then
    cp -p "$backup" "$rules"
    rm -f "$backup"
  elif [ -f "$rules" ] &&
    grep -Eq '^[[:space:]]*\[harry-potter=[0-9]+\][[:space:]]*$' "$rules"; then
    awk '
      /^[[:space:]]*\[harry-potter=[0-9]+\][[:space:]]*$/ { skip=1; next }
      skip {
        if ($0 ~ /^[[:space:]]*$/) { next }
        if ($0 ~ /^[[:space:]]*add include \$devfsrules_hide_all[[:space:]]*$/ ||
            $0 ~ /^[[:space:]]*add include \$devfsrules_unhide_basic[[:space:]]*$/ ||
            $0 ~ /^[[:space:]]*add include \$devfsrules_unhide_login[[:space:]]*$/) { next }
        skip=0
      }
      { print }' "$rules" >"$rules.harry-potter.tmp"
    if [ -s "$rules.harry-potter.tmp" ]; then
      cp "$rules.harry-potter.tmp" "$rules"
    else
      rm -f "$rules"
    fi
    rm -f "$rules.harry-potter.tmp"
  fi
}

strip_test_pf_rules() {
  awk '
    /harry-potter/ { next }
    /10\.1\.10\.0\/24/ { next }
    /^[[:space:]]*pass[[:space:]]+out[[:space:]]+on[[:space:]]+[^[:space:]]+[[:space:]]+inet[[:space:]]+from[[:space:]]+any[[:space:]]+to[[:space:]]+any[[:space:]]+keep[[:space:]]+state[[:space:]]*$/ { next }
    { print }
  ' "$1"
}

remove_test_pf_config() {
  current_pf=/etc/pf.conf
  backup_pf=/etc/pf.conf.pre-harry-potter
  saved_pf=/tmp/pf.conf.pre-cleanup
  if grep -Eq 'harry-potter|10\.1\.10\.0/24' "$current_pf" 2>/dev/null; then
    cp -p "$current_pf" "$saved_pf"
    flush_jail_anchors
    /sbin/pfctl -a harry-potter/test -F all 2>/dev/null || true
    /sbin/pfctl -a harry-potter -F all 2>/dev/null || true
    if [ -f "$backup_pf" ]; then
      cp -p "$backup_pf" "$current_pf"
      say "restored $current_pf from $backup_pf"
    else
      say "$backup_pf is missing; removing managed test rules from $current_pf"
      strip_test_pf_rules "$current_pf" >"$current_pf.harry-potter.tmp"
      if [ -s "$current_pf.harry-potter.tmp" ]; then
        cp "$current_pf.harry-potter.tmp" "$current_pf"
      else
        : >"$current_pf"
        say "$current_pf is now empty; pf_enable in /etc/rc.conf is left unchanged"
      fi
      rm -f "$current_pf.harry-potter.tmp"
    fi
    if ! /sbin/pfctl -nf "$current_pf"; then
      cp -p "$saved_pf" "$current_pf"
      die "restored $current_pf failed pfctl -nf; previous ruleset restored"
    fi
    /sbin/pfctl -f "$current_pf"
    rm -f "$backup_pf" "$current_pf.pre-bhyve-nat" "$saved_pf"
    if [ "$yes" -ne 1 ] && [ "${HP_EXIT_YES:-0}" != 1 ]; then
      confirm_yes "Verify that a new SSH session works after reloading pf." ||
        die "SSH was not confirmed; inspect the console before continuing"
    fi
    run_ok /usr/sbin/service sshd status
    execute /usr/bin/sockstat -4 -l
    printf '%s\n' "$last_output" | grep -Eq ':22[[:space:]]' ||
      die "sshd is not listening on port 22 after pf reload"
  else
    say "no harry-potter or test rules in $current_pf; nothing to restore"
    rm -f "$backup_pf" "$saved_pf"
  fi
}

prepare_pf_anchors() {
  pf_conf=/etc/pf.conf
  backup=/etc/pf.conf.pre-harry-potter
  tmp="$pf_conf.harry-potter.tmp"
  has_rdr=0
  has_filter=0
  if [ -f "$pf_conf" ]; then
    grep -Fq 'rdr-anchor "harry-potter/*"' "$pf_conf" && has_rdr=1
    grep -Fq 'anchor "harry-potter/*"' "$pf_conf" && has_filter=1
  fi
  if [ "$has_rdr" -eq 1 ] && [ "$has_filter" -eq 1 ]; then
    say "$pf_conf already contains the harry-potter anchors"
  else
    if [ -f "$pf_conf" ]; then
      other=$(sed -e 's/#.*$//' "$pf_conf" |
        awk 'NF && $0 != "rdr-anchor \"harry-potter/*\"" && $0 != "anchor \"harry-potter/*\"" { print }')
      if [ -n "$other" ]; then
        die "$pf_conf contains other active rules; add the rdr-anchor and anchor lines manually"
      fi
    fi
    if [ ! -f "$backup" ]; then
      if [ -f "$pf_conf" ]; then
        cp -p "$pf_conf" "$backup"
      else
        : >"$backup"
      fi
    fi
    {
      printf 'rdr-anchor "harry-potter/*"\n'
      printf 'anchor "harry-potter/*"\n'
      if [ -f "$pf_conf" ]; then
        awk 'NF && $0 !~ /^[[:space:]]*#/ { next } { print }' "$pf_conf"
      fi
    } >"$tmp"
    if ! /sbin/pfctl -nf "$tmp"; then
      rm -f "$tmp"
      die "candidate $tmp failed pfctl -nf"
    fi
    cat "$tmp" >"$pf_conf"
    rm -f "$tmp"
    say "added harry-potter anchors to $pf_conf (backup $backup)"
  fi
  if ! /sbin/pfctl -nf "$pf_conf"; then
    die "$pf_conf failed pfctl -nf"
  fi
  run_ok /sbin/pfctl -f "$pf_conf"
  run_ok /sbin/pfctl -sA
  require_output "harry-potter"
  run_ok /sbin/pfctl -sn
  require_output 'rdr-anchor "harry-potter/*"'
  run_ok /sbin/pfctl -sr
  require_output 'anchor "harry-potter/*"'
  run_ok /usr/sbin/service sshd status
  execute /usr/bin/sockstat -4 -l
  printf '%s\n' "$last_output" | grep -Eq ':22[[:space:]]' ||
    die "sshd is not listening on port 22 after pf reload"
}

prepare_cycle() {
  require_freebsd
  require_root
  setup_prepare_log
  say "== phase-exit prepare ($(date -u +%Y-%m-%dT%H:%M:%SZ)) =="
  cd "$repo_root"
  say "commit: $(git -C "$repo_root" rev-parse HEAD 2>/dev/null || true)"

  default_if=$(/sbin/route -n get default 2>/dev/null |
    awk '/interface:/ { print $2; exit }')
  [ -n "$default_if" ] || die "no default route interface"
  template="$repo_root/docs/test-host-config.yaml"
  [ -f "$template" ] || die "test configuration template $template is missing"
  if [ -f "$config" ]; then
    say "test configuration $config already exists; validating"
  else
    mkdir -p "$(dirname "$config")"
    sed -e "s/^[[:space:]]*external_interface:.*/  external_interface: $default_if/" \
      "$template" >"$config"
    chmod 600 "$config"
    say "created $config with external_interface $default_if"
  fi
  load_test_config
  require_interface_matches_default_route
  prepare_pf_anchors
  ensure_devfs
  say "Phase 1 exit prerequisites prepared. Next, run: $0 run"
  say "transcript: $log_file"
}

clean_bhyve() {
  vm_name=${HP_VM_NAME:-freebsd145}
  vm_switch=${HP_VM_SWITCH:-test}
  boot_pool=$(/sbin/zfs list -H -o name 2>/dev/null |
    sed -n 's#/ROOT/default$##p' | head -n 1 || true)
  [ -n "$boot_pool" ] || boot_pool=zroot
  vm_dataset=${HP_VM_DATASET:-$boot_pool/vm}
  current_vm_dir=
  if command -v sysrc >/dev/null 2>&1; then
    current_vm_dir=$(sysrc -n vm_dir 2>/dev/null || true)
  fi
  dataset_exists=0
  if /sbin/zfs list -H -o name "$vm_dataset" >/dev/null 2>&1; then
    dataset_exists=1
  fi
  if [ "$dataset_exists" -eq 1 ] || [ -n "$current_vm_dir" ]; then
    if [ -x "$repo_root/scripts/bhyve-test-env.sh" ]; then
      execute "$repo_root/scripts/bhyve-test-env.sh" destroy
    fi
    if command -v vm >/dev/null 2>&1 && [ -n "$current_vm_dir" ]; then
      execute vm switch destroy "$vm_switch"
      execute vm list
      if printf '%s\n' "$last_output" | awk -v name="$vm_name" '$1 == name { found=1 } END { exit !found }'; then
        die "guest $vm_name still exists"
      fi
      execute vm switch list
      if printf '%s\n' "$last_output" | awk -v name="$vm_switch" '$1 == name { found=1 } END { exit !found }'; then
        die "switch $vm_switch still exists"
      fi
    fi
  else
    say "bhyve test guest configuration is already absent; skipping vm cleanup"
  fi
  if [ "$dataset_exists" -eq 1 ]; then
    mountpoint=$(/sbin/zfs get -H -o value mountpoint "$vm_dataset" 2>/dev/null || true)
    if [ "$mountpoint" = "/vm" ]; then
      execute /sbin/zfs destroy -r "$vm_dataset"
    else
      say "leaving $vm_dataset: mountpoint '$mountpoint' is not /vm"
    fi
  fi
  if command -v sysrc >/dev/null 2>&1; then
    if [ "$current_vm_dir" = "zfs:$vm_dataset" ]; then
      execute sysrc -x vm_dir
      execute sysrc -x vm_enable
    elif [ "$(sysrc -n vm_dir 2>/dev/null || true)" = "zfs:$vm_dataset" ]; then
      execute sysrc -x vm_dir
      execute sysrc -x vm_enable
    fi
  fi
  rmdir /vm 2>/dev/null || true
}

verify_clean_host() {
  say "== clean-host verification =="
  run_ok /bin/freebsd-version -kru
  execute /sbin/zpool list -H -o name "$pool"
  if [ "$last_code" -eq 0 ]; then
    die "pool $pool still exists"
  fi
  say "pool $pool is absent"

  execute /sbin/mdconfig -l
  if [ "$last_code" -eq 0 ]; then
    for unit in $last_output; do
      detail=$(/sbin/mdconfig -lv -u "$unit" 2>/dev/null || true)
      case "$detail" in
        *"/tmp/harry-potter-test.img"*) die "md device $unit still backs the test pool image" ;;
      esac
    done
  fi

  run_ok /usr/sbin/jls
  if printf '%s\n' "$last_output" | grep -Eq 'azkaban/jails|demo|reboot-demo'; then
    die "test jails remain"
  fi
  execute /sbin/ifconfig "$lo_if"
  if [ "$last_code" -eq 0 ]; then
    die "loopback interface $lo_if still exists"
  fi

  for file in /etc/pf.conf /etc/devfs.rules /etc/rc.conf.d/netif; do
    [ -f "$file" ] || continue
    execute /usr/bin/grep -n 'harry-potter' "$file"
    if [ "$last_code" -eq 0 ]; then
      die "$file still contains harry-potter"
    fi
  done
  for kind in -sA -sr -sn; do
    execute /sbin/pfctl "$kind"
    if printf '%s\n' "$last_output" | grep -q 'harry-potter'; then
      die "live pf $kind still contains harry-potter"
    fi
  done
  for path in "$data_dir" "$log_dir" "$config" \
    /tmp/harry-potter-test.img \
    /etc/pf.conf.pre-harry-potter /etc/devfs.rules.pre-harry-potter; do
    [ ! -e "$path" ] || die "$path still exists"
  done
  say "clean host verification passed"
}

clean_cycle() {
  require_freebsd
  require_root
  setup_clean_log
  if [ -f "$config" ]; then
    load_test_config
  else
    load_meta
    [ -n "${dataset:-}" ] || dataset=hp-test/azkaban
    [ -n "${data_dir:-}" ] || data_dir=/var/db/harry-potter-test
    [ -n "${log_dir:-}" ] || log_dir=/var/log/harry-potter-test
    [ -n "${lo_if:-}" ] || lo_if=lo1
    [ -n "${ext_if:-}" ] || ext_if=em0
    [ -n "${port:-}" ] || port=8080
    pool=${dataset%%/*}
    validate_test_values
    config=${config:-/root/.harry-potter/test-host.yaml}
  fi
  say "== phase-exit clean ($(date -u +%Y-%m-%dT%H:%M:%SZ)) =="
  say "host: $(hostname) dataset: $dataset data_dir: $data_dir loopback: $lo_if"

  confirm_yes "Tear down the test host and restore clean FreeBSD configuration." ||
    die "clean cancelled"
  cd "$repo_root"
  stop_named_jails
  remove_test_pf_config
  strip_devfs_block
  run_ok /usr/sbin/service devfs restart

  clean_bhyve
  run_ok "$repo_root/scripts/test-env.sh" teardown
  /bin/rm -rf "$data_dir" "$log_dir"
  /bin/rm -f "$config"
  rmdir "$(dirname "$config")" 2>/dev/null || true
  strip_netif_block
  /sbin/ifconfig "$lo_if" destroy 2>/dev/null || true
  /bin/rm -f /tmp/hp-pf-sr-before /tmp/hp-pf-sn-before \
    /tmp/hp-pf-sr-during /tmp/hp-pf-sn-during /tmp/netif.clean \
    /tmp/pf.conf.pre-cleanup
  /bin/rm -f /etc/devfs.rules.pre-harry-potter \
    /etc/devfs.rules.harry-potter-created

  if [ -f "$repo_root/Makefile" ]; then
    execute make uninstall
    execute make clean
  fi
  verify_clean_host
  say "Clean-host teardown complete. Transcript: $log_file"
}

case "$action" in
  prepare)
    prepare_cycle
    ;;
  run)
    run_cycle
    ;;
  resume)
    resume_cycle
    ;;
  clean)
    clean_cycle
    ;;
  *)
    usage
    ;;
esac

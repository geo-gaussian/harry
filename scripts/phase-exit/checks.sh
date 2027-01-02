#!/bin/sh
# Host and verification helpers sourced by scripts/phase-exit.sh.

strip_netif_block() {
  netif=/etc/rc.conf.d/netif
  [ -f "$netif" ] || return 0
  awk -f "$repo_root/scripts/awk/phase-exit-strip-netif.awk" "$netif" >"$netif.harry.tmp"
  if [ -s "$netif.harry.tmp" ]; then
    cp "$netif.harry.tmp" "$netif"
  else
    rm -f "$netif"
  fi
  rm -f "$netif.harry.tmp"
}

flush_jail_anchors() {
  for anchor in $(/sbin/pfctl -a harry -sA 2>/dev/null |
    awk '$1 ~ /^harry\// { print $1 }'); do
    /sbin/pfctl -a "$anchor" -F all 2>/dev/null || true
  done
}

stop_named_jails() {
  for jail_name in demo oneshot interactive rc web oob reboot-demo phase2-exit-app phase2-exit-web \
    phase3-demo phase3-renamed phase3-oneshot phase3-kill phase3-prune phase3-obs phase3-vol \
    phase3-source phase3-inherit phase3-imagevol phase3-source-image phase3-committed \
    phase3-imported phase3-system-prune phase4-bootstrap-default phase4-bootstrap-image-override \
    phase4-bootstrap-command-override phase4-package phase4-cap-off phase4-cap-on phase4-cap-bad \
    phase4-cap-denied phase4-vnet phase4-default phase4-badpub; do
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
  ensure_operator_private_dirs
  /bin/rm -f /tmp/hp-pf-sr-before /tmp/hp-pf-sn-before \
    /tmp/hp-pf-sr-during /tmp/hp-pf-sn-during
  say "test state reset to clean pool $pool ($dataset)"
}

run_host_checker() {
  say "== host checker =="
  run_ok env HP_TEST_ROLLBACK_BE="$rollback_be" HP_TEST_CONFIG="$config" \
    "$repo_root/scripts/quality-checks/test-host.sh"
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

require_interface_matches_default_route() {
  default_if=$(/sbin/route -n get default 2>/dev/null |
    awk '/interface:/ { print $2; exit }')
  [ -n "$default_if" ] || die "no default route interface"
  [ "$default_if" = "$ext_if" ] ||
    die "external_interface is '$ext_if' but the default route uses '$default_if'"
}

check_repo_state() {
  if git -C "$repo_root" rev-parse --git-dir >/dev/null 2>&1; then
    if [ -n "$(git -C "$repo_root" status --porcelain --untracked-files=no 2>/dev/null || true)" ]; then
      die "repository has uncommitted changes; commit or reset before running"
    fi
  fi
}

record_environment() {
  env_branch=$(git -C "$repo_root" rev-parse --abbrev-ref HEAD 2>/dev/null || true)
  env_commit=$(git -C "$repo_root" rev-parse HEAD 2>/dev/null || true)
  env_arch=$(uname -m)
  env_release=$(freebsd-version -kru 2>/dev/null | tr '\n' ' ' | sed 's/[[:space:]]*$//')
  say "branch: ${env_branch:-unknown}"
  say "commit: ${env_commit:-unknown}"
  say "architecture: $env_arch"
  say "freebsd-version -kru: $env_release"
  if [ -n "${run_dir:-}" ]; then
    write_meta branch "$env_branch"
    write_meta commit "$env_commit"
    write_meta architecture "$env_arch"
    write_meta release "$env_release"
  fi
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

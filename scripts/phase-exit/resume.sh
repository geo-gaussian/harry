#!/bin/sh
# Resume subcommand for scripts/phase-exit.sh.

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
  record_environment

  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "

  if ! /sbin/zpool list -H -o name "$pool" >/dev/null 2>&1; then
    [ -f /tmp/harry-test.img ] ||
      die "pool $pool is absent and /tmp/harry-test.img is missing; cannot reattach"
    run_ok /sbin/mdconfig -a -t vnode -f /tmp/harry-test.img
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

  run_ok "$cli" --config "$config" ps -a
  for name in demo oneshot interactive rc web oob reboot-demo phase2-exit-app phase2-exit-web \
    phase3-demo phase3-renamed phase3-oneshot phase3-kill phase3-prune phase3-obs phase3-vol \
    phase3-source phase3-inherit phase3-imagevol phase3-source-image phase3-committed \
    phase3-imported phase3-system-prune; do
    require_not_output "$name"
  done
  run_ok "$cli" --config "$config" images
  require_not_output "freebsd:14.5-RELEASE"
  require_not_output "phase2-exit:"
  require_not_output "phase3-exit:"
  run_ok /usr/sbin/jls
  require_not_output "harry/jails"
  run_ok /sbin/zfs list -r -H -o name "$dataset"
  require_output "$dataset"
  require_output "$dataset/images"
  require_output "$dataset/jails"
  require_output "$dataset/layers"
  require_output "$dataset/build"
  if printf '%s\n' "$last_output" | grep -Eq "^$dataset/(images|jails|layers|build|volumes)/"; then
    die "datasets remain below $dataset"
  fi
  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "
  if [ -n "${jail_address:-}" ]; then
    require_not_output "$jail_address"
  fi
  execute /sbin/pfctl -sA
  if printf '%s\n' "$last_output" | grep -Eq 'harry/[0-9a-f]{10}'; then
    die "per-jail pf anchors remain"
  fi
  for state_file in jails.json ports.json images.json builds.json volumes.json; do
    [ -f "$data_dir/$state_file" ] || continue
    say "--- $data_dir/$state_file"
    cat "$data_dir/$state_file" | tee -a "$log_file"
  done
  say "Phase exit hardware run complete. Transcript: $log_file"
  say "Next, run: $0 clean"
}

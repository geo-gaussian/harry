#!/bin/sh
# Resume subcommand for scripts/phase-exit.sh.
# cspell:ignore drwx

resume_cycle() {
  require_freebsd
  require_root
  load_latest_run
  load_meta
  [ -n "${config:-}" ] && [ -n "${dataset:-}" ] && [ -n "${operator_home:-}" ] ||
    die "run metadata is incomplete"
  validate_test_values
  case "$cli" in
    /*) ;;
    *) cli="$repo_root/$cli" ;;
  esac
  [ -n "${root_cli:-}" ] || die "run metadata is missing root_cli"
  export_operator_cli_env
  say "== phase-exit resume ($(date -u +%Y-%m-%dT%H:%M:%SZ)) =="
  record_environment

  wait_for_helper_socket
  run_ok /usr/sbin/service potter status
  run_ok /usr/bin/id -Gn "$operator"
  require_output "harry"
  run_ok /bin/ls -ld "$helper_policy" "$helper_state" "$helper_runtime"
  require_output "-rw-------"
  require_output "drwx------"

  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "

  if ! /sbin/zpool list -H -o name "$pool" >/dev/null 2>&1; then
    [ -f /tmp/harry-test.img ] ||
      die "pool $pool is absent and /tmp/harry-test.img is missing; cannot reattach"
    run_ok /sbin/mdconfig -a -t vnode -f /tmp/harry-test.img
    run_ok /sbin/zpool import "$pool"
  fi

  run_ok "$root_cli" helper repair --dry-run
  run_ok "$root_cli" helper repair -y
  run_ok "$cli" --config "$config" network inspect --format '{{.bridge}}' harry
  reboot_bridge=$last_stdout
  run_ok /sbin/ifconfig "$reboot_bridge"
  require_output "inet 10.0.0.1"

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
  run_ok "$cli" --config "$config" network inspect --format '{{.memberships}}' harry
  [ "$last_stdout" = "[]" ] || die "default network retained memberships after reboot"
  run_ok "$cli" --config "$config" rmi freebsd:14.5-RELEASE
  expect_missing_dataset "$image_dataset"

  run_ok "$cli" --config "$config" ps -a
  for name in demo oneshot interactive rc web oob reboot-demo phase2-exit-app phase2-exit-web \
    phase3-demo phase3-renamed phase3-oneshot phase3-kill phase3-prune phase3-obs phase3-vol \
    phase3-source phase3-inherit phase3-imagevol phase3-source-image phase3-committed \
    phase3-imported phase3-system-prune phase4-bootstrap-default phase4-bootstrap-image-override \
    phase4-bootstrap-command-override phase4-package phase4-cap-off phase4-cap-on phase4-cap-bad \
    phase4-cap-denied phase4-vnet phase4-default phase4-badpub; do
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
  execute /sbin/pfctl -a harry -sA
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

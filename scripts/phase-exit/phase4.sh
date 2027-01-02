#!/bin/sh
# Phase 4 helper, configuration and shared scenario helpers.
# cspell:ignore drwx
phase4_render_policy() {
  phase4_tmp="${helper_policy}.phase4-tmp"
  mkdir -p "$(dirname "$helper_policy")"; chmod 0700 "$(dirname "$helper_policy")"
  (umask 077; awk -v dataset="$dataset" -v iface="$ext_if" -v runtime="$2" -v caps="$1" \
    -f "$repo_root/scripts/awk/phase-exit-config-render.awk" \
    "$repo_root/internal/helper/templates/potter.yaml.in" >"$phase4_tmp")
  chmod 0600 "$phase4_tmp"; mv "$phase4_tmp" "$helper_policy"
}
phase4_restart_helper() {
  run_ok /usr/sbin/service potter stop; wait_for_helper_stopped
  run_ok /usr/sbin/service potter start; wait_for_helper_socket
}
phase4_require_no_build_residue() {
  run_ok "$cli" --config "$config" ps -a
  require_not_output "hp-build-"
  for build_conf in /var/run/harry/jails/hp-build-*.conf; do
    [ -e "$build_conf" ] || continue
    die "build config $build_conf remains"
  done
  execute /usr/sbin/jls name
  require_not_output "hp-build-"
  execute /bin/sh -c '/sbin/ifconfig -l | tr " " "\n" | grep -Eq "^hv[0-9a-f]{8}[ab]$"'
  [ "$last_code" -ne 0 ] || die "ephemeral epair interfaces remain"
  if [ -f "$data_dir/builds.json" ]; then
    grep -Eq '"builds"[[:space:]]*:[[:space:]]*(\[\]|null)' "$data_dir/builds.json" ||
      die "active build transaction remains in $data_dir/builds.json"
  fi
}
phase4_copy_fixture() { /bin/rm -rf "$1"; cp -R "$2" "$1"; }
perform_phase4_helper_bootstrap() {
  say "== Phase 4 helper bootstrap and rootless access =="
  [ ! -e "$helper_policy" ] || die "helper policy $helper_policy already exists; start from a clean host"
  phase4_render_policy "sysvshm, sysvsem, sysvmsg" "/var/run/harry, /var/run/harry/jails"
  run_ok "$root_cli" helper setup --dry-run
  require_output "check: policy: $helper_policy"
  require_output "would change: create rc.d script /usr/local/etc/rc.d/potter"
  require_output "would change: create rc.conf enable flag /etc/rc.conf.d/potter"
  require_output "would change: start potter service"
  [ ! -e /usr/local/etc/rc.d/potter ] || die "helper setup dry-run wrote the rc.d script"
  [ ! -S "$helper_socket" ] || die "helper setup dry-run created the socket"
  run_ok "$root_cli" helper setup -y
  require_output "change: create rc.d script /usr/local/etc/rc.d/potter"
  require_output "change: create rc.conf enable flag /etc/rc.conf.d/potter"
  require_output "change: start potter service"
  wait_for_helper_socket
  run_ok /usr/sbin/service potter status
  run_ok /usr/bin/stat -f '%Sp:%Su:%Sg' "$helper_socket"
  [ "$last_output" = "srw-rw----:root:harry" ] || die "helper socket is not root:harry 0660"
  run_ok /bin/ls -ld "$helper_policy"; require_output "-rw-------"
  run_ok /bin/ls -ld "$helper_state" "$helper_runtime"; require_output "drwx------"
  run_ok "$root_cli" helper setup -y; require_output "check: policy: $helper_policy"
  require_output "check: service: potter is running"; require_not_output "change:"
  execute "$cli" --config "$config" helper setup --dry-run
  [ "$last_code" -ne 0 ] || die "unprivileged helper setup succeeded"
  require_output "requires root"
  id -Gn "$operator" 2>/dev/null | tr ' ' '\n' | grep -qx harry ||
    run_ok /usr/sbin/pw groupmod harry -m "$operator"
  run_ok /usr/bin/id -Gn "$operator"; require_output "harry"
  phase4_render_policy "sysvshm, sysvsem, sysvmsg" \
    "/var/run/harry, /var/run/harry/jails, $operator_harry"
  phase4_restart_helper; run_ok /usr/sbin/service potter status
  run_ok /usr/sbin/service potter stop; wait_for_helper_stopped
  execute "$cli" --config "$config" host-setup --dry-run -y
  [ "$last_code" -ne 0 ] || die "host-setup succeeded while the helper was stopped"
  require_output "helper is unavailable"
  run_ok /usr/sbin/service potter start; wait_for_helper_socket
  grep -q '^# PROVIDE: potter$' /usr/local/etc/rc.d/potter ||
    die "potter rc.d script is not ordered for boot"
}
perform_phase4_config_checks() {
  say "== Phase 4 configuration migration and private paths =="
  run_ok /bin/ls -ld "$operator_harry" "$operator_harry/state" "$operator_harry/logs"
  require_output "drwx------"
  phase4_bad="$operator_harry/invalid-legacy.yaml"
  printf 'data_dir: /tmp/legacy\n' >"$phase4_bad"
  chown "$operator" "$phase4_bad"; chmod 0600 "$phase4_bad"
  execute "$cli" --config "$phase4_bad" images
  [ "$last_code" -ne 0 ] || die "legacy data_dir configuration was accepted"
  require_output 'legacy key "data_dir"'
  printf 'paths:\n  state: /var/db/harry\n  log: %s\n' "$log_dir" >"$phase4_bad"
  chown "$operator" "$phase4_bad"; chmod 0600 "$phase4_bad"
  execute "$cli" --config "$phase4_bad" images
  [ "$last_code" -ne 0 ] || die "legacy root state path was accepted"
  require_output "legacy v0.2.0 path"
  execute /usr/bin/env HARRY_DATA_DIR=/tmp/legacy "$cli" --config "$config" images
  [ "$last_code" -ne 0 ] || die "legacy HARRY_DATA_DIR was accepted"
  require_output "legacy environment variable"
  rm -f "$phase4_bad"
}
perform_phase4_checks() {
  perform_phase4_bootstrap_builds
  perform_phase4_capabilities
  perform_phase4_live_output
  perform_phase4_networks
}

#!/bin/sh
# Prepare subcommand for scripts/phase-exit.sh.

prepare_cycle() {
  require_freebsd
  require_root
  setup_prepare_log
  say "== phase-exit prepare ($(date -u +%Y-%m-%dT%H:%M:%SZ)) =="
  cd "$repo_root"
  record_environment

  default_if=$(/sbin/route -n get default 2>/dev/null |
    awk '/interface:/ { print $2; exit }')
  [ -n "$default_if" ] || die "no default route interface"
  template="$repo_root/docs/test-host-config.yaml"
  [ -f "$template" ] || die "test configuration template $template is missing"

  ensure_operator
  config=${HP_EXIT_CONFIG:-$operator_harry/test-host.yaml}
  if [ -f "$config" ]; then
    say "test configuration $config already exists; validating"
  else
    mkdir -p "$(dirname "$config")"
    awk -v state="$operator_harry/state" -v logpath="$operator_harry/logs" \
      -v iface="$default_if" \
      -f "$repo_root/scripts/awk/phase-exit-config-render.awk" "$template" >"$config"
    chmod 600 "$config"
    chown "$operator" "$config"
    say "created $config for operator $operator with published-interface $default_if"
  fi
  load_test_config
  require_interface_matches_default_route
  say "test configuration prepared for operator $operator; helper setup and host-setup run during run."
  say "transcript: $log_file"
}

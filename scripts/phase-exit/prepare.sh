#!/bin/sh
# Prepare subcommand for scripts/phase-exit.sh.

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
  say "Phase 1 test configuration prepared; host-setup owns the managed pf/devfs blocks during run."
  say "transcript: $log_file"
}

#!/bin/sh
# Phase 2 build scenarios sourced by scripts/phase-exit.sh.

execute_in_dir() {
  action_dir=$1
  shift
  say "\$ (cd $action_dir && $*)"
  stderr_file="$run_dir/.last-stderr"
  : >"$stderr_file"
  set +e
  last_stdout=$(cd "$action_dir" && "$@" 2>"$stderr_file")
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

phase2_require_no_layer_datasets() {
  execute /sbin/zfs list -H -o name -r "$dataset/layers"
  if [ "$last_code" -eq 0 ]; then
    leftover=$(printf '%s\n' "$last_output" |
      awk -v parent="$dataset/layers" '$0 != parent { print; exit }')
    [ -z "$leftover" ] || die "layer dataset remains: $leftover"
  fi
}

phase2_require_no_build_residue() {
  run_ok "$cli" --config "$config" ps -a
  if printf '%s\n' "$last_output" | grep -q 'hp-build-'; then
    die "ephemeral build jail remains"
  fi
  for build_conf in "$data_dir"/build/*.conf; do
    [ -e "$build_conf" ] || continue
    die "build config $build_conf remains"
  done
  if [ -f "$data_dir/builds.json" ]; then
    grep -Eq '"builds"[[:space:]]*:[[:space:]]*(\[\]|null)' "$data_dir/builds.json" ||
      die "active build transaction remains in $data_dir/builds.json"
  fi
  execute /sbin/zfs list -H -o name -r "$dataset/build"
  if [ "$last_code" -eq 0 ]; then
    leftover=$(printf '%s\n' "$last_output" |
      awk -v parent="$dataset/build" '$0 != parent { print; exit }')
    [ -z "$leftover" ] || die "working build dataset remains: $leftover"
  fi
  execute /sbin/ifconfig "$lo_if"
  inet_count=$(printf '%s\n' "$last_output" | grep -c 'inet ' || true)
  [ "$inet_count" -eq 1 ] || die "unexpected loopback addresses remain on $lo_if"
  for build_conf in "$helper_runtime"/hp-build-*.conf; do
    [ -e "$build_conf" ] || continue
    die "helper build config $build_conf remains"
  done
  execute /bin/sh -c \
    '/sbin/ifconfig -l | tr " " "\n" | grep -Eq "^hv[0-9a-f]{8}[ab]$"'
  if [ "$last_code" -eq 0 ]; then
    die "ephemeral build epair interfaces remain"
  fi
}

phase2_probe_response_file() {
  printf 'HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok' \
    >"$run_dir/phase2-probe.txt"
}

phase2_start_probe_server() {
  phase2_probe_port=18999
  if /usr/bin/sockstat -4 -l 2>/dev/null | grep -Eq "[:.]$phase2_probe_port[[:space:]]"; then
    die "port $phase2_probe_port is already in use on the test host"
  fi
  phase2_probe_response_file
  (exec /usr/bin/nc -N -4 -l "$phase2_probe_port" <"$run_dir/phase2-probe.txt" >/dev/null 2>&1) &
  phase2_probe_pid=$!
  trap 'phase2_stop_probe_server' EXIT INT TERM
  wait_i=0
  while [ "$wait_i" -lt 10 ]; do
    if /usr/bin/sockstat -4 -l 2>/dev/null | grep -Eq "[:.]$phase2_probe_port[[:space:]]"; then
      return 0
    fi
    wait_i=$((wait_i + 1))
    sleep 1
  done
  die "phase 2 probe server did not listen on 127.0.0.1:$phase2_probe_port"
}

phase2_stop_probe_server() {
  if [ -n "${phase2_probe_pid:-}" ]; then
    kill "$phase2_probe_pid" 2>/dev/null || true
    wait "$phase2_probe_pid" 2>/dev/null || true
    phase2_probe_pid=
  fi
  trap - EXIT INT TERM
}

perform_phase2_builds() {
  say "== Phase 2 build selection and scaffold =="
  phase2_selection_dir="$repo_root/e2e/testdata/phase2/selection/precedence"
  phase2_explicit_dir="$repo_root/e2e/testdata/phase2/selection/explicit"
  phase2_init_dir="$run_dir/phase2-init"
  phase2_config=$config
  case "$phase2_config" in
    /*) ;;
    *) phase2_config="$repo_root/$phase2_config" ;;
  esac
  /bin/rm -rf "$phase2_init_dir"
  mkdir -p "$phase2_init_dir"
  chown "$operator" "$phase2_init_dir"
  chmod 0700 "$phase2_init_dir"

  execute_in_dir "$phase2_init_dir" "$cli" --config "$phase2_config" init
  [ "$last_code" -eq 0 ] || die "harry init failed"
  require_output "wrote Jailfile"
  require_output "next: harry build"
  [ -f "$phase2_init_dir/Jailfile" ] || die "harry init did not write Jailfile"
  execute_in_dir "$phase2_init_dir" "$cli" --config "$phase2_config" init
  if [ "$last_code" -eq 0 ]; then
    die "harry init overwrote an existing Jailfile"
  fi
  require_output "already exists"
  execute_in_dir "$phase2_init_dir" "$cli" --config "$phase2_config" init --force
  [ "$last_code" -eq 0 ] || die "harry init --force failed"

  run_ok "$cli" --config "$config" build -t phase2-exit:selection "$phase2_selection_dir"
  require_output "using $phase2_selection_dir/Jailfile (bsd mode)"
  require_output "built phase2-exit:selection@sha256:"
  run_ok "$cli" --config "$config" rmi phase2-exit:selection

  run_ok "$cli" --config "$config" build -t phase2-exit:explicit \
    -f "$phase2_explicit_dir/custom.docker" "$phase2_explicit_dir"
  require_output "using $phase2_explicit_dir/custom.docker (docker mode)"
  require_output "built phase2-exit:explicit@sha256:"
  run_ok "$cli" --config "$config" rmi phase2-exit:explicit

  run_ok "$cli" --config "$config" build -t phase2-exit:strict \
    --strict-docker-mode "$phase2_selection_dir"
  require_output "using $phase2_selection_dir/Jailfile (docker mode)"
  require_output "built phase2-exit:strict@sha256:"
  run_ok "$cli" --config "$config" rmi phase2-exit:strict

  execute "$cli" --config "$config" build -t phase2-exit:conflict \
    --strict-docker-mode --strict-bsd-mode "$phase2_selection_dir"
  if [ "$last_code" -eq 0 ]; then
    die "build accepted both strict mode flags"
  fi
  require_output "cannot be combined"
  run_ok "$cli" --config "$config" images
  require_not_output "phase2-exit:conflict"

  say "== Phase 2 directives, modifiers, cache, tags and history =="
  phase2_context_dir="$run_dir/phase2-context"
  /bin/rm -rf "$phase2_context_dir"
  cp -R "$repo_root/e2e/testdata/phase2/context" "$phase2_context_dir"
  # Rootless rebuild comparisons read both layer trees as the operator, so keep
  # the copied fixture operator-readable; the E2E suite covers 0640 and 0600.
  sed -e 's/--chmod=640/--chmod=644/' \
    -e 's/^ADD bundle.tar.gz/ADD --chmod=644 bundle.tar.gz/' \
    "$phase2_context_dir/Jailfile" >"$phase2_context_dir/Jailfile.rootless"
  mv "$phase2_context_dir/Jailfile.rootless" "$phase2_context_dir/Jailfile"
  run_ok "$cli" --config "$config" build -t phase2-exit:app "$phase2_context_dir"
  require_output "using $phase2_context_dir/Jailfile (bsd mode)"
  require_output "built phase2-exit:app@sha256:"
  phase2_app_identity=$(printf '%s\n' "$last_stdout" | sed -n 's/^built //p' | tail -n 1)
  [ -n "$phase2_app_identity" ] || die "could not read the built image identity"

  run_ok "$cli" --config "$config" build -t phase2-exit:app "$phase2_context_dir"
  require_output "built $phase2_app_identity"
  printf 'ignored change\n' >>"$phase2_context_dir/payload/app.tmp"
  run_ok "$cli" --config "$config" build -t phase2-exit:app "$phase2_context_dir"
  require_output "built $phase2_app_identity"

  printf 'changed\n' >"$phase2_context_dir/files/a.txt"
  run_ok "$cli" --config "$config" build -t phase2-exit:app-v2 "$phase2_context_dir"
  require_output "built phase2-exit:app-v2@sha256:"
  phase2_v2_identity=$(printf '%s\n' "$last_stdout" | sed -n 's/^built //p' | tail -n 1)
  [ -n "$phase2_v2_identity" ] || die "could not read the invalidated image identity"
  [ "$phase2_v2_identity" != "$phase2_app_identity" ] ||
    die "changing a copied file did not invalidate the layer"
  run_ok "$cli" --config "$config" build --no-cache -t phase2-exit:app-v2 "$phase2_context_dir"
  require_output "built $phase2_v2_identity"

  run_ok "$cli" --config "$config" tag phase2-exit:app-v2 phase2-exit:alias
  require_output "phase2-exit:alias@sha256:"
  run_ok "$cli" --config "$config" history phase2-exit:app-v2
  require_output "LAYER"
  require_output "INSTRUCTION"
  require_output "ENV <redacted>"
  require_output "SHELL /usr/bin/env HP_SHELL=yes"
  require_output "CMD printf"
  require_not_output "do-not-print"
  run_ok "$cli" --config "$config" images
  require_output "phase2-exit:app"
  require_output "phase2-exit:app-v2"
  require_output "phase2-exit:alias"

  phase2_run_check='sleep 1; [ "$(id -u):$(id -g):$(pwd):$APP_HOME" = 1:1:/opt/app:/opt/app ]'
  run_ok "$cli" --config "$config" run -d --name phase2-exit-app \
    phase2-exit:app-v2 /bin/sh -c "$phase2_run_check"
  wait_ps_status phase2-exit-app "exited (0)" 10
  run_ok "$cli" --config "$config" rm phase2-exit-app
  run_ok "$cli" --config "$config" rmi phase2-exit:alias
  run_ok "$cli" --config "$config" history phase2-exit:app-v2
  require_output "LAYER"
  run_ok "$cli" --config "$config" rmi phase2-exit:app-v2
  run_ok "$cli" --config "$config" rmi phase2-exit:app
  run_ok "$cli" --config "$config" images
  require_not_output "phase2-exit:"
  phase2_require_no_build_residue
  phase2_require_no_layer_datasets

  say "== Phase 2 runtime directives, rejection and failure cleanup =="
  run_ok "$cli" --config "$config" build -t phase2-exit:directives \
    "$repo_root/e2e/testdata/phase2/deferred"
  require_output "built phase2-exit:directives@sha256:"
  require_not_output "warning: line"
  require_not_output "skipped"
  run_ok "$cli" --config "$config" inspect --format json phase2-exit:directives
  require_output '"stop_signal":"SIGTERM"'
  require_output '"/data"'
  require_output '"healthcheck"'
  run_ok "$cli" --config "$config" rmi phase2-exit:directives

  execute "$cli" --config "$config" build -t phase2-exit:phase6 \
    "$repo_root/e2e/testdata/phase2/invalid/phase6"
  if [ "$last_code" -eq 0 ]; then
    die "build accepted Phase 6 syntax"
  fi
  require_output "Phase 6"
  execute "$cli" --config "$config" build -t phase2-exit:fail \
    "$repo_root/e2e/testdata/phase2/failure/run-only"
  if [ "$last_code" -eq 0 ]; then
    die "build succeeded with a failing network RUN"
  fi
  require_output "status 1"
  run_ok "$cli" --config "$config" images
  require_not_output "phase2-exit:phase6"
  require_not_output "phase2-exit:fail"
  phase2_require_no_build_residue
  phase2_require_no_layer_datasets

  say "== Phase 2 network RUN and cache hit =="
  resolv_before="$run_dir/resolv.conf.before"
  if [ -f /etc/resolv.conf ]; then
    cp -p /etc/resolv.conf "$resolv_before"
  fi
  phase2_gateway=$(printf '%s\n' "$lo_subnet" |
    awk -F'[./]' '{ print $1 "." $2 "." $3 "." ($4 + 1) }')
  phase2_network_dir="$run_dir/phase2-network"
  /bin/rm -rf "$phase2_network_dir"
  mkdir -p "$phase2_network_dir"
  sed "s#http://127.0.0.1:18999/#http://$phase2_gateway:18999/#" \
    "$repo_root/e2e/testdata/phase2/network/Jailfile" >"$phase2_network_dir/Jailfile"
  chmod 0644 "$phase2_network_dir/Jailfile"
  phase2_start_probe_server
  run_ok "$cli" --config "$config" build -t phase2-exit:network "$phase2_network_dir"
  require_output "built phase2-exit:network@sha256:"
  phase2_network_identity=$(printf '%s\n' "$last_stdout" | sed -n 's/^built //p' | tail -n 1)
  phase2_stop_probe_server
  run_ok "$cli" --config "$config" build -t phase2-exit:network "$phase2_network_dir"
  require_output "built $phase2_network_identity"
  if [ -f "$resolv_before" ]; then
    cmp -s "$resolv_before" /etc/resolv.conf ||
      die "host resolver configuration changed during the network build"
  fi
  run_ok "$cli" --config "$config" rmi phase2-exit:network
  phase2_require_no_build_residue
  phase2_require_no_layer_datasets

  say "== Phase 2 built-image lifecycle and published port =="
  phase2_built_port=$((port + 1))
  [ "$phase2_built_port" -le 65535 ] ||
    die "HP_EXIT_PORT $port leaves no port for the built-image smoke"
  run_ok "$cli" --config "$config" build -t phase2-exit:web \
    "$repo_root/e2e/testdata/phase2/web"
  require_output "built phase2-exit:web@sha256:"
  # Published ports still apply host pf rules in the CLI, so run this scenario
  # on a root-owned network and restore operator state ownership afterwards.
  begin_root_publish_cli
  run_ok "$cli" --config "$config" network create --subnet 10.62.0.0/24 phase2-publish
  run_ok "$cli" --config "$config" run -d --name phase2-exit-web --network phase2-publish \
    -p "$phase2_built_port:80" phase2-exit:web
  phase2_web_id=$last_output
  validate_id "$phase2_web_id"
  wait_fetch_ok "http://127.0.0.1:$phase2_built_port/"
  run_ok "$cli" --config "$config" ps
  require_output "phase2-exit-web"
  require_output "phase2-exit:web"
  require_output "$phase2_built_port->80/tcp"
  require_output "running"
  run_ok "$cli" --config "$config" exec phase2-exit-web /bin/sh -c \
    'test -x /usr/local/bin/server.sh && echo ok'
  require_output "ok"
  run_ok "$cli" --config "$config" stop phase2-exit-web
  wait_fetch_closed "http://127.0.0.1:$phase2_built_port/"
  run_ok "$cli" --config "$config" rm phase2-exit-web
  run_ok "$cli" --config "$config" network rm phase2-publish
  run_ok "$cli" --config "$config" rmi phase2-exit:web
  end_root_publish_cli
  run_ok "$cli" --config "$config" ps -a
  require_not_output "phase2-exit-web"
  phase2_require_no_build_residue
  phase2_require_no_layer_datasets
  say "Phase 2 build scenarios complete"
}

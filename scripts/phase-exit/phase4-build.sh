#!/bin/sh
# Phase 4 package bootstrap, capability and live output scenarios.
# cspell:ignore nono Wextra
phase4_no_match() {
  execute /usr/bin/grep "$@"
  [ "$last_code" -ne 0 ] || die "unexpected match: $*"
}
perform_phase4_bootstrap_builds() {
  say "== Phase 4 package bootstrap and build VNET =="
  for variant in default image-override command-override; do
    ctx="$run_dir/phase4-bootstrap-$variant"
    phase4_copy_fixture "$ctx" "$repo_root/e2e/testdata/bootstrap/$variant"
    tag="phase4-exit:bootstrap-$variant"
    run_ok "$cli" --config "$config" build -t "$tag" "$ctx"; require_output "built $tag@sha256:"
    identity=$(printf '%s\n' "$last_stdout" | sed -n 's/^built //p' | tail -n 1)
    execute /usr/bin/grep -E '"ASSUME_ALWAYS_YES":[[:space:]]*"no"' "$data_dir/images.json"
    if [ "$variant" = image-override ]; then
      [ "$last_code" -eq 0 ] || die "image bootstrap override missing from metadata"
    else
      [ "$last_code" -ne 0 ] || die "transient bootstrap leaked into metadata"
    fi
    case "$variant" in
      default)
        check='sleep 1; test "$(cat /bootstrap-shell-default)$(cat /bootstrap-exec-default)" = yesyes' ;;
      image-override)
        check='sleep 1; test "$(cat /bootstrap-image-shell)$(cat /bootstrap-image-exec)" = nono' ;;
      command-override)
        check='sleep 1; test "$(cat /bootstrap-command-shell)$(cat /bootstrap-command-exec)" = nono' ;;
    esac
    name="phase4-bootstrap-$variant"
    run_ok "$cli" --config "$config" run -d --name "$name" "$tag" /bin/sh -c "$check"
    wait_ps_status "$name" "exited (0)" 10
    run_ok "$cli" --config "$config" rm "$name"
    run_ok "$cli" --config "$config" build -t "$tag" "$ctx"; require_output "built $identity"
    phase4_require_no_build_residue
    run_ok "$cli" --config "$config" rmi "$tag"
  done
  leak='ASSUME_ALWAYS_YES"?[[:space:]]*[:=][[:space:]]*"?yes'
  for file in "$data_dir/images.json" "$data_dir/events.jsonl" "$data_dir/builds.json" \
    "$helper_state/audit.jsonl"; do
    [ -f "$file" ] || continue
    phase4_no_match -E "$leak" "$file"
  done
  run_ok "$cli" --config "$config" images; require_not_output "phase4-exit:"
}
perform_phase4_capabilities() {
  say "== Phase 4 typed capabilities through the helper =="
  ctx="$run_dir/phase4-capabilities"
  phase4_copy_fixture "$ctx" "$repo_root/e2e/testdata/capabilities"
  run_ok /usr/bin/cc -O2 -Wall -Wextra -o "$ctx/ipc-probe" "$ctx/ipc_probe.c"; chmod 0755 "$ctx/ipc-probe"
  run_ok "$cli" --config "$config" build -t phase4-exit:capabilities "$ctx"
  require_output "built phase4-exit:capabilities@sha256:"
  run_ok "$cli" --config "$config" run -d --name phase4-cap-off phase4-exit:capabilities /bin/sleep 300
  wait_ps_status phase4-cap-off "running" 15
  run_ok "$cli" --config "$config" inspect --format json phase4-cap-off; require_output '"capabilities":[]'
  execute "$cli" --config "$config" exec phase4-cap-off /bin/ipc-probe shm 26101
  [ "$last_code" -ne 0 ] || die "default jail unexpectedly shared System V memory"
  require_output "Function not implemented"
  run_ok "$cli" --config "$config" stop phase4-cap-off; run_ok "$cli" --config "$config" rm phase4-cap-off
  run_ok "$cli" --config "$config" run -d --name phase4-cap-on --cap-add sysvipc \
    phase4-exit:capabilities /bin/sleep 300
  wait_ps_status phase4-cap-on "running" 15
  run_ok "$cli" --config "$config" inspect --format json phase4-cap-on
  require_output '"capabilities":["sysvmsg","sysvsem","sysvshm"]'
  run_ok "$cli" --config "$config" inspect \
    --format '{{range .capabilities}}{{.}},{{end}}' phase4-cap-on
  [ "$last_stdout" = "sysvmsg,sysvsem,sysvshm," ] || die "capability template is '$last_stdout'"
  run_ok /bin/cat "$helper_runtime/phase4-cap-on.conf"; require_output 'sysvshm = "new";'
  require_output 'sysvsem = "new";'; require_output 'sysvmsg = "new";'
  require_not_output "sysvipc"; require_not_output "inherit"; require_not_output "allow.sysvipc"
  for cap in "shm 26201" "sem 26202" "msg 26203"; do
    run_ok "$cli" --config "$config" exec phase4-cap-on /bin/ipc-probe $cap
  done
  run_ok "$cli" --config "$config" restart phase4-cap-on; require_output "phase4-cap-on"
  wait_ps_status phase4-cap-on "running" 15
  run_ok "$cli" --config "$config" stop phase4-cap-on; run_ok "$cli" --config "$config" start phase4-cap-on
  wait_ps_status phase4-cap-on "running" 15
  run_ok "$cli" --config "$config" inspect --format json phase4-cap-on
  require_output '"capabilities":["sysvmsg","sysvsem","sysvshm"]'
  run_ok "$cli" --config "$config" exec phase4-cap-on /bin/ipc-probe shm 26204
  execute "$cli" --config "$config" run -d --name phase4-cap-bad --cap-add ALL \
    phase4-exit:capabilities /bin/sleep 300
  [ "$last_code" -ne 0 ] || die "invalid capability token was accepted"; require_output "invalid jail capability"
  execute "$cli" --config "$config" update --cap-add sysvshm phase4-cap-on
  [ "$last_code" -ne 0 ] || die "capability update after creation was accepted"; require_output "--cap-add"
  phase4_render_policy "sysvshm, sysvsem" "/var/run/harry, /var/run/harry/jails, $operator_harry"
  phase4_restart_helper
  execute "$cli" --config "$config" run -d --name phase4-cap-denied --cap-add sysvmsg \
    phase4-exit:capabilities /bin/sleep 300
  [ "$last_code" -ne 0 ] || die "policy-denied capability was accepted"
  require_output "not allowed by policy"
  run_ok "$cli" --config "$config" ps -a; require_not_output "phase4-cap-denied"
  phase4_render_policy "sysvshm, sysvsem, sysvmsg" \
    "/var/run/harry, /var/run/harry/jails, $operator_harry"
  phase4_restart_helper
  run_ok /usr/bin/grep -F "capabilities=sysvmsg,sysvsem,sysvshm" "$helper_state/audit.jsonl"
  run_ok "$cli" --config "$config" stop phase4-cap-on; run_ok "$cli" --config "$config" rm phase4-cap-on
  [ ! -e "$helper_runtime/phase4-cap-on.conf" ] || die "capability jail config remains"
  run_ok "$cli" --config "$config" network inspect --format '{{.memberships}}' harry
  [ "$last_stdout" = "[]" ] || die "default network memberships remain after capability cleanup"
  run_ok "$cli" --config "$config" rmi phase4-exit:capabilities
  phase4_require_no_build_residue
}
perform_phase4_live_output() {
  say "== Phase 4 live RUN output and progress modes =="
  esc=$(printf '\033')
  ctx="$run_dir/phase4-live"
  phase4_copy_fixture "$ctx" "$repo_root/e2e/testdata/phase4/live"
  run_ok "$cli" --config "$config" build --progress plain -t phase4-exit:live "$ctx"
  require_output "phase4-live-out"; require_output "ansi- red -end"
  require_output "tail-no-newline"; require_not_output "phase4-secret"
  case "$last_stdout" in
    *"$esc"*) die "plain live output contains ANSI styling" ;;
  esac
  for file in "$data_dir/images.json" "$data_dir/events.jsonl" "$data_dir/builds.json" \
    "$helper_state/audit.jsonl" "$helper_state/ownership.json" "$helper_state/networks.json"; do
    [ -f "$file" ] || continue
    phase4_no_match -F "phase4-live-out" "$file"
  done
  for file in "$helper_state/audit.jsonl" "$helper_state/ownership.json" \
    "$helper_state/networks.json"; do
    [ -f "$file" ] || continue
    phase4_no_match -F "phase4-secret" "$file"
  done
  for marker in phase4-live-out phase4-secret; do
    [ -d "$log_dir" ] || continue
    phase4_no_match -R -F "$marker" "$log_dir"
  done
  phase4_require_no_build_residue
  run_ok "$cli" --config "$config" build --no-cache --progress rawjson \
    -t phase4-exit:live-json "$ctx"
  for output in '"type":"log"' '"stream":"stdout"' '"stream":"stderr"' \
    '"data":"phase4-live-out"' '"data":"secret ***"' '"data":"ansi- red -end"' \
    '"data":"tail-no-newline"'; do
    require_output "$output"
  done
  require_not_output "phase4-secret"; require_not_output "built "
  printf '%s\n' "$last_stdout" | awk '!/^\{.*\}$/ { bad = 1 } END { exit bad ? 1 : 0 }' ||
    die "raw JSON live output contains a non-object line"
  run_ok "$cli" --config "$config" build --progress rawjson -t phase4-exit:live-json "$ctx"
  require_not_output '"type":"log"'; require_output "\"identity\":\"phase4-exit:live-json@sha256:"
  run_ok "$cli" --config "$config" build --no-cache --quiet --keep-run-output \
    --progress rawjson -t phase4-exit:live-quiet "$ctx"
  [ "$(printf '%s\n' "$last_stdout" | wc -l | tr -d ' ')" -eq 1 ] || die "quiet output had more than one line"
  case "$last_stdout" in
    "built phase4-exit:live-quiet@sha256:"*) ;;
    *) die "quiet live output was '$last_stdout'" ;;
  esac
  require_not_output "phase4-live-out"; require_not_output "phase4-secret"
  ctx="$run_dir/phase4-live-fail"
  phase4_copy_fixture "$ctx" "$repo_root/e2e/testdata/phase4/failure"
  execute "$cli" --config "$config" build --progress plain --keep-run-output \
    -t phase4-exit:live-fail "$ctx"
  [ "$last_code" -ne 0 ] || die "failing live output build succeeded"
  require_output "phase4-fail-out"; require_output "phase4-fail-err"
  run_ok "$cli" --config "$config" images; require_not_output "phase4-exit:live-fail"
  phase4_require_no_build_residue
  for file in "$data_dir/events.jsonl" "$helper_state/audit.jsonl"; do
    [ -f "$file" ] || continue
    phase4_no_match -F "phase4-fail-out" "$file"
  done
  run_ok "$cli" --config "$config" rmi phase4-exit:live phase4-exit:live-json phase4-exit:live-quiet
  run_ok "$cli" --config "$config" images; require_not_output "phase4-exit:live"
}

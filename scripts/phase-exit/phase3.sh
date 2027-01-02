#!/bin/sh
# Phase 3 operational parity scenarios sourced by scripts/phase-exit.sh.

phase3_wait_exec() {
  phase3_exec_name=$1
  phase3_exec_want=$2
  shift 2
  phase3_exec_i=0
  while [ "$phase3_exec_i" -lt 15 ]; do
    set +e
    phase3_exec_out=$("$cli" --config "$config" exec "$phase3_exec_name" "$@" 2>&1)
    phase3_exec_code=$?
    set -e
    if [ "$phase3_exec_code" -eq 0 ] &&
      printf '%s\n' "$phase3_exec_out" | grep -F "$phase3_exec_want" >/dev/null; then
      printf '%s\n' "$phase3_exec_out" | tee -a "$log_file"
      last_output=$phase3_exec_out
      return 0
    fi
    phase3_exec_i=$((phase3_exec_i + 1))
    sleep 1
  done
  die "jail $phase3_exec_name did not produce '$phase3_exec_want'"
}

phase3_wait_logs() {
  phase3_log_name=$1
  phase3_log_want=$2
  phase3_log_i=0
  while [ "$phase3_log_i" -lt 15 ]; do
    set +e
    phase3_log_out=$("$cli" --config "$config" logs --tail 20 "$phase3_log_name" 2>&1)
    phase3_log_code=$?
    set -e
    if [ "$phase3_log_code" -eq 0 ] &&
      printf '%s\n' "$phase3_log_out" | grep -F "$phase3_log_want" >/dev/null; then
      printf '%s\n' "$phase3_log_out" | tee -a "$log_file"
      last_output=$phase3_log_out
      return 0
    fi
    phase3_log_i=$((phase3_log_i + 1))
    sleep 1
  done
  die "logs for $phase3_log_name did not contain '$phase3_log_want'"
}

perform_phase3_build_output() {
  say "== Phase 3 build progress and output modes =="
  phase3_context="$repo_root/e2e/testdata/phase3/output"
  phase3_esc=$(printf '\033')
  run_ok "$cli" --config "$config" build --progress plain -t phase3-exit:plain "$phase3_context"
  phase3_identity=$(printf '%s\n' "$last_stdout" | sed -n 's/^built //p' | tail -n 1)
  [ -n "$phase3_identity" ] || die "could not read the Phase 3 build identity"
  require_output "using $phase3_context/Jailfile (bsd mode)"
  require_output "[1/4] ENV <redacted> (cache miss)"
  require_output "warning: line 4: BSD mode stripped implicit setuid/setgid bits"
  require_output "built $phase3_identity"
  require_not_output "do-not-print"
  case "$last_stdout" in
    *"$phase3_esc"*) die "plain progress contains ANSI styling" ;;
  esac

  run_ok "$cli" --config "$config" build --progress plain -t phase3-exit:plain "$phase3_context"
  require_output "[1/4] ENV <redacted> (cache hit)"
  require_output "built $phase3_identity"
  require_not_output "(cache miss)"
  require_not_output "warning:"

  run_ok "$cli" --config "$config" build --no-cache --progress plain -t phase3-exit:plain "$phase3_context"
  require_output "[1/4] ENV <redacted> (cache rebuild)"
  require_output "warning: line 4: BSD mode stripped implicit setuid/setgid bits"
  require_output "built $phase3_identity"

  run_ok "$cli" --config "$config" build --quiet --progress rawjson -t phase3-exit:quiet "$phase3_context"
  [ "$(printf '%s\n' "$last_stdout" | wc -l | tr -d ' ')" -eq 1 ] ||
    die "quiet output had more than one line: '$last_stdout'"
  case "$last_stdout" in
    "built phase3-exit:quiet@sha256:"*) ;;
    *) die "quiet output was '$last_stdout', want only the built identity" ;;
  esac

  run_ok "$cli" --config "$config" build --no-cache --progress rawjson -t phase3-exit:json "$phase3_context"
  require_output '"type":"plan"'
  require_output '"type":"cache"'
  require_output '"type":"warning"'
  require_output '"type":"result"'
  require_output "\"identity\":\"phase3-exit:json@sha256:"
  require_not_output "using "
  require_not_output "built "
  require_not_output "do-not-print"
  printf '%s\n' "$last_stdout" |
    awk '!/^\{.*\}$/ { bad = 1 } END { exit bad ? 1 : 0 }' ||
    die "raw JSON output contains a non-object line"

  for phase3_mode in auto tty; do
    run_ok "$cli" --config "$config" build --progress "$phase3_mode" -t "phase3-exit:$phase3_mode" "$phase3_context"
    require_output "built phase3-exit:$phase3_mode@sha256:"
    case "$last_stdout" in
      *"$phase3_esc"*) die "$phase3_mode captured output contains ANSI styling" ;;
    esac
  done

  execute "$cli" --config "$config" build --progress bogus -t phase3-exit:invalid "$phase3_context"
  if [ "$last_code" -eq 0 ]; then
    die "invalid progress mode succeeded"
  fi
  require_output "unsupported progress mode"
  run_ok "$cli" --config "$config" images
  require_not_output "phase3-exit:invalid"
}

perform_phase3_lifecycle() {
  say "== Phase 3 lifecycle, structured output and updates =="
  phase3_rctl=0
  if [ "$(sysctl -n kern.racct.enable 2>/dev/null || printf '0')" = 1 ]; then
    phase3_rctl=1
  fi
  printf 'phase3-copy\n' >"$run_dir/phase3-hostfile"
  if [ "$phase3_rctl" -eq 1 ]; then
    run_ok "$cli" --config "$config" create --name phase3-demo --cpuset-cpus 0 --memory 128m \
      phase3-exit:plain /bin/sh -c 'sleep 300'
  else
    run_ok "$cli" --config "$config" create --name phase3-demo --cpuset-cpus 0 \
      phase3-exit:plain /bin/sh -c 'sleep 300'
  fi
  phase3_demo_id=$(printf '%s\n' "$last_stdout" | awk '{print $1}')
  validate_id "$phase3_demo_id"
  run_ok "$cli" --config "$config" ps -a
  require_output "phase3-demo"
  require_output "stopped"
  run_ok "$cli" --config "$config" start phase3-demo
  run_ok "$cli" --config "$config" ps
  require_output "phase3-demo"
  require_output "running"
  run_ok "$cli" --config "$config" pause phase3-demo
  run_ok "$cli" --config "$config" unpause phase3-demo
  run_ok "$cli" --config "$config" rename phase3-demo phase3-renamed
  run_ok "$cli" --config "$config" cp "$run_dir/phase3-hostfile" phase3-renamed:/tmp/phase3-hostfile
  run_ok "$cli" --config "$config" exec phase3-renamed /bin/cat /tmp/phase3-hostfile
  require_output "phase3-copy"
  run_ok "$cli" --config "$config" top phase3-renamed
  require_output "PID"
  run_ok "$cli" --config "$config" ps --format json
  require_output '"name":"phase3-renamed"'
  run_ok "$cli" --config "$config" inspect --format json phase3-renamed
  require_output '"name":"phase3-renamed"'
  require_output '"cpuset_cpus":"0"'
  require_output '"resources"'
  if [ "$phase3_rctl" -eq 1 ]; then
    require_output '"memory":"128m"'
    run_ok "$cli" --config "$config" update --cpuset-cpus all --memory 192m --restart on-failure:3 phase3-renamed
  else
    run_ok "$cli" --config "$config" update --cpuset-cpus all --restart on-failure:3 phase3-renamed
  fi
  run_ok "$cli" --config "$config" inspect --format json phase3-renamed
  require_output '"cpuset_cpus":"all"'
  require_output '"restart_policy"'
  if [ "$phase3_rctl" -eq 1 ]; then
    require_output '"memory":"192m"'
  fi
  execute "$cli" --config "$config" update --memory 0 phase3-renamed
  if [ "$last_code" -eq 0 ]; then
    die "invalid limit update succeeded"
  fi
  require_output "memory"
  run_ok "$cli" --config "$config" inspect --format json phase3-renamed
  require_output '"cpuset_cpus":"all"'
  run_ok "$cli" --config "$config" restart phase3-renamed
  require_output "phase3-renamed"
  require_output "running"
  run_ok "$cli" --config "$config" stop phase3-renamed
  run_ok "$cli" --config "$config" rm phase3-renamed
  expect_missing_dataset "$dataset/jails/$phase3_demo_id"

  run_ok "$cli" --config "$config" run -d --name phase3-oneshot freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 1; exit 4'
  wait_ps_status phase3-oneshot "exited (4)" 10
  run_ok "$cli" --config "$config" wait phase3-oneshot
  [ "$last_stdout" = "4" ] || die "wait printed '$last_stdout', want 4"
  run_ok "$cli" --config "$config" rm phase3-oneshot

  run_ok "$cli" --config "$config" run -d --name phase3-kill freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 300'
  run_ok "$cli" --config "$config" kill -s TERM phase3-kill
  wait_ps_status phase3-kill "stopped" 10
  run_ok "$cli" --config "$config" rm phase3-kill

  run_ok "$cli" --config "$config" create --name phase3-prune phase3-exit:plain \
    /bin/sh -c 'sleep 300'
  run_ok "$cli" --config "$config" jail prune --force
  run_ok "$cli" --config "$config" ps -a
  require_not_output "phase3-prune"
}

perform_phase3_observability() {
  say "== Phase 3 observability =="
  run_ok "$cli" --config "$config" run -d --name phase3-obs freebsd:14.5-RELEASE \
    /bin/sh -c 'echo phase3-out; echo phase3-err >&2; sleep 300'
  phase3_obs_id=$last_stdout
  validate_id "$phase3_obs_id"
  phase3_wait_logs phase3-obs phase3-out
  phase3_wait_logs phase3-obs phase3-err
  run_ok "$cli" --config "$config" logs --tail 10 --timestamps --details phase3-obs
  require_output "phase3-out"
  require_output "phase3-err"
  run_ok "$cli" --config "$config" stats --no-stream --format json
  require_output "phase3-obs"
  run_ok "$cli" --config "$config" system df --verbose
  require_output "SECTION"
  require_output "phase3-obs"
  run_ok "$cli" --config "$config" system info --format json
  require_output '"runtime"'
  require_output '"available"'
  run_ok "$cli" --config "$config" system events --since 1m --format json
  require_output "$phase3_obs_id"
  run_ok "$cli" --config "$config" stop phase3-obs
  run_ok "$cli" --config "$config" rm phase3-obs
}

perform_phase3_volumes() {
  say "== Phase 3 volumes, mounts and runtime directives =="
  mkdir -p "$run_dir/phase3-bind"
  printf 'phase3-bind\n' >"$run_dir/phase3-bind/host.txt"
  run_ok "$cli" --config "$config" volume create phase3-data
  require_output "phase3-data"
  run_ok "$cli" --config "$config" volume inspect --format json phase3-data
  require_output '"name":"phase3-data"'
  run_ok "$cli" --config "$config" run -d --name phase3-vol \
    -v phase3-data:/var/lib/app -v "$run_dir/phase3-bind:/host-ro:ro" \
    phase3-exit:plain /bin/sh -c 'echo phase3-vol-data > /var/lib/app/note; sleep 300'
  phase3_vol_id=$last_output
  validate_id "$phase3_vol_id"
  phase3_wait_exec phase3-vol phase3-vol-data /bin/cat /var/lib/app/note
  run_ok "$cli" --config "$config" exec phase3-vol /bin/cat /host-ro/host.txt
  require_output "phase3-bind"
  execute "$cli" --config "$config" exec phase3-vol /bin/sh -c 'echo denied > /host-ro/denied.txt'
  if [ "$last_code" -eq 0 ]; then
    die "read-only bind mount accepted a write"
  fi
  [ ! -e "$run_dir/phase3-bind/denied.txt" ] || die "read-only bind mount created a host file"
  run_ok "$cli" --config "$config" inspect --format json phase3-vol
  require_output '"origin":"explicit"'
  execute "$cli" --config "$config" volume rm phase3-data
  if [ "$last_code" -eq 0 ]; then
    die "volume rm removed an in-use volume"
  fi
  require_output "in use"
  run_ok "$cli" --config "$config" stop phase3-vol
  execute /sbin/umount -f "/$dataset/jails/$phase3_vol_id/var/lib/app"
  execute /sbin/umount -f "/$dataset/jails/$phase3_vol_id/host-ro"
  run_ok "$cli" --config "$config" rm phase3-vol
  run_ok "$cli" --config "$config" volume inspect --format json phase3-data
  require_output '"in_use":false'
  run_ok "$cli" --config "$config" create --name phase3-source -v phase3-data:/data \
    phase3-exit:plain /bin/sh -c 'sleep 300'
  phase3_source_id=$(printf '%s\n' "$last_output" | awk '{ print $1 }')
  validate_id "$phase3_source_id"
  run_ok "$cli" --config "$config" create --name phase3-inherit --volumes-from phase3-source \
    phase3-exit:plain /bin/sh -c 'sleep 300'
  phase3_inherit_id=$(printf '%s\n' "$last_output" | awk '{ print $1 }')
  validate_id "$phase3_inherit_id"
  run_ok "$cli" --config "$config" inspect --format json phase3-inherit
  require_output '"origin":"volumes-from"'
  execute /sbin/umount -f "/$dataset/jails/$phase3_source_id/data"
  execute /sbin/umount -f "/$dataset/jails/$phase3_inherit_id/data"
  run_ok "$cli" --config "$config" rm phase3-source phase3-inherit
  run_ok "$cli" --config "$config" volume rm phase3-data
  run_ok "$cli" --config "$config" volume create phase3-unused
  run_ok "$cli" --config "$config" volume prune --all --force
  run_ok "$cli" --config "$config" volume ls --format json
  require_not_output "phase3-data"
  require_not_output "phase3-unused"

  run_ok "$cli" --config "$config" build -t phase3-exit:directives \
    "$repo_root/e2e/testdata/directives/parent"
  require_output "built phase3-exit:directives@sha256:"
  run_ok "$cli" --config "$config" inspect --format json phase3-exit:directives
  require_output '"stop_signal":"SIGQUIT"'
  require_output '"/data"'
  require_output '"healthcheck"'
  require_not_output "deferred"
  run_ok "$cli" --config "$config" run -d --name phase3-imagevol phase3-exit:directives \
    /bin/sh -c 'sleep 300'
  phase3_imagevol_id=$last_output
  validate_id "$phase3_imagevol_id"
  run_ok "$cli" --config "$config" inspect --format json phase3-imagevol
  require_output '"origin":"image-volume"'
  run_ok "$cli" --config "$config" stop phase3-imagevol
  execute /sbin/umount -f "/$dataset/jails/$phase3_imagevol_id/data"
  execute /sbin/umount -f "/$dataset/jails/$phase3_imagevol_id/var/lib/app"
  run_ok "$cli" --config "$config" rm -v phase3-imagevol
}

perform_phase3_transfer() {
  say "== Phase 3 jail-to-image transfer =="
  run_ok "$cli" --config "$config" run -d --name phase3-source-image freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 300'
  phase3_source_id=$last_stdout
  validate_id "$phase3_source_id"
  phase3_wait_exec phase3-source-image ready /bin/sh -c \
    'echo phase3-added > /root/phase3-added.txt; echo ready'
  run_ok "$cli" --config "$config" diff phase3-source-image
  require_output "/root/phase3-added.txt"
  require_output "added"
  run_ok "$cli" --config "$config" commit -m "phase3 exit commit" \
    phase3-source-image phase3-exit:committed
  require_output "phase3-exit:committed@sha256:"
  run_ok "$cli" --config "$config" history phase3-exit:committed
  require_output "COMMIT phase3 exit commit"
  run_ok "$cli" --config "$config" run -d --name phase3-committed phase3-exit:committed \
    /bin/sh -c 'sleep 1; /bin/cat /root/phase3-added.txt'
  wait_ps_status phase3-committed "exited (0)" 10
  run_ok "$cli" --config "$config" logs phase3-committed
  require_output "phase3-added"
  run_ok "$cli" --config "$config" rm phase3-committed
  phase3_export_dir="$run_dir/operator-export"
  mkdir -p "$phase3_export_dir"
  chown "$operator" "$phase3_export_dir"
  chmod 0700 "$phase3_export_dir"
  run_ok "$cli" --config "$config" export -o "$phase3_export_dir/phase3-source.tar" \
    phase3-source-image
  require_empty_output
  [ -s "$phase3_export_dir/phase3-source.tar" ] || die "export did not write an archive"
  run_ok "$cli" --config "$config" import -m "phase3 import" \
    "$phase3_export_dir/phase3-source.tar" phase3-exit:imported
  require_output "phase3-exit:imported@sha256:"
  run_ok "$cli" --config "$config" history phase3-exit:imported
  require_output "IMPORT phase3 import"
  run_ok "$cli" --config "$config" run -d --name phase3-imported phase3-exit:imported \
    /bin/sh -c 'sleep 1; /bin/cat /root/phase3-added.txt'
  wait_ps_status phase3-imported "exited (0)" 10
  run_ok "$cli" --config "$config" logs phase3-imported
  require_output "phase3-added"
  run_ok "$cli" --config "$config" rm phase3-imported
  run_ok "$cli" --config "$config" stop phase3-source-image
  run_ok "$cli" --config "$config" rm phase3-source-image
  expect_missing_dataset "$dataset/jails/$phase3_source_id"
}

perform_phase3_prune_and_cleanup() {
  say "== Phase 3 pruning and cleanup =="
  run_ok "$cli" --config "$config" create --name phase3-system-prune freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 300'
  run_ok "$cli" --config "$config" image prune --all --force --filter label=role=output
  require_output "Reclaimed "
  run_ok "$cli" --config "$config" images
  require_not_output "phase3-exit:plain"
  require_output "freebsd:14.5-RELEASE"
  run_ok "$cli" --config "$config" system prune --force --volumes
  require_output "phase3-system-prune"
  run_ok "$cli" --config "$config" ps -a
  require_not_output "phase3-system-prune"
  run_ok "$cli" --config "$config" volume prune --all --force
  run_ok "$cli" --config "$config" rmi phase3-exit:directives phase3-exit:committed phase3-exit:imported
  run_ok "$cli" --config "$config" images
  require_not_output "phase3-exit:"
  phase2_require_no_build_residue
  phase2_require_no_layer_datasets
  say "Phase 3 operational parity scenarios complete"
}

perform_phase3_checks() {
  perform_phase3_build_output
  perform_phase3_lifecycle
  perform_phase3_observability
  perform_phase3_volumes
  perform_phase3_transfer
  perform_phase3_prune_and_cleanup
}

#!/bin/sh

# Run and clean up a Phase 1 exit hardware cycle on the dedicated test host.
#
# Usage:
#   scripts/phase-exit.sh prepare
#   scripts/phase-exit.sh run
#   scripts/phase-exit.sh resume
#   scripts/phase-exit.sh clean [-y]
#
# `prepare` writes the test configuration on a clean host. `run` preflights the
# test host, builds the CLI, resets any partial previous run, runs host-setup
# (which owns the managed pf.conf and devfs.rules blocks), runs the host checker
# and performs the pre-reboot hardware flow. `resume` runs after the reboot,
# verifies reconciliation and cleans the test resources. `clean` restores the
# host to a clean FreeBSD 14.5 state with no harry-potter artefacts.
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

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$script_dir/phase-exit/common.sh"
. "$script_dir/phase-exit/checks.sh"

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

perform_host_setup() {
  say "== host-setup =="
  run_ok "$cli" --config "$config" host-setup --dry-run -y
  require_output "would change: create dataset $dataset/potions"
  require_output "would change: create dataset $dataset/jails"
  require_output "would change: create dataset $dataset/layers"
  require_output "would change: create dataset $dataset/build"
  require_output "would change: create data directory $data_dir"
  require_output "would change: update /etc/pf.conf"
  require_output "would change: update /etc/devfs.rules"
  expect_missing_dataset "$dataset/potions"
  if [ -e "$data_dir" ]; then
    die "dry run created $data_dir"
  fi

  run_ok "$cli" --config "$config" host-setup -y
  require_output "change: create dataset $dataset/potions"
  require_output "change: create dataset $dataset/jails"
  require_output "change: create dataset $dataset/layers"
  require_output "change: create dataset $dataset/build"
  require_output "change: update /etc/pf.conf"
  require_output "change: update /etc/devfs.rules"
  expect_dataset "$dataset/potions"
  expect_dataset "$dataset/jails"
  expect_dataset "$dataset/layers"
  expect_dataset "$dataset/build"
  [ -d "$data_dir" ] || die "host-setup did not create $data_dir"
  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "
  run_ok /sbin/pfctl -sA
  require_output "harry-potter"
  run_ok /sbin/pfctl -sn
  require_output 'rdr-anchor "harry-potter/*"'

  run_ok "$cli" --config "$config" host-setup -y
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
  reset_test_state
  perform_host_setup
  run_host_checker
  perform_image
  perform_lifecycle
  perform_port_checks
  perform_out_of_band
  prepare_reboot
  say "transcript: $log_file"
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
    grep -Eq 'harry-potter' "$rules"; then
    awk -f "$repo_root/scripts/awk/phase-exit-strip-devfs.awk" "$rules" >"$rules.harry-potter.tmp"
    if [ -s "$rules.harry-potter.tmp" ]; then
      cp "$rules.harry-potter.tmp" "$rules"
    else
      rm -f "$rules"
    fi
    rm -f "$rules.harry-potter.tmp"
  fi
}

strip_test_pf_rules() {
  awk -f "$repo_root/scripts/awk/phase-exit-strip-pf-rules.awk" "$1"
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

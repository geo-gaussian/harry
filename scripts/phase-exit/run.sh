#!/bin/sh
# Run subcommand helpers and flow for scripts/phase-exit.sh.
# cspell:ignore drwx

perform_host_setup() {
  say "== host-setup =="
  run_ok "$cli" --config "$config" host-setup --dry-run -y
  require_output "would change: create dataset $dataset/images"
  require_output "would change: create dataset $dataset/jails"
  require_output "would change: create dataset $dataset/layers"
  require_output "would change: create dataset $dataset/build"
  require_output "check: data directory: $data_dir"
  require_output "would change: update /etc/pf.conf"
  require_output "would change: update /etc/devfs.rules"
  expect_missing_dataset "$dataset/images"
  [ ! -e "$data_dir/images.json" ] || die "dry run wrote user state files"

  run_ok "$cli" --config "$config" host-setup -y
  require_output "change: create dataset $dataset/images"
  require_output "change: create dataset $dataset/jails"
  require_output "change: create dataset $dataset/layers"
  require_output "change: create dataset $dataset/build"
  require_output "change: update /etc/pf.conf"
  require_output "change: update /etc/devfs.rules"
  expect_dataset "$dataset/images"
  expect_dataset "$dataset/jails"
  expect_dataset "$dataset/layers"
  expect_dataset "$dataset/build"
  run_ok /bin/ls -ld "$data_dir" "$log_dir"
  require_output "drwx------"
  run_ok /sbin/ifconfig "$lo_if"
  require_output "inet "
  run_ok /sbin/pfctl -sA
  require_output "harry"
  run_ok /sbin/pfctl -sn
  require_output 'nat-anchor "harry/*"'
  require_output 'rdr-anchor "harry/*"'
  run_ok /usr/bin/grep -F 'nat-anchor "harry/*"' /etc/pf.conf
  run_ok /usr/bin/grep -F 'rdr-anchor "harry/*"' /etc/pf.conf
  run_ok /usr/bin/grep -F 'anchor "harry/*"' /etc/pf.conf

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
    "$dataset"/images/*) ;;
    *) die "unexpected image dataset '$image_dataset'" ;;
  esac
  write_meta image_identity "$identity"
  write_meta image_dataset "$image_dataset"

  run_ok "$cli" --config "$config" images
  require_output "freebsd:14.5-RELEASE"
  require_output "sha256:"

  run_ok /sbin/zfs list -H -o name -t snapshot "$image_dataset"
  require_output "$image_dataset@base"
  run_ok /sbin/zfs get -H -o value harry:identity "$image_dataset"
  require_output "freebsd:14.5-RELEASE@sha256:"
  run_ok /sbin/zfs get -H -o value harry:encoding "$image_dataset"
  [ "$last_output" = "1" ] || die "harry:encoding is '$last_output', want 1"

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
  run_ok "$cli" --config "$config" network inspect --format \
    '{{range .memberships}}{{.jail_id}}={{.ip_address}}{{end}}' harry
  require_output "$demo_id=$demo_address"
  run_ok "$cli" --config "$config" exec demo /sbin/ifconfig
  require_output "$demo_address"
  run_expect 7 "$cli" --config "$config" exec demo /bin/sh -c 'exit 7'

  run_ok "$cli" --config "$config" run -d --name oneshot freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 1; exit 3'
  validate_id "$last_output"
  wait_ps_status oneshot "exited (3)" 10
  run_ok "$cli" --config "$config" rm oneshot

  run_ok "$cli" --config "$config" run -d --name interactive \
    freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
  wait_ps_status interactive running 15
  execute_input hello "$cli" --config "$config" exec -i interactive \
    /bin/sh -c 'read line; echo $line; exit 5'
  [ "$last_code" -eq 5 ] || die "interactive exec exited $last_code, want 5"
  require_output "hello"
  run_ok "$cli" --config "$config" stop interactive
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
  run_ok "$cli" --config "$config" network inspect --format '{{.memberships}}' harry
  [ "$last_stdout" = "[]" ] || die "default network retained the demo membership"
  if [ -e "$helper_runtime/demo.conf" ]; then
    die "helper jail config demo.conf remains after removal"
  fi
  run_ok "$cli" --config "$config" ps -a
  require_not_output "demo"
}

perform_port_checks() {
  say "== published port and LAN path =="
  begin_root_publish_cli
  run_ok /sbin/pfctl -sr
  printf '%s\n' "$last_output" >"$run_dir/pf-sr-before.txt"
  run_ok /sbin/pfctl -sn
  printf '%s\n' "$last_output" >"$run_dir/pf-sn-before.txt"

  run_ok "$cli" --config "$config" network create --subnet 10.63.0.0/24 phase1-publish
  web_command='while true; do printf "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n'
  web_command="${web_command}"'Connection: close\r\n\r\nok" | /usr/bin/nc -4 -l 80; done'
  run_ok "$cli" --config "$config" run -d --name web --network phase1-publish \
    -p "$port:80" freebsd:14.5-RELEASE /bin/sh -c "$web_command"
  web_id=$last_output
  validate_id "$web_id"
  wait_fetch_ok "http://127.0.0.1:$port/"

  run_ok "$cli" --config "$config" ps
  require_output "web"
  require_output "$port->80/tcp"
  web_address=$(printf '%s\n' "$last_output" | awk '$2 == "web" { print $4; exit }')
  [ -n "$web_address" ] || die "could not read the web address from ps"

  run_ok /sbin/pfctl -P -a "harry/$web_id" -sn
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
      prompt_format='phase-exit: Fetch %s from a second LAN host and confirm it returns ok. Type yes to continue: '
      printf "$prompt_format" "$lan_url" >&2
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
  require_not_output "harry/$web_id"
  say "jail sub-anchor harry/$web_id is gone after stop"
  run_ok "$cli" --config "$config" rm web
  run_ok "$cli" --config "$config" network rm phase1-publish
  end_root_publish_cli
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
  record_environment
  load_test_config
  resolve_rollback_be
  write_meta config "$config"
  write_meta dataset "$dataset"
  write_meta data_dir "$data_dir"
  write_meta log_dir "$log_dir"
  write_meta loopback_interface "$lo_if"
  write_meta loopback_subnet "$lo_subnet"
  write_meta external_interface "$ext_if"
  write_meta port "$port"
  write_meta rollback_be "$rollback_be"
  write_meta operator "$operator"
  write_meta operator_home "$operator_home"

  if [ "${HP_EXIT_SKIP_BUILD:-0}" != 1 ]; then
    run_ok make build
  fi
  resolve_cli
  configure_operator_cli
  write_meta cli "$cli"
  write_meta root_cli "$root_cli"
  require_interface_matches_default_route
  reset_test_state
  perform_phase4_helper_bootstrap
  perform_phase4_config_checks
  perform_host_setup
  run_host_checker
  perform_image
  perform_phase2_builds
  perform_phase3_checks
  perform_phase4_checks
  perform_lifecycle
  perform_port_checks
  perform_out_of_band
  prepare_reboot
  say "transcript: $log_file"
}

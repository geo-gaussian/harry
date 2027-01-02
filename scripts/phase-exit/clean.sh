#!/bin/sh
# Clean subcommand and cleanup helpers for scripts/phase-exit.sh.

strip_devfs_block() {
  rules=/etc/devfs.rules
  backup=/etc/devfs.rules.pre-harry
  marker=/etc/devfs.rules.harry-created
  if [ -f "$marker" ]; then
    rm -f "$rules" "$marker"
  elif [ -f "$backup" ]; then
    cp -p "$backup" "$rules"
    rm -f "$backup"
  elif [ -f "$rules" ] &&
    grep -Eq 'harry' "$rules"; then
    awk -f "$repo_root/scripts/awk/phase-exit-strip-devfs.awk" "$rules" >"$rules.harry.tmp"
    if [ -s "$rules.harry.tmp" ]; then
      cp "$rules.harry.tmp" "$rules"
    else
      rm -f "$rules"
    fi
    rm -f "$rules.harry.tmp"
  fi
}

strip_test_pf_rules() {
  awk -f "$repo_root/scripts/awk/phase-exit-strip-pf-rules.awk" "$1"
}

remove_test_pf_config() {
  current_pf=/etc/pf.conf
  backup_pf=/etc/pf.conf.pre-harry
  saved_pf=/tmp/pf.conf.pre-cleanup
  if grep -Eq 'harry|10\.1\.10\.0/24' "$current_pf" 2>/dev/null; then
    cp -p "$current_pf" "$saved_pf"
    flush_jail_anchors
    /sbin/pfctl -a harry/test -F all 2>/dev/null || true
    /sbin/pfctl -a harry -F all 2>/dev/null || true
    if [ -f "$backup_pf" ]; then
      cp -p "$backup_pf" "$current_pf"
      say "restored $current_pf from $backup_pf"
    else
      say "$backup_pf is missing; removing managed test rules from $current_pf"
      strip_test_pf_rules "$current_pf" >"$current_pf.harry.tmp"
      if [ -s "$current_pf.harry.tmp" ]; then
        cp "$current_pf.harry.tmp" "$current_pf"
      else
        : >"$current_pf"
        say "$current_pf is now empty; pf_enable in /etc/rc.conf is left unchanged"
      fi
      rm -f "$current_pf.harry.tmp"
    fi
    if ! /sbin/pfctl -nf "$current_pf"; then
      cp -p "$saved_pf" "$current_pf"
      die "restored $current_pf failed pfctl -nf; previous ruleset restored"
    fi
    /sbin/pfctl -f "$current_pf"
    /sbin/pfctl -a harry/test -F all 2>/dev/null || true
    /sbin/pfctl -a harry -F all 2>/dev/null || true
    if /sbin/pfctl -sA 2>/dev/null | grep -q 'harry'; then
      /sbin/kldunload pf 2>/dev/null || true
      /sbin/kldload pf 2>/dev/null || true
      /sbin/pfctl -e 2>/dev/null || true
      /sbin/pfctl -f "$current_pf"
    fi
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
    say "no harry or test rules in $current_pf; nothing to restore"
    rm -f "$backup_pf" "$saved_pf"
  fi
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

clean_helper_installation() {
  [ -x /usr/local/etc/rc.d/potter ] && execute /usr/sbin/service potter stop
  [ -S "$helper_socket" ] && wait_for_helper_stopped
  rm -f "$helper_socket" /var/run/potter.pid
  rm -rf /usr/local/etc/harry /var/db/potter /var/run/harry
  rm -f /usr/local/etc/rc.d/potter /etc/rc.conf.d/potter
  for anchor in $(/sbin/pfctl -a harry -sA 2>/dev/null |
    awk '$1 ~ /^harry\// { print $1 }'); do
    /sbin/pfctl -a "$anchor" -F all 2>/dev/null || true
  done
  /sbin/pfctl -a harry -F all 2>/dev/null || true
  for interface in $(/sbin/ifconfig -l 2>/dev/null | tr ' ' '\n' |
    grep -E '^(harry[0-9a-f]{8}|hv[0-9a-f]{8}[ab])$' || true); do
    /sbin/ifconfig "$interface" destroy 2>/dev/null || true
  done
}

clean_operator_account() {
  operator_removed=0; harry_group_removed=0
  [ -f "$operator_marker" ] || return 0
  marker_operator=$(sed -n 's/^operator=//p' "$operator_marker" | head -n 1)
  marker_created=$(sed -n 's/^created=//p' "$operator_marker" | head -n 1)
  marker_group=$(sed -n 's/^harry_group_existed=//p' "$operator_marker" | head -n 1)
  marker_in_harry=$(sed -n 's/^in_harry_before=//p' "$operator_marker" | head -n 1)
  [ -n "$marker_operator" ] && operator=$marker_operator
  set_operator_paths || true
  if [ "$marker_created" = 1 ]; then
    if operator_exists; then
      execute /usr/sbin/pw userdel -n "$operator"
      [ "$last_code" -eq 0 ] || die "deleting operator $operator failed"
      operator_removed=1
    fi
    [ -n "$operator_home" ] && rm -rf "$operator_home"
  else
    if operator_exists && [ "$marker_in_harry" = 0 ]; then
      /usr/sbin/pw groupmod harry -d "$operator" 2>/dev/null || true
    fi
    [ -n "$config" ] && rm -f "$config"
    [ -n "$data_dir" ] && rm -rf "$data_dir"
    [ -n "$log_dir" ] && rm -rf "$log_dir"
    [ -n "$operator_harry" ] && rmdir "$operator_harry" 2>/dev/null || true
  fi
  if [ "$marker_group" = 0 ] && /usr/sbin/pw groupshow harry >/dev/null 2>&1; then
    execute /usr/sbin/pw groupdel harry
    [ "$last_code" -eq 0 ] || die "deleting group harry failed"
    harry_group_removed=1
  fi
  rm -f "$operator_marker"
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
        *"/tmp/harry-test.img"*) die "md device $unit still backs the test pool image" ;;
      esac
    done
  fi

  run_ok /usr/sbin/jls
  if printf '%s\n' "$last_output" | grep -Eq 'harry/jails|demo|reboot-demo|hp-build|phase2-exit|phase3-'; then
    die "test jails remain"
  fi
  execute /sbin/ifconfig "$lo_if"
  if [ "$last_code" -eq 0 ]; then
    die "loopback interface $lo_if still exists"
  fi

  for file in /etc/pf.conf /etc/devfs.rules /etc/rc.conf.d/netif; do
    [ -f "$file" ] || continue
    execute /usr/bin/grep -n 'harry' "$file"
    if [ "$last_code" -eq 0 ]; then
      die "$file still contains harry"
    fi
  done
  for kind in -sA -sr -sn; do
    execute /sbin/pfctl "$kind"
    if printf '%s\n' "$last_output" | grep -q 'harry'; then
      die "live pf $kind still contains harry"
    fi
  done
  execute /sbin/pfctl -a harry -sA
  printf '%s\n' "$last_output" | grep -q 'harry/' && die "live pf sub-anchors remain"
  execute /bin/sh -c \
    '/sbin/ifconfig -l | tr " " "\n" | grep -Eq "^(harry[0-9a-f]{8}|hv[0-9a-f]{8}[ab])$"'
  [ "$last_code" -ne 0 ] || die "managed bridge or epair interfaces remain"
  execute /bin/ps -ax -o command
  printf '%s\n' "$last_output" | grep -Fq "helper serve" && die "potter helper remains"
  for path in "$data_dir" "$log_dir" "$config" \
    /tmp/harry-test.img \
    /etc/pf.conf.pre-harry /etc/devfs.rules.pre-harry \
    "$helper_policy" /usr/local/etc/rc.d/potter /etc/rc.conf.d/potter \
    /var/run/potter.pid "$helper_socket" "$helper_state" /var/run/harry \
    /usr/local/etc/harry "$operator_marker"; do
    [ ! -e "$path" ] || die "$path still exists"
  done
  if [ "${operator_removed:-0}" -eq 1 ] &&
    /usr/sbin/pw usershow -n "$operator" >/dev/null 2>&1; then
    die "test operator $operator still exists"
  fi
  if [ "${harry_group_removed:-0}" -eq 1 ] &&
    /usr/sbin/pw groupshow harry >/dev/null 2>&1; then
    die "created harry group still exists"
  fi
  say "clean host verification passed"
}

clean_cycle() {
  require_freebsd
  require_root
  setup_clean_log
  if [ -f "$operator_marker" ] && [ -z "$operator_home" ]; then
    resolve_operator
  fi
  if [ -f "$config" ] && [ -n "$operator_home" ]; then
    load_test_config
  else
    load_meta
    [ -n "${dataset:-}" ] || dataset=hp-test/harry
    [ -n "${lo_if:-}" ] || lo_if=lo1
    [ -n "${ext_if:-}" ] || ext_if=em0
    [ -n "${port:-}" ] || port=8080
    [ -n "${operator_home:-}" ] ||
      die "operator metadata is missing; cannot verify clean host"
    operator_harry="$operator_home/.harry"
    [ -n "${data_dir:-}" ] || data_dir="$operator_harry/state"
    [ -n "${log_dir:-}" ] || log_dir="$operator_harry/logs"
    [ -n "${config:-}" ] || config="$operator_harry/test-host.yaml"
    pool=${dataset%%/*}
    validate_test_values
  fi
  say "== phase-exit clean ($(date -u +%Y-%m-%dT%H:%M:%SZ)) =="
  say "host: $(hostname) dataset: $dataset data_dir: $data_dir loopback: $lo_if"

  confirm_yes "Tear down the test host and restore clean FreeBSD configuration." ||
    die "clean cancelled"
  cd "$repo_root"
  stop_named_jails
  clean_helper_installation
  remove_test_pf_config
  strip_devfs_block
  run_ok /usr/sbin/service devfs restart

  clean_bhyve
  run_ok "$repo_root/scripts/test-env.sh" teardown
  /bin/rm -rf "$data_dir" "$log_dir"
  /bin/rm -f "$config"
  rmdir "$(dirname "$config")" 2>/dev/null || true
  clean_operator_account
  strip_netif_block
  /sbin/ifconfig "$lo_if" destroy 2>/dev/null || true
  /bin/rm -f /tmp/hp-pf-sr-before /tmp/hp-pf-sn-before \
    /tmp/hp-pf-sr-during /tmp/hp-pf-sn-during /tmp/netif.clean \
    /tmp/pf.conf.pre-cleanup
  /bin/rm -f /etc/devfs.rules.pre-harry \
    /etc/devfs.rules.harry-created

  if [ -f "$repo_root/Makefile" ]; then
    execute make uninstall
    execute make clean
  fi
  verify_clean_host
  say "Clean-host teardown complete. Transcript: $log_file"
}

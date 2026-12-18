#!/bin/sh
# Clean subcommand and cleanup helpers for scripts/phase-exit.sh.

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
    /sbin/pfctl -a harry-potter/test -F all 2>/dev/null || true
    /sbin/pfctl -a harry-potter -F all 2>/dev/null || true
    if /sbin/pfctl -sA 2>/dev/null | grep -q 'harry-potter'; then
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
    say "no harry-potter or test rules in $current_pf; nothing to restore"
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
  if printf '%s\n' "$last_output" | grep -Eq 'azkaban/jails|demo|reboot-demo|hp-build|phase2-exit'; then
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

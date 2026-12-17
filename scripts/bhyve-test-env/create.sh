#!/bin/sh
# Create subcommand for scripts/bhyve-test-env.sh.

create() {
  require_freebsd
  require_root
  require_vm_bhyve
  ensure_vm_dir
  ensure_switch
  ensure_pf_nat
  ensure_image
  ensure_ssh_key

  user_data=$(mktemp /tmp/harry-potter-user-data.XXXXXX)
  trap 'rm -f "$user_data"' EXIT INT TERM
  {
    printf '#cloud-config\n'
    printf 'disable_root: false\n'
    printf 'ssh_pwauth: false\n'
    printf 'ssh_authorized_keys:\n'
    printf '  - %s\n' "$(cat "$vm_ssh_key.pub")"
    printf 'runcmd:\n'
    printf '  - resolvconf -u\n'
    printf '  - sysrc defaultrouter=%s\n' "$vm_gateway"
    printf '  - service routing restart\n'
    printf '  - install -d -m 700 /root/.ssh\n'
    printf '  - install -m 600 /home/freebsd/.ssh/authorized_keys /root/.ssh/authorized_keys\n'
    printf "  - 'sed -i \"\" \"s/^#*PermitRootLogin.*/PermitRootLogin prohibit-password/\" /etc/ssh/sshd_config'\n"
    printf '  - sysrc sshd_enable=YES\n'
    printf '  - service sshd restart\n'
  } >"$user_data"

  if ! vm_exists; then
    vm create -t "$vm_template" -s "$vm_size" -c "$vm_cpus" -m "$vm_memory" \
      -i "$vm_image" -C \
      -n "interface=vtnet0;ip=$vm_guest/$vm_prefix;gateway4=$vm_gateway;nameservers=$vm_dns;hostname=$vm_name" \
      -u "$user_data" "$vm_name"
  fi
  rm -f "$user_data"
  trap - EXIT INT TERM

  vm_running || vm start "$vm_name"
  printf 'guest started: root@%s, gateway %s, dns %s\n' "$vm_guest" "$vm_gateway" "$vm_dns"
  if wait_ssh; then
    printf 'SSH is ready: root@%s\n' "$vm_guest"
  else
    printf 'SSH is not ready after %ss; attach with %s console and check /var/log/nuageinit.log\n' \
      "$vm_ssh_timeout" "$0" >&2
    return 1
  fi
}

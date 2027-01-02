#!/bin/sh
# Phase 4 virtual network, IPAM and VNET flow scenarios.
perform_phase4_networks() {
  say "== Phase 4 VNET networks, IPAM and pf flows =="
  run_ok "$cli" --config "$config" network create --subnet 10.60.0.0/24 \
    --label role=phase4 phase4-net
  require_output "phase4-net"
  run_ok "$cli" --config "$config" network inspect --format '{{.id}}' phase4-net; net_id=$last_stdout
  case "$net_id" in
    [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]) ;;
    *) die "network id '$net_id' is not ten hex characters" ;;
  esac
  run_ok "$cli" --config "$config" network inspect --format '{{.bridge}}' phase4-net; bridge=$last_stdout
  run_ok "$cli" --config "$config" network inspect --format '{{.gateway}}' phase4-net
  [ "$last_stdout" = "10.60.0.1" ] || die "network gateway is '$last_stdout'"
  run_ok /sbin/ifconfig "$bridge"; require_output "10.60.0.1"
  run_ok /sbin/pfctl -a harry -sA; require_output "harry/net-$net_id"
  run_ok /sbin/pfctl -a "harry/net-$net_id" -sn; require_output "nat on $ext_if"
  require_output "10.60.0.0/24"
  run_ok /sbin/pfctl -a "harry/net-$net_id" -sr; require_output "pass out on $ext_if"
  execute "$cli" --config "$config" network create --subnet 10.60.0.128/25 phase4-overlap
  [ "$last_code" -ne 0 ] || die "overlapping network was accepted"
  require_output "overlap"
  execute "$cli" --config "$config" network create --ipv6 phase4-ipv6
  [ "$last_code" -ne 0 ] || die "unsupported network option was accepted"
  require_output "not supported"
  run_ok "$cli" --config "$config" network create --internal --subnet 10.61.0.0/24 phase4-internal
  run_ok "$cli" --config "$config" network inspect --format '{{.id}}' phase4-internal; int_id=$last_stdout
  execute /sbin/pfctl -a harry -sA
  printf '%s\n' "$last_output" | grep -Fq "harry/net-$int_id" &&
    die "internal network installed an outbound pf anchor"
  execute "$cli" --config "$config" run -d --name phase4-badpub --network phase4-internal \
    -p "$port:80" freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
  [ "$last_code" -ne 0 ] || die "publishing on an internal network succeeded"
  require_output "internal network"
  run_ok "$cli" --config "$config" ps -a; require_not_output "phase4-badpub"
  run_ok "$cli" --config "$config" run -d --name phase4-vnet --network phase4-net \
    --ip 10.60.0.20 freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
  vnet_id=$last_output
  validate_id "$vnet_id"
  wait_ps_status phase4-vnet "running" 15
  run_ok "$cli" --config "$config" network inspect phase4-net --format json
  require_output "\"jail_id\":\"$vnet_id\""
  require_output '"ip_address":"10.60.0.20"'
  run_ok "$cli" --config "$config" exec phase4-vnet /sbin/ifconfig; require_output "10.60.0.20"
  run_ok "$cli" --config "$config" network connect phase4-internal phase4-vnet \
    --ip 10.61.0.20 --alias phase4alias
  run_ok "$cli" --config "$config" network inspect phase4-internal --format json
  require_output "\"jail_id\":\"$vnet_id\""
  require_output '"ip_address":"10.61.0.20"'; require_output "phase4alias"
  run_ok "$cli" --config "$config" exec phase4-vnet /sbin/ifconfig; require_output "10.61.0.20"
  run_ok "$cli" --config "$config" network disconnect phase4-internal phase4-vnet
  run_ok "$cli" --config "$config" inspect --format json phase4-vnet; require_output '"address":"10.60.0.20"'
  execute "$cli" --config "$config" exec phase4-vnet /sbin/ifconfig; require_not_output "10.61.0.20"
  run_ok "$cli" --config "$config" network inspect phase4-internal --format json
  require_output '"memberships":[]'
  run_ok "$cli" --config "$config" run -d --name phase4-default freebsd:14.5-RELEASE \
    /bin/sh -c 'sleep 300'
  default_id=$last_output
  validate_id "$default_id"
  wait_ps_status phase4-default "running" 15
  run_ok "$cli" --config "$config" network inspect harry --format json
  require_output "\"jail_id\":\"$default_id\""
  execute "$cli" --config "$config" network rm harry
  [ "$last_code" -ne 0 ] || die "default network was removed"
  require_output "default network cannot be removed"
  run_ok "$cli" --config "$config" stop phase4-default; run_ok "$cli" --config "$config" rm phase4-default
  run_ok "$cli" --config "$config" stop phase4-vnet; run_ok "$cli" --config "$config" rm phase4-vnet
  run_ok "$cli" --config "$config" network rm phase4-net phase4-internal
  execute /sbin/ifconfig "$bridge"
  [ "$last_code" -ne 0 ] || die "network bridge $bridge remains after removal"
  execute /sbin/pfctl -a harry -sA
  require_not_output "harry/net-$net_id"
  require_not_output "harry/net-$int_id"
  execute /bin/sh -c '/sbin/ifconfig -l | tr " " "\n" | grep -Eq "^hv[0-9a-f]{8}[ab]$"'
  [ "$last_code" -ne 0 ] || die "VNET epair interfaces remain after network cleanup"
  for file in "$helper_state/networks.json" "$helper_state/leases.json"; do
    [ -f "$file" ] || continue
    phase4_no_match -E '10\.60\.|10\.61\.' "$file"
  done
  run_ok "$cli" --config "$config" network inspect --format '{{.memberships}}' harry
  [ "$last_stdout" = "[]" ] || die "default network retained a membership"
}

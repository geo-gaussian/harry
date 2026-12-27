# 🌐 Contract: Virtual Networks, VNET Jails and pf Publishing

**Feature**: `004-rootless-virtual-networking` |
**Spec**: [spec.md](../spec.md) |
**Plan**: [plan.md](../plan.md)

## 🕸️ Network Model and Validation

A named network has a 10-hex ID, unique name (safe `[A-Za-z0-9][A-Za-z0-9_.-]*`
up to 64 chars), driver `bridge`, IPv4 subnet (default `/24`, allowed `/8`–`/30`),
gateway (default first usable address), optional `ip_range` inside the subnet,
`internal` bool, labels, owner UID, derived bridge name (`harry` + first 8 ID
characters), memberships and timestamps. Reject duplicate names, malformed
names/subnets/gateways/ranges, non-bridge drivers, IPv6, ingress/overlay,
links/link-local IPs, custom IPAM options, non-local scopes and overlapping
routes or managed CIDRs before mutation. The default network is named `harry`,
auto-created on first VNET use using `network.jail.cidr`, and cannot be removed
or pruned.

IPAM selects the lowest free usable address in `ip_range` (skipping network,
gateway, broadcast and leased addresses); static addresses must lie in the
network range, belong to the owner and not conflict. Membership records live
in helper-authoritative `networks.json` and mirror into user `jails.json` v3
endpoints. Endpoint fields: `network_id`, `network_name`, `ip_address`,
`aliases[]`, derived `epair_host`/`epair_jail` names (`hv` + 8 membership
chars + `a`/`b`; ≤15 chars) and state.

## 🖥️ Command Surface

- `network create NAME [--driver bridge] [--subnet CIDR] [--gateway IP]
  [--ip-range CIDR] [--internal] [--label k=v]` creates one active network.
  Unsupported flags (`--ipv6`, `--ingress`, `--opt`, `--ipam-opt`, non-local
  `--scope`) fail explicitly before mutation.
- `network ls [--filter k=v] [--format table|json|template] [--no-trunc] [-q]`
  and `network inspect [--format ...] [--verbose] NETWORK...` render owned
  networks deterministically through the shared output contract; other owners'
  networks are absent/denied without leaking data.
- `network connect NETWORK JAIL [--ip IP] [--alias ALIAS]...` adds a membership
  for a stopped or running owned jail with an allocated or validated static
  IPv4 address and optional aliases; unsupported `--ip6`, `--link` and
  `--link-local-ip` fail before mutation. `network disconnect NETWORK JAIL
  [--force]` removes membership/interface/lease atomically; absent membership
  fails unless `--force`; disconnecting the primary network while published
  ports exist requires `--force`, which removes those redirects.
- `network rm [--force] NETWORK...` removes only unused networks; in-use
  networks are protected. `network prune [--filter label=k=v] [--force]`
  prompts unless forced, removes eligible unused non-default networks, reports
  reclaimed resources/per-item failures and keeps state interfaces/anchors
  consistent.
- `run`/`create` add repeatable `--network NAME` plus `--network-alias ALIAS`
  flags (and `--ip` applying only when exactly one network is selected);
  omitting `--network` uses the default `harry` network. `connect`/`disconnect`
  update running or stopped VNET jails; failed attachment rolls back epair,
  bridge member, bridge/gateway, anchor, lease and state.

## 🔌 VNET Runtime and Host Plumbing

VNET jails render `vnet; vnet.interface = <epair_jail>;` in helper-owned jail
config; helper creates the epair pair, attaches the host side to the network
bridge, configures the bridge gateway, starts or updates the jail with its
VNET stack, configures the address/aliases inside the jail and installs
redirects/pf rules. Membership persists across stop/start with stable
address/lease; runtime epairs/bridge members are recreated on start and
removed on stop, while membership remains until disconnect/rm. `connect` on a
running jail attaches a new pair and address; `disconnect` detaches and
destroys the pair. `rm`/stop failure cleanup and helper recovery verify no
epair, bridge member, address lease or anchor residue remains.

External networks install outbound NAT/pass rules in `harry/net-<networkID>`
using `network.published-interface`; host-setup manages `nat-anchor "harry/*"`
alongside the existing `rdr-anchor "harry/*"`/`anchor "harry/*"` block, and
helper start ensures `net.inet.ip.forwarding=1` when external networks exist.
Internal networks install no outbound/NAT rules. `pf` redirects use the jail's
primary (first) membership address; jails whose primary network is internal
reject published ports before mutation. Existing `harry/<jailID>` redirects,
host-local loopback publish path and cleanup semantics are preserved; stop/rm
remove redirects and prune removes orphan per-jail anchors.

## 🔁 Legacy Loopback Migration

New jails use `network_mode: vnet`; no new jail attaches to the Phase 1
loopback alias. v2 `loopback-alias` records remain readable for inspect/ps and
eligible removal only; start/restart/run/network connect/disconnect reject them
with a migration error naming the guide and v0.2.0 state path. Legacy loopback
config/state and aliases are never converted or reused silently; the
migration guide documents stop/export/recreate and cleanup, while root
`helper repair` may remove only verified legacy loopback state after explicit
administrator action. Validation rejects mixed/unknown modes, invalid
endpoint networks, duplicate memberships and addresses outside the owning
network.

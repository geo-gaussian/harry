# 🧾 Contract: Configuration Schema Refresh and Migration

**Feature**: `004-rootless-virtual-networking` |
**Spec**: [spec.md](../spec.md) |
**Plan**: [plan.md](../plan.md)

## 🗂️ Schema, Defaults and Overrides

`~/.harry/config.yaml` (or `--config PATH`) is a strict YAML mapping with only
these nested, unabbreviated kebab-case keys:

```yaml
paths:
  state: ~/.harry/state
  log: ~/.harry/logs
zfs:
  dataset: zroot/harry
network:
  jail:
    interface: lo1
    cidr: 10.0.0.0/24
  published-interface: em0
stop:
  timeout: 10s
images:
  mirror: https://download.freebsd.org/releases
```

| Key | Environment override | Validation |
| :--- | :--- | :--- |
| `paths.state` | `HARRY_PATHS_STATE` | absolute resolved path; user-owned `0700` dir or creatable under user; reject symlink/world-readable/world-writable components |
| `paths.log` | `HARRY_PATHS_LOG` | as `paths.state` |
| `zfs.dataset` | `HARRY_ZFS_DATASET` | valid ZFS dataset name, listed in root helper policy `managed.datasets` |
| `network.jail.interface` | `HARRY_NETWORK_JAIL_INTERFACE` | safe interface name; legacy loopback identifier/cleanup only |
| `network.jail.cidr` | `HARRY_NETWORK_JAIL_CIDR` | IPv4 CIDR, prefix `/8`–`/30`, not loopback/link-local/multicast; seeds default VNET network |
| `network.published-interface` | `HARRY_NETWORK_PUBLISHED_INTERFACE` | safe interface name listed in root helper policy |
| `stop.timeout` | `HARRY_STOP_TIMEOUT` | Go duration string, strictly positive (default `10s`) |
| `images.mirror` | `HARRY_IMAGES_MIRROR` | absolute `https://` URL with host; no invalid/missing scheme; error output redacts userinfo/query secrets |

Precedence is CLI/environment over file over defaults; flags override
environment where supported. `stop.signal` is removed; stop uses `SIGTERM`
semantics and the configured timeout. Resolution must not let user config
change helper-managed roots; selecting a value outside helper policy fails
before host/state mutation.

Jail capabilities are not user configuration keys: they are requested per jail
with `run`/`create` `--cap-add`/`--cap-drop`, persisted in `jails.json` v3 and
gated by root helper policy `policy.allowed_capabilities`. Unknown config keys
such as `capabilities` or `cap-add` are rejected by strict schema validation.
See [capabilities.md](capabilities.md).

## 🚫 Unknown and Legacy Keys

Decode the raw YAML map and scan `HARRY_*` environment names before binding;
reject unknown keys and these legacy entries with an error naming replacement
and migration guide:

| Legacy key / environment | Replacement |
| :--- | :--- |
| `data_dir`, `HARRY_DATA_DIR` | `paths.state` (domain state; logs use `paths.log`) |
| `log_dir`, `HARRY_LOG_DIR` | `paths.log` |
| `zfs.enabled`, `HARRY_ZFS_ENABLED` | removed; ZFS is always required |
| `zfs.pool`, `HARRY_ZFS_POOL` | encode pool in `zfs.dataset` |
| `stop.signal`, `HARRY_STOP_SIGNAL` | removed; SIGTERM is fixed |
| `stop.timeout_seconds`, `HARRY_STOP_TIMEOUT_SECONDS` | `stop.timeout` duration string |
| `templates.dir`, `HARRY_TEMPLATES_DIR` | removed |
| `templates.mirror`, `HARRY_TEMPLATES_MIRROR` | `images.mirror` |
| `network.loopback_interface`, `HARRY_NETWORK_LOOPBACK_INTERFACE` | `network.jail.interface` |
| `network.loopback_subnet`, `HARRY_NETWORK_LOOPBACK_SUBNET` | `network.jail.cidr` |
| `network.external_interface`, `HARRY_NETWORK_EXTERNAL_INTERFACE` | `network.published-interface` |

Legacy `/var/db/harry` and `/var/log/harry` state/log paths, root-owned
v0.2.0 files, and `loopback-alias` jail records are not silently mapped or
converted. The migration guide documents export/recreate or remove/rebuild
steps, `helper setup`/`repair`, and permission checks; commands fail with
named errors before mutation. User state/log directories are created `0700`
and files written `0600`; credentials/logs never go to the helper or appear in
world-readable files.

# 🚚 Migrating from v0.2.0 to v0.3.0

<!-- cspell:ignore sysvshm sysvsem sysvmsg sysvipc postgis rcvar groupmod groupdel -->

v0.3.0 introduces Phase 4: an unprivileged operator CLI backed by the narrow
root-owned `potter` helper service, the nested configuration schema,
user-private state, managed `epair(4)`/`bridge(4)` VNET networking, typed
private-namespace System V IPC capabilities, transient build package bootstrap
and live build `RUN` output. This is a clean break from v0.2.0: there is **no
automatic migration, legacy fallback or automatic deletion**. Old
root-oriented state, loopback-alias jails and invalid configuration remain
until you remove or rebuild them explicitly.

Read this guide completely before changing a host. Keep a console session open
before changing `pf`, `devfs` or networking. Run root bootstrap and backup
commands as root; run normal `harry` commands as an unprivileged operator in
group `harry`. Adjust paths and pool names where your installation uses
non-default values.

## 📋 What changed

| Area | v0.2.0 | v0.3.0 |
| :--- | :--- | :--- |
| Privilege model | Root CLI; mutating commands required root | Unprivileged operator CLI in group `harry` using the root-owned `potter` helper over `/var/run/harry/potter.sock` (`root:harry`, `0660`) |
| Helper setup | None | Root-only `harry helper setup` and `harry helper repair`; `potter` rc.d service with `potter_enable="YES"` |
| Configuration keys | `data_dir`, `log_dir`, `zfs.enabled`, `zfs.pool`, `network.loopback_interface`, `network.loopback_subnet`, `network.external_interface`, `stop.signal`, `stop.timeout_seconds`, `templates.*` | `paths.state`, `paths.log`, `zfs.dataset`, `network.jail.interface`, `network.jail.cidr`, `network.published-interface`, `stop.timeout`, `images.mirror`; legacy keys are rejected with replacement guidance |
| Environment overrides | `HARRY_DATA_DIR`, `HARRY_LOG_DIR`, `HARRY_ZFS_ENABLED`, `HARRY_ZFS_POOL`, `HARRY_NETWORK_LOOPBACK_INTERFACE`, `HARRY_NETWORK_LOOPBACK_SUBNET`, `HARRY_NETWORK_EXTERNAL_INTERFACE`, `HARRY_STOP_SIGNAL`, `HARRY_STOP_TIMEOUT_SECONDS`, `HARRY_TEMPLATES_DIR`, `HARRY_TEMPLATES_MIRROR` | `HARRY_PATHS_STATE`, `HARRY_PATHS_LOG`, `HARRY_ZFS_DATASET`, `HARRY_NETWORK_JAIL_INTERFACE`, `HARRY_NETWORK_JAIL_CIDR`, `HARRY_NETWORK_PUBLISHED_INTERFACE`, `HARRY_STOP_TIMEOUT`, `HARRY_IMAGES_MIRROR`; old names are rejected |
| User state and logs | Root-owned `/var/db/harry` and `/var/log/harry` | Operator-owned `~/.harry/state` and `~/.harry/logs` (`0700` directories, `0600` files); legacy paths are rejected |
| Helper policy and state | None | `/usr/local/etc/harry/potter.yaml` (`0600`, root-owned), `/var/db/potter/` (`0700`), `/var/run/harry/jails/` (`0700`), `ownership.json`, `networks.json`, `leases.json`, `journals/` and redacted `audit.jsonl` |
| Jail networking | Phase 1 loopback alias (`loopback-alias`) | VNET with `epair(4)`/`bridge(4)` and default network `harry`; legacy records remain inspect/remove-only and start/connect fail with migration guidance |
| Build `RUN` networking | Shared host network stack | Helper-owned VNET build jail with temporary resolver and address lease; package installs get transient `ASSUME_ALWAYS_YES=yes` unless overridden |
| Capabilities | No typed capability flags | `--cap-add`/`--cap-drop` with canonical `sysvshm`, `sysvsem`, `sysvmsg` and `sysvipc` alias, persisted in `jails.json` v3 and gated by root policy |
| Build output | Captured progress with bounded output | Helper-streamed live `RUN` stdout/stderr, terminal rolling tail and `--keep-run-output`, safe sanitised/redacted lines, `plain`/`rawjson`/`quiet` modes and no durable output |

## 💾 Back up and inspect the old installation

Keep the v0.2.0 binary, configuration, root state/logs, host backups and data
until the new installation is verified and you intentionally remove them.

```sh
backup=/var/backups/harry-v0.2.0-$(date -u +%Y%m%dT%H%M%SZ)
install -d -m 0700 "$backup"
cp -p /usr/local/bin/harry "$backup/harry"
[ ! -f /etc/pf.conf ] || cp -p /etc/pf.conf "$backup/pf.conf"
[ ! -f /etc/devfs.rules ] || cp -p /etc/devfs.rules "$backup/devfs.rules"
[ ! -f /etc/rc.conf.d/netif ] || cp -p /etc/rc.conf.d/netif "$backup/netif"
[ ! -f /etc/pf.conf.pre-harry ] || cp -p /etc/pf.conf.pre-harry "$backup/"
[ ! -f /etc/devfs.rules.pre-harry ] || cp -p /etc/devfs.rules.pre-harry "$backup/"
[ ! -d ~/.harry ] || cp -Rp ~/.harry "$backup/user-harry"
[ ! -d /var/db/harry ] || cp -Rp /var/db/harry "$backup/var-db-harry"
[ ! -d /var/log/harry ] || cp -Rp /var/log/harry "$backup/var-log-harry"
zfs list -H -p -o name,used,mountpoint >"$backup/zfs-list.txt" 2>/dev/null || true
jls >"$backup/jls.txt" 2>/dev/null || true
```

If your v0.2.0 configuration uses non-default dataset, state or log paths,
include those paths in the backup too. Record the old configuration values
before editing them.

## 🛑 Stop and preserve v0.2.0 workloads

The v0.3.0 operator and helper do not reuse root-owned v0.2.0 state files and
cannot start legacy `loopback-alias` jails. Preserve data while the v0.2.0
binary is still installed, then remove old jails so old aliases and anchors do
not conflict with VNET validation:

```sh
harry ps -a
harry images
harry export -o /var/backups/app-v0.2.0.tar <jail-name>
harry stop <jail-name>
harry rm <jail-name>
```

Repeat for every jail you need to preserve. For v0.2.0 volumes, record the
dataset mountpoint from `harry volume ls`/`harry volume inspect` and back up
the data (for example with `zfs send` to a file) before removing the old
volume. Rebuild images from their `Jailfile`/`Dockerfile` after upgrading; old
root-owned image records and layer state are not imported.

## 📦 Install v0.3.0 and bootstrap the helper

Build and install the v0.3.0 binary from the repository, replacing the old
binary only after its backup exists:

```sh
cd /path/to/harry
make build
make install
harry version
```

Bootstrap the helper as root from a trusted path. `helper setup` is idempotent,
shows every planned change, refuses non-interactive execution without
`-y`/`--yes`, and creates or repairs the `harry` group, policy, root state and
runtime directories, rc.d service/enable flag and managed dataset roots:

```sh
harry helper setup --dry-run
harry helper setup -y
service potter status
ls -l /var/run/harry/potter.sock
test "$(stat -f '%Sp:%Su:%Sg' /var/run/harry/potter.sock)" = "srw-rw----:root:harry"
```

The helper is a narrow foreground service started by rc.d through
`/usr/local/bin/daemon`; it is the only persistent `harry` process. It is not a
general-purpose container daemon, scheduler, remote API or observability
collector. Normal commands never start it and never fall back to root
execution: they fail closed when the socket or helper is unavailable.

Add each human operator to the `harry` group and require a fresh login so the
supplementary group is visible:

```sh
pw groupmod harry -m <operator>
```

Use `harry helper repair --dry-run` and `harry helper repair -y` only as root
for explicit reconciliation after crashes or drift. Add repeatable
`--transfer KIND:ID=UID` only when you intentionally transfer helper ownership;
the transfer is audited.

## 🧾 Rewrite configuration and private directories

As the unprivileged operator, create private state and log directories:

```sh
install -d -m 0700 ~/.harry ~/.harry/state ~/.harry/logs
```

Write `~/.harry/config.yaml` using the nested schema:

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

Adjust `zfs.dataset`, `network.published-interface` and `network.jail.cidr`
for the host. `network.jail.interface` and `network.jail.cidr` retain their
names for compatibility and migration diagnostics; the CIDR seeds the default
`harry` VNET network. `stop.timeout` is a Go duration string; `stop.signal` is
removed and stop uses SIGTERM semantics. `paths.state` and `paths.log` must be
operator-owned, non-symlink directories with mode `0700` and must not point at
`/var/db/harry` or `/var/log/harry`. Invalid keys, legacy environment names,
non-HTTPS mirrors, invalid CIDRs/durations and insecure paths fail before
mutation.

Root helper policy is independent of user configuration. Ensure
`/usr/local/etc/harry/potter.yaml` lists the dataset root in
`managed.datasets`, the host NIC in `managed.published_interfaces`, and the
operator's state directory parent in `managed.runtime_dirs` when that directory
is outside `/var/db/potter` and `/var/run/harry` (for example add
`/home/operator/.harry` after pre-creating it `0700` as the operator). Policy
also controls `policy.allowed_groups`, `policy.allowed_users`,
`policy.allowed_capabilities`, managed host files and network ranges. Validate
policy changes as root with `harry helper setup --dry-run`; apply/reload with
`service potter restart` as appropriate.

Normal commands such as `harry host-setup` and `harry pull` now run as the
operator through the running helper. The old root-owned directories
`/var/db/harry` and `/var/log/harry` are not read as a fallback. Keep their
backup and remove the originals only after you verify the new installation:

```sh
harry host-setup --dry-run
harry host-setup -y
harry pull freebsd:14.5-RELEASE
```

## 🗂️ Rebuild images, volumes and networks

Rebuild images from their build files with the operator CLI; v0.2.0 root-owned
`images.json`, `jails.json`, `ports.json`, `builds.json`, events and volume
records are not copied into the new user state. Back up volume data and
recreate volumes with `harry volume create`, or keep the old datasets outside
the new managed root until verification.

Existing v0.2.0 loopback-alias jail records are intentionally not converted.
If you place them in the new user state, `inspect`/`ps` can read them only for
removal, while start, restart, run and network attach fail with a migration
message naming `docs/migration-v0.2-to-v0.3.md` and
`/var/db/harry/jails.json`. Export data first and recreate jails as VNET jails:

```sh
harry network create appnet --subnet 10.60.0.0/24
harry run -d --name app --network appnet freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
harry inspect app --format json
harry stop app
harry rm app
harry network rm appnet
```

Omitting `--network` attaches new jails to the non-removable default `harry`
network seeded by `network.jail.cidr`. External networks install outbound
NAT/pass rules and forwarding; internal networks do not. Managed networks
protect connected memberships, reject unsupported driver/IPv6/overlay/ingress
options and unsupported publish combinations, and roll back interfaces,
anchors, leases and state on failure.

## 🧩 Typed capabilities and live `RUN` output

Use `--cap-add` and `--cap-drop` only when a workload needs private System V
IPC namespaces. The canonical capabilities are `sysvshm`, `sysvsem` and
`sysvmsg`; `sysvipc` is a CLI aggregate alias expanded before persistence and
rendered as private `"new"` namespaces. The default set is empty, `--cap-drop`
wins over `--cap-add`, values persist across `stop`/`start`/`restart`, and
`harry inspect --format json` shows the sorted list. Capabilities are immutable
after creation; remove/recreate the jail to change them.

```sh
harry run -d --name ipc-demo --cap-add sysvipc freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
harry inspect --format json ipc-demo
harry stop ipc-demo
harry start ipc-demo
harry rm ipc-demo
```

Root policy `policy.allowed_capabilities` gates the typed requests (defaults
to all three canonical names; an empty list denies all). Malformed, mixed-case,
blank, wildcard `ALL`, unknown, `inherit`, `allow.sysvipc`/raw `allow.*` and
duplicate-state values fail before mutation; policy-denied requests fail with
`unauthorized` and audited canonical detail. Private namespaces isolate each
jail from host and other-jail System V IPC keys, but host administrators can
still observe and manage kernel IPC resource use; monitor resource limits.

Build `RUN` output is live in terminal `auto`/`tty`, `plain` and `rawjson`
modes. Terminal mode shows a rolling tail of at most 8 lines, clears successful
output on completion, always retains bounded redacted failure output, and keeps
successful scrollback only when `--keep-run-output` is passed. `--keep-run-output`
never creates a log file or state field; `--quiet` takes precedence over it and
over `--progress`. `rawjson` emits NDJSON `log` records with `type`, `step`,
`total`, `stream`, `data` and `truncated`; image `ENV` values are redacted
across chunks and lines, ANSI/control/CR/binary data is sanitised, lines are
bounded to 4096 bytes, cache hits emit no output, and cancellation/write
failure/helper disconnect clean the build jail, resolver, lease and working
dataset. `RUN` package installs receive transient `ASSUME_ALWAYS_YES=yes` unless
overridden by image `ENV` or the command; the value is never persisted.

## ✅ Verify and clean up

Verify the hierarchy and permissions before removing the v0.2.0 backup. Run
normal checks as the unprivileged operator:

```sh
id
ls -ld ~/.harry ~/.harry/state ~/.harry/logs
harry ps -a
harry images
harry network ls
harry inspect --format json ipc-demo 2>/dev/null || true
```

Run root verification:

```sh
service potter status
ls -l /var/run/harry/potter.sock /usr/local/etc/harry/potter.yaml
harry helper setup --dry-run
harry helper repair --dry-run
```

Confirm there are no old loopback-alias jails, stale anchors, orphan bridges or
unexpected datasets before removing `/var/db/harry` and `/var/log/harry`. Only
after the backup and new installation are verified:

```sh
harry helper repair -y
rm -rf /var/db/harry /var/log/harry
```

Do not remove unrelated `pf`, `devfs`, dataset or volume data. Keep the
retained `.pre-harry` backups and rollback boot environment until the host has
been verified and reviewed. The runnable Phase 4 validation flow is in the
[Phase 4 quickstart](../specs/004-rootless-virtual-networking/quickstart.md).

## ↩️ Roll back

Before deleting the v0.2.0 backup or old root state, you can roll back by
stopping and removing new jails/networks, stopping the helper service, and
restoring the old binary, configuration and root state:

```sh
service potter stop
cp -p /var/backups/harry-v0.2.0-*/harry /usr/local/bin/harry
rm -f /usr/local/etc/rc.d/potter /etc/rc.conf.d/potter
rm -rf /usr/local/etc/harry /var/db/potter /var/run/harry
rm -rf ~/.harry/state ~/.harry/logs
```

Restore `/etc/pf.conf`, `/etc/devfs.rules` and `/etc/rc.conf.d/netif` from the
backup or their retained `.pre-harry` copies, reload `pf` and `devfs` with
console access available, and restore the archived v0.2.0 config/state if you
need the old root workflow. Verify `harry version`, `harry ps -a` and a new SSH
session before considering the rollback complete. After `/var/db/harry` or
`/var/log/harry` has been removed, rollback requires restoring those directories
from the backup.

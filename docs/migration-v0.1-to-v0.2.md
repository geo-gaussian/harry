# 🚚 Migrating from v0.1.0 to v0.2.0

v0.2.0 is a clean-break rename from `harry-potter` to `harry` and the first
release including Phase 3 operational parity. It changes the CLI name,
configuration and state paths, environment prefix, host firewall blocks,
`devfs` ruleset, ZFS properties, dataset layout, layer hashes and project test
identifiers. There is **no automatic migration, legacy fallback or automatic
deletion**: old files, blocks, anchors, rulesets and datasets remain until you
remove them explicitly.

Read this guide completely before changing a host. Keep a console session open
before changing `pf`, `devfs` or networking. Run these commands as root on the
host being migrated, and run them in one shell so `$backup` remains set. Adjust
paths and pool names where your configuration uses non-default values.

## 📋 What changed

| Area | v0.1.0 | v0.2.0 |
| :--- | :--- | :--- |
| CLI binary | `harry-potter`, with `hp` and `potter` aliases | `harry`, with `hp` as the only shorthand alias |
| Repository and module | `geo-gaussian/harry-potter` and `github.com/geo-gaussian/harry-potter` | `geo-gaussian/harry` and `github.com/geo-gaussian/harry` |
| Configuration | `~/.harry-potter/config.yaml` | `~/.harry/config.yaml` |
| Data and logs | `/var/db/harry-potter` and `/var/log/harry-potter` | `/var/db/harry` and `/var/log/harry` |
| Templates | `/var/db/harry-potter/templates` | `/var/db/harry/templates` |
| Environment prefix | `HARRY_POTTER_*` | `HARRY_*` |
| Default dataset root | `zroot/azkaban` | `zroot/harry` |
| Image storage directory | `potions/` below the dataset root | `images/` below the dataset root |
| `pf` anchor | `harry-potter` and `harry-potter/*` | `harry` and `harry/*` |
| Managed-block markers | `# BEGIN harry-potter` / `# END harry-potter` | `# BEGIN harry` / `# END harry` |
| Host-file backups and temporaries | `.pre-harry-potter` / `.harry-potter.tmp` | `.pre-harry` / `.harry.tmp` |
| `devfs` ruleset | `[harry-potter=<number>]` | `[harry=<number>]` |
| ZFS user properties | `harry-potter:identity`, `encoding`, `layer`, `parent`, `mode` | `harry:identity`, `encoding`, `layer`, `parent`, `mode` |
| Layer and context hashes | `harry-potter-layer-v1`, `harry-potter-context-v1` | `harry-layer-v1`, `harry-context-v1` |
| Entry-point markers | `/.harry-potter-start`, `/.harry-potter-exit` | `/.harry-start`, `/.harry-exit` |
| Build-file aliases | `Potionfile`, `.potion`, `.potionfile` | retired; use `Jailfile`, `Potfile`, `.pot`, `.potfile` or `Dockerfile` |

The `HARRY_*` prefix and new paths have no fallback to the old names. Old
`harry-potter` properties, layer hashes and build-file aliases are ignored or
rejected rather than read.

## 💾 Back up and inspect the old installation

Run this before stopping jails or changing host files. The backup directory
keeps the old configuration, state, logs, host files, binary and dataset
listing needed for verification and rollback.

```sh
backup=/var/backups/harry-v0.1.0-$(date -u +%Y%m%dT%H%M%SZ)
install -d -m 0700 "$backup"
cp -p /etc/pf.conf "$backup/pf.conf"
cp -p /etc/devfs.rules "$backup/devfs.rules"
[ ! -f /etc/rc.conf.d/netif ] || cp -p /etc/rc.conf.d/netif "$backup/netif"
[ ! -f /etc/pf.conf.pre-harry-potter ] || cp -p /etc/pf.conf.pre-harry-potter "$backup/"
[ ! -f /etc/devfs.rules.pre-harry-potter ] || cp -p /etc/devfs.rules.pre-harry-potter "$backup/"
[ ! -d ~/.harry-potter ] || cp -Rp ~/.harry-potter "$backup/"
[ ! -d /var/db/harry-potter ] || cp -Rp /var/db/harry-potter "$backup/"
[ ! -d /var/log/harry-potter ] || cp -Rp /var/log/harry-potter "$backup/"
[ ! -f /usr/local/bin/harry-potter ] || cp -p /usr/local/bin/harry-potter "$backup/"
zfs list -H -p -o name,used,mountpoint >"$backup/zfs-list.txt" 2>/dev/null || true
zfs list -H -r -o name,used,mountpoint zroot/azkaban >"$backup/zroot-azkaban.txt" 2>/dev/null || true
jls >"$backup/jls.txt" 2>/dev/null || true
```

Keep `$backup` and the old files until the new host, images and jails have been
verified. If your configured dataset root or data paths differ from the
defaults, archive those paths too and substitute them below.

## 🧹 Stop and remove v0.1.0 jails

Remove every v0.1.0 jail with the old CLI before replacing it. Do not delete the
old datasets yet; they remain available for rollback until the new installation
has been verified.

```sh
harry-potter ps -a
harry-potter stop <jail-name>
harry-potter rm <jail-name>
```

Repeat for every listed jail. If a jail is already stopped, `rm` removes its
clone and state record directly. Confirm that no jail remains:

```sh
jls
harry-potter ps -a
harry-potter images
```

`jls` must show no jails and `ps -a` must show no remaining records. Leave the
old `zroot/azkaban` datasets in place for now; they are replaced in
[the dataset step](#-replace-the-old-zfs-datasets).

## 🧱 Remove old host blocks and anchors

`harry` never reads the old `harry-potter` blocks. Remove them manually while
keeping unrelated host configuration. Back up again if you have edited any of
these files since the first backup.

1. Flush the old `pf` anchors:

   ```sh
   pfctl -a harry-potter -F all 2>/dev/null || true
   pfctl -a harry-potter/test -F all 2>/dev/null || true
   ```

2. Edit `/etc/pf.conf` and remove the `# BEGIN harry-potter` to
   `# END harry-potter` block, including its `rdr-anchor "harry-potter/*"` and
   `anchor "harry-potter/*"` lines. Also remove any operator-added
   `rdr-anchor "harry-potter/*"` or `anchor "harry-potter/*"` lines. Preserve
   every unrelated rule. Validate before reloading:

   ```sh
   pfctl -nf /etc/pf.conf
   pfctl -f /etc/pf.conf
   ```

3. Edit `/etc/devfs.rules` and remove the `# BEGIN harry-potter` to
   `# END harry-potter` block, including its `[harry-potter=<number>]` line and
   `add include` lines. Preserve unrelated ruleset lines, then reload:

   ```sh
   service devfs restart
   ```

4. Edit `/etc/rc.conf.d/netif` and remove the old `# BEGIN harry-potter` to
   `# END harry-potter` block, including its `cloned_interfaces` and
   `ifconfig_<interface>_alias0` lines. Preserve any unrelated lines. Destroy
   the old jail loopback once no jail uses it:

   ```sh
   ifconfig lo1 destroy 2>/dev/null || true
   ```

5. Verify that the old names are gone and no old anchor is live:

   ```sh
   grep -n 'harry-potter' /etc/pf.conf /etc/devfs.rules /etc/rc.conf.d/netif || true
   pfctl -sA
   pfctl -sn
   ```

No `harry-potter` line should remain, and `pfctl -sA` must not list an old
`harry-potter` anchor. Keep the old `.pre-harry-potter` backup files until the
migration is verified; they are no longer used by `harry`.

## ⚙️ Install harry

Install the v0.2.0 binary from the renamed repository. The install target
creates `/usr/local/bin/harry` and updates the `/usr/local/bin/hp` symlink to
point at it.

```sh
git clone https://github.com/geo-gaussian/harry.git /root/harry
cd /root/harry
make build
make install
command -v harry hp
harry version
```

If you already use a working checkout of the renamed repository, update it and
run `make build && make install` instead. After confirming `harry version`,
remove the retired binary names manually; keep `$backup/harry-potter` until the
migration is verified.

```sh
rm -f /usr/local/bin/harry-potter /usr/local/bin/potter
```

The repository and Go module path are now `github.com/geo-gaussian/harry`.
Contributors must update import paths and remotes in their checkouts; old
`harry-potter` import paths do not resolve.

## 🗂️ Migrate configuration, state and logs

Create the new directories and copy only the configuration file to the new
path. Update its path values to the clean-break defaults and rename any
`HARRY_POTTER_*` environment variables in shell profiles, units or CI settings
to their `HARRY_*` equivalents.

```sh
install -d -m 0700 ~/.harry /var/db/harry /var/db/harry/templates /var/log/harry
cp -p ~/.harry-potter/config.yaml ~/.harry/config.yaml
```

Edit `~/.harry/config.yaml` so the paths do not point at old directories:

```yaml
data_dir: /var/db/harry
log_dir: /var/log/harry
zfs:
  enabled: true
  pool: zroot
  dataset: zroot/harry
templates:
  dir: /var/db/harry/templates
```

Copy your non-path settings such as mirror, network interfaces, stop signal and
timeout by hand. Do not copy `jails.json`, `ports.json`, `images.json`,
`builds.json`, `events.jsonl` or volume records from `/var/db/harry-potter`:
they reference the retired dataset root, storage directory and properties. Keep
the old data and log directories in `$backup` for audit and rollback, and let
`harry` create fresh state under `/var/db/harry`. The old paths are not read as
a fallback.

## 🗄️ Replace the old ZFS datasets

The new default layout is `zroot/harry` with image datasets below
`zroot/harry/images`. The old `zroot/azkaban` datasets under `potions/` are not
renamed or imported. Keep them intact while you build and verify the new host;
only destroy them after you confirm the new images and jails work.

```sh
harry --config ~/.harry/config.yaml host-setup --dry-run
harry --config ~/.harry/config.yaml host-setup -y
```

`host-setup` creates `zroot/harry`, `zroot/harry/images`, `zroot/harry/jails`,
`zroot/harry/layers` and `zroot/harry/build`, writes the new
`# BEGIN harry`/`# END harry` blocks, creates `[harry=<number>]` in
`/etc/devfs.rules`, and retains the new `.pre-harry` backups. Verify the new
host contract:

```sh
grep -n 'BEGIN harry\|END harry' /etc/pf.conf /etc/devfs.rules /etc/rc.conf.d/netif
grep -n '\[harry=' /etc/devfs.rules
pfctl -sA
pfctl -sn
pfctl -sr
zfs list -r -o name zroot/harry
```

`pfctl -sA` must list the new `harry` anchor, `pfctl -sn` must show
`rdr-anchor "harry/*"`, and `pfctl -sr` must show `anchor "harry/*"`. No old
`harry-potter` entry should remain. Pull the base image and rebuild images or
jails you need; old layer hashes and `harry-potter:*` properties are not reused.

```sh
harry --config ~/.harry/config.yaml pull freebsd:14.5-RELEASE
harry --config ~/.harry/config.yaml images
zfs list -r -o name zroot/harry/images
zfs get -H -o value harry:identity <image-dataset>
zfs get -H -o value harry:encoding <image-dataset>
```

Rebuild from each `Jailfile` or `Potfile` you need. If a project still uses the
retired `Potionfile`, `.potion` or `.potionfile` name, rename it to `Potfile`
(or another supported build-file name) before building; discovery does not
recognise the retired names.

Only after the new host, images and jails are verified, inspect and remove the
old dataset tree manually. If `zroot/azkaban` contains anything unrelated or
you need a rollback copy, take a ZFS send backup first and do not run the
destroy command.

```sh
zfs list -r -o name zroot/azkaban
# Replace with a real backup location if you need to preserve the old tree.
zfs destroy -r zroot/azkaban
```

The new `zroot/harry/images` layout replaces the old
`zroot/azkaban/potions` layout; never destroy unrelated datasets in the same
pool.

## 🧪 Test-host and guest migration

Existing v0.1.0 test hosts and guests use different defaults and paths. Tear
them down with the v0.1.0 checkout before upgrading, then migrate the host
configuration and recreate the guest or work directory.

| Setting | v0.1.0 | v0.2.0 |
| :--- | :--- | :--- |
| Test pool and dataset | `hp-test` and `hp-test/azkaban` | `hp-test` and `hp-test/harry` |
| Test image and state | `/tmp/harry-potter-test.img` and `/var/run/harry-potter-test.env` | `/tmp/harry-test.img` and `/var/run/harry-test.env` |
| Test data and logs | `/var/db/harry-potter-test` and `/var/log/harry-potter-test` | `/var/db/harry-test` and `/var/log/harry-test` |
| Test anchor and config | `harry-potter/test` and `~/.harry-potter/test-host.yaml` | `harry/test` and `~/.harry/test-host.yaml` |
| QEMU work directory | `~/.harry-potter/qemu-arm64` | `~/.harry/qemu-arm64` |
| bhyve repository and guest template | `/root/harry-potter` and `harry-potter-e2e` | `/root/harry` and `harry-e2e` |

From the old checkout, run its teardown before replacing the repository:

```sh
HP_TEST_MANAGE_PF=1 scripts/test-env.sh teardown
scripts/phase-exit.sh clean -y
```

Archive the old test configuration, pool image, state file and guest work
directory in `$backup` if you need them for rollback. Then update the checkout
or clone `/root/harry`, create `~/.harry/test-host.yaml` from
`docs/test-host-config.yaml` with the new paths and dataset, and run
`scripts/quality-checks/test-host.sh`. Destroy and recreate any bhyve or QEMU
guest provisioned under the old names; do not point the new scripts at old
anchors, pool datasets or images.

## ↩️ Rollback

Roll back before destroying the old datasets and any retained old state. Keep
the old binary in `$backup`, the old directories under their original paths,
and the old dataset tree untouched until the new installation has passed
verification.

1. Stop and remove jails created by `harry`:

   ```sh
   harry ps -a
   harry stop <jail-name>
   harry rm <jail-name>
   ```

2. Remove the new binary and symlink, restore the backed-up v0.1.0 binary and
   aliases, and restore the host files:

   ```sh
   cd /root/harry && make uninstall
   cp -p "$backup/harry-potter" /usr/local/bin/harry-potter
   cp -p "$backup/pf.conf" /etc/pf.conf
   cp -p "$backup/devfs.rules" /etc/devfs.rules
   [ ! -f "$backup/netif" ] || cp -p "$backup/netif" /etc/rc.conf.d/netif
   ```

3. Flush the new anchors, validate and reload the restored host files:

   ```sh
   pfctl -a harry -F all 2>/dev/null || true
   pfctl -a harry/test -F all 2>/dev/null || true
   pfctl -nf /etc/pf.conf
   pfctl -f /etc/pf.conf
   service devfs restart
   ```

4. Restore the old configuration, state and log directories from `$backup` if
   you moved or altered anything, and recreate the old v0.1.0 installation from
   its release if needed. The old `/var/db/harry-potter` and
   `/var/log/harry-potter` paths were not moved by this guide; keep them in
   place for the rollback window.

5. If you already ran `zfs destroy -r zroot/azkaban`, restore the old tree from
   your ZFS send backup or recreate it by re-pulling and rebuilding with the
   old binary. Removed v0.1.0 jails cannot be recovered from the new state; the
   old `zroot/azkaban` datasets and `$backup` state are their rollback record.

The migrated `harry` configuration, state and host blocks are new names. Do not
mix old and new files in one host configuration, and do not rely on the old
`harry-potter` binary after installing `harry`.

## ✅ Verify the migration

Run these checks after the new host and images are ready:

```sh
command -v harry hp
harry version
harry --config ~/.harry/config.yaml host-setup --dry-run
ls -ld ~/.harry /var/db/harry /var/log/harry
grep -n 'harry-potter' /etc/pf.conf /etc/devfs.rules /etc/rc.conf.d/netif || true
pfctl -sA
pfctl -sn
pfctl -sr
zfs list -r -o name zroot/harry
```

Expected results:

- `harry` and `hp` resolve to the new binary and `harry version` reports v0.2.0
  or newer.
- The dry run reports no required changes on an already configured host.
- The new configuration, data, log and template directories exist with mode
  `0700` where applicable.
- No old `harry-potter` blocks, anchors or ruleset names remain in host files or
  live `pf` output.
- The new `harry` anchor and `rdr-anchor "harry/*"` are active.
- `zroot/harry/images` exists and new image datasets carry
  `harry:identity=<canonical identity>` and `harry:encoding=1`; old
  `zroot/azkaban/potions` datasets are either archived for rollback or have
  been explicitly destroyed after verification.

Keep `$backup` and the old dataset tree until you no longer need to roll back.
The clean break deliberately provides no fallback, so old and new installations
are verified separately before the old records are removed.

#!/bin/sh

# Capture golden fixtures from a real FreeBSD host into a staging directory.
#
# Usage: scripts/capture-fixtures.sh
#
# The output (testdata-capture/ by default) is reviewed and committed by hand;
# go test never generates fixtures. Run on the isolated guest with the test
# anchor loaded, for example after:
#
#   HP_TEST_MANAGE_PF=1 scripts/test-env.sh setup
#
# Override the destination with HP_FIXTURE_OUT.

set -eu

if [ "$(uname -s)" != "FreeBSD" ]; then
	printf 'capture-fixtures.sh must run on FreeBSD\n' >&2
	exit 1
fi
if [ "$(id -u)" -ne 0 ]; then
	printf 'capture-fixtures.sh must run as root\n' >&2
	exit 1
fi
if ! pfctl -sA >/dev/null 2>&1; then
	printf 'capture-fixtures.sh requires pf to be enabled\n' >&2
	exit 1
fi

output=${HP_FIXTURE_OUT:-testdata-capture}
version=$(freebsd-version -k)
arch=$(uname -m)
captured=$(date -u '+%Y-%m-%dT%H:%M:%SZ')

host_dir=$output/host/$version
network_dir=$output/network/$version
zfs_dir=$output/zfs/$version
jail_dir=$output/jail/$version
mkdir -p "$host_dir" "$network_dir" "$zfs_dir" "$jail_dir"

freebsd-version -k >"$host_dir/freebsd-version-k.txt"
freebsd-version -r >"$host_dir/freebsd-version-r.txt"
freebsd-version -u >"$host_dir/freebsd-version-u.txt"
uname -m >"$host_dir/uname-m.txt"
uname -K >"$host_dir/uname-K.txt"
uname -U >"$host_dir/uname-U.txt"

pfctl -sA >"$network_dir/pfctl-sa.txt"

fixture_anchor=${HP_FIXTURE_ANCHOR:-harry-potter/fixture}
redirect_anchor=$fixture_anchor/redirects
cleanup_anchor() {
	pfctl -a "$redirect_anchor" -F all 2>/dev/null || true
	pfctl -a "$fixture_anchor" -F all 2>/dev/null || true
}
trap cleanup_anchor EXIT INT TERM
printf 'pass in quick on lo0 all\n' |
	pfctl -a "$fixture_anchor" -f - >/dev/null
pfctl -a "$fixture_anchor" -sr >"$network_dir/pfctl-sr.txt"
printf 'rdr pass on lo0 inet proto tcp from any to 127.0.0.1 port 8080 -> 10.0.0.2 port 80\n' |
	pfctl -a "$redirect_anchor" -f - >/dev/null
pfctl -P -a "$redirect_anchor" -sn >"$network_dir/pfctl-sn.txt"
status=0
pfctl -a "$fixture_anchor/missing" -sA >/dev/null 2>"$network_dir/pfctl-anchor-missing.txt" || status=$?
printf '%s\n' "$status" >"$network_dir/pfctl-anchor-missing.exit"
status=0
pfctl -P -a "$fixture_anchor/missing" -sn >/dev/null 2>"$network_dir/pfctl-missing-sn.txt" || status=$?
printf '%s\n' "$status" >"$network_dir/pfctl-missing-sn.exit"
status=0
pfctl -a "$fixture_anchor/missing" -F all >/dev/null 2>"$network_dir/pfctl-missing-flush.txt" || status=$?
printf '%s\n' "$status" >"$network_dir/pfctl-missing-flush.exit"
status=0
printf 'rdr nonsense\n' |
	pfctl -a "$fixture_anchor/syntax" -f - >/dev/null 2>"$network_dir/pfctl-syntax-error.txt" || status=$?
printf '%s\n' "$status" >"$network_dir/pfctl-syntax-error.exit"
cleanup_anchor
trap - EXIT INT TERM

zfs list -H -p -o name >"$zfs_dir/zfs-list.txt"
if ! zfs list harry-potter-capture-missing >/dev/null 2>"$zfs_dir/zfs-error-not-found.txt"; then
	:
fi

jail_name=hp-fixture
jail_root=$(mktemp -d /tmp/hp-fixture-jail.XXXXXX)
mkdir -p "$jail_root/bin"
cp /rescue/sh "$jail_root/bin/sh"
cleanup_jail() {
	jail -r "$jail_name" 2>/dev/null || true
	rm -rf "$jail_root"
}
trap cleanup_jail EXIT INT TERM
jail -c name="$jail_name" path="$jail_root" host.hostname="$jail_name" \
	ip4=disable exec.start="/bin/sh -c 'exit 0'" persist
jls --libxo=json >"$jail_dir/jls.json"

status=0
/usr/sbin/jail -c name="$jail_name" path="$jail_root" host.hostname="$jail_name" \
	ip4=disable exec.start="/bin/sh -c 'exit 0'" persist \
	>/dev/null 2>"$jail_dir/jail-exists.txt" || status=$?
printf '%s\n' "$status" >"$jail_dir/jail-exists.exit"

status=0
/usr/sbin/jls --libxo=json -j hp-missing >/dev/null 2>"$jail_dir/jls-missing.txt" || status=$?
printf '%s\n' "$status" >"$jail_dir/jls-missing.exit"

status=0
/usr/sbin/jail -r hp-missing >/dev/null 2>"$jail_dir/jail-remove-missing.txt" || status=$?
printf '%s\n' "$status" >"$jail_dir/jail-remove-missing.exit"

status=0
/usr/sbin/jexec hp-missing /bin/sh -c 'exit 0' >/dev/null 2>"$jail_dir/jexec-missing.txt" || status=$?
printf '%s\n' "$status" >"$jail_dir/jexec-missing.exit"

cleanup_jail
trap - EXIT INT TERM

write_provenance() {
	directory=$1
	title=$2
	shift 2
	{
		printf '# %s\n\n' "$title"
		printf '**Release:** %s\n' "$version"
		printf '**Architecture:** %s\n' "$arch"
		printf '**Captured:** %s\n' "$captured"
		printf '**Source:** vmactions FreeBSD guest\n\n'
		printf '## 📄 Files\n\n'
		printf '| File | Records |\n'
		printf '| :--- | :--- |\n'
		for row in "$@"; do
			printf '| %s |\n' "$row"
		done
	} >"$directory/PROVENANCE.md"
}

write_provenance "$host_dir" "🧾 Host Version Fixtures" \
	'`freebsd-version-k.txt` | `freebsd-version -k`' \
	'`freebsd-version-r.txt` | `freebsd-version -r`' \
	'`freebsd-version-u.txt` | `freebsd-version -u`' \
	'`uname-m.txt` | `uname -m`' \
	'`uname-K.txt` | `uname -K`' \
	'`uname-U.txt` | `uname -U`'

write_provenance "$network_dir" "🧾 Network Fixtures" \
	'`pfctl-sa.txt` | `pfctl -sA` with the test anchor loaded' \
	'`pfctl-sr.txt` | `pfctl -a harry-potter/fixture -sr`' \
	'`pfctl-sn.txt` | `pfctl -P -a harry-potter/fixture/redirects -sn`' \
	'`pfctl-anchor-missing.txt` | `pfctl -a harry-potter/fixture/missing -sA` stderr' \
	'`pfctl-anchor-missing.exit` | exit status of the missing-anchor `-sA` call' \
	'`pfctl-missing-sn.txt` | `pfctl -P -a harry-potter/fixture/missing -sn` stderr' \
	'`pfctl-missing-sn.exit` | exit status of the missing-anchor `-sn` call' \
	'`pfctl-missing-flush.txt` | `pfctl -a harry-potter/fixture/missing -F all` stderr' \
	'`pfctl-missing-flush.exit` | exit status of the missing-anchor `-F all` call' \
	'`pfctl-syntax-error.txt` | `pfctl -a harry-potter/fixture/syntax -f -` stderr for an invalid rule' \
	'`pfctl-syntax-error.exit` | exit status of the invalid-rule load'

write_provenance "$zfs_dir" "🧾 ZFS Fixtures" \
	'`zfs-list.txt` | `zfs list -H -p -o name`' \
	'`zfs-error-not-found.txt` | `zfs list harry-potter-capture-missing` stderr'

write_provenance "$jail_dir" "🧾 Jail Fixtures" \
	'`jls.json` | `jls --libxo=json` with a minimal persistent jail' \
	'`jail-exists.txt` | `jail -c` reusing the running jail name' \
	'`jail-exists.exit` | exit status of the duplicate-name create' \
	'`jls-missing.txt` | `jls --libxo=json -j hp-missing` stderr' \
	'`jls-missing.exit` | exit status of the missing-JID lookup' \
	'`jail-remove-missing.txt` | `jail -r hp-missing` stderr' \
	'`jail-remove-missing.exit` | exit status of the missing-jail removal' \
	'`jexec-missing.txt` | `jexec hp-missing /bin/sh -c "exit 0"` stderr' \
	'`jexec-missing.exit` | exit status of the missing-jail exec'

printf 'Captured fixtures under %s\n' "$output"

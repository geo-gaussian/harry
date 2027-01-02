#!/bin/sh

# Verify the dedicated FreeBSD test host before privileged work.
#
# Read-only. Run as root on the host:
#   HP_TEST_CONFIG=/root/.harry/test-host.yaml scripts/quality-checks/test-host.sh
#
# The script checks the release, boot environments, file-backed test pool,
# bhyve, the harry pf anchor, the harry devfs ruleset, sshd and
# the test configuration. Console access and a fresh SSH session after the pf
# reload remain manual checks.

set -eu

pool=${HP_TEST_POOL:-hp-test}
dataset=${HP_TEST_DATASET:-$pool/harry}
config=${HP_TEST_CONFIG:-${HOME:-/root}/.harry/test-host.yaml}
rollback_be=${HP_TEST_ROLLBACK_BE:-pre-14.5}

failures=0
warnings=0

pass() {
	printf 'PASS  %s\n' "$*"
}

fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}

warn() {
	printf 'WARN  %s\n' "$*"
	warnings=$((warnings + 1))
}

info() {
	printf 'INFO  %s\n' "$*"
}

require_freebsd() {
	[ "$(uname -s)" = FreeBSD ] || {
		printf 'test-host: this script runs only on FreeBSD\n' >&2
		exit 2
	}
}

require_root() {
	[ "$(id -u)" -eq 0 ] || {
		printf 'test-host: run this script as root\n' >&2
		exit 2
	}
}

require_test_names() {
	case "$pool" in
	hp-test | hp-test-*) ;;
	*)
		printf 'test-host: refusing pool %s; it must start with hp-test\n' "$pool" >&2
		exit 2
		;;
	esac
	case "$dataset" in
	"$pool" | "$pool"/*) ;;
	*)
		printf 'test-host: refusing dataset %s; it must be inside %s\n' "$dataset" "$pool" >&2
		exit 2
		;;
	esac
}

check_release() {
	label=$1
	value=$2
	case "$value" in
	14.5-RELEASE | 14.5-RELEASE-p*) pass "$label: $value" ;;
	*) fail "$label: expected 14.5-RELEASE or 14.5-RELEASE-pN, found '${value:-missing}'" ;;
	esac
}

check_versions() {
	check_release "kernel" "$(freebsd-version -k 2>/dev/null || true)"
	check_release "running kernel" "$(freebsd-version -r 2>/dev/null || true)"
	check_release "userland" "$(freebsd-version -u 2>/dev/null || true)"
}

check_boot_environments() {
	if command -v bectl >/dev/null 2>&1; then
		environments=$(bectl list -H 2>/dev/null || true)
	elif command -v beadm >/dev/null 2>&1; then
		environments=$(beadm list -H 2>/dev/null || true)
	else
		fail "neither bectl nor beadm is available"
		return
	fi

	count=$(printf '%s\n' "$environments" | sed '/^[[:space:]]*$/d' | wc -l | tr -d ' ')
	if [ "$count" -ge 2 ]; then
		pass "boot environments: $count present"
	else
		fail "boot environments: only $count present; retain a rollback environment"
	fi
	if printf '%s\n' "$environments" | awk '{print $1}' | grep -qx "$rollback_be"; then
		pass "rollback environment $rollback_be is present"
	else
		fail "rollback environment $rollback_be is missing"
	fi
	printf '%s\n' "$environments" | sed 's/^/      /'
}

check_pool() {
	if ! zpool list -H -o name "$pool" >/dev/null 2>&1; then
		fail "pool $pool is missing; run scripts/test-env.sh setup"
		return
	fi
	pass "pool $pool exists"

	if zfs list -H -o name "$dataset" >/dev/null 2>&1; then
		pass "dataset $dataset exists"
	else
		fail "dataset $dataset is missing"
	fi

	status=$(zpool status -P "$pool" 2>/dev/null || true)
	case "$status" in
	*"/dev/md"*) pass "pool $pool is backed by an md(4) file" ;;
	*) fail "pool $pool is not backed by an md(4) file; do not use a production pool" ;;
	esac
}

check_bhyve() {
	if [ "$(uname -m)" != "amd64" ]; then
		info "bhyve is not checked on $(uname -m); bhyve guests require an amd64 host"
		return
	fi
	if kldstat -q -n vmm >/dev/null 2>&1; then
		pass "vmm module is loaded"
	else
		fail "vmm module is not loaded; run kldload vmm"
	fi
	if command -v bhyve >/dev/null 2>&1; then
		pass "bhyve binary is present"
	else
		fail "bhyve binary is missing"
	fi
	maxcpu=$(sysctl -n hw.vmm.maxcpu 2>/dev/null || true)
	case "$maxcpu" in
		'' | *[!0-9]* | 0)
			fail "hw.vmm.maxcpu is missing or zero; check vmm support"
			;;
		*)
			pass "hw.vmm.maxcpu: $maxcpu"
			;;
	esac
	if [ -d /dev/vmm ]; then
		info "/dev/vmm is present"
	else
		info "/dev/vmm appears only while a VM exists"
	fi
	if command -v vm >/dev/null 2>&1; then
		info "vm-bhyve is installed"
	else
		warn "vm-bhyve is not installed; raw bhyve or another manager is required"
	fi
}

check_pf() {
	if ! pfctl -sA >/dev/null 2>&1; then
		fail "pf is not enabled or readable; enable pf and load the anchor"
		return
	fi
	if pfctl -sA 2>/dev/null | grep -Eq '^[[:space:]]*harry$'; then
		pass "pf anchor harry is present"
	else
		fail "pf anchor harry is missing from pfctl -sA"
	fi
	if pfctl -sn 2>/dev/null | grep -Fq 'rdr-anchor "harry/*"'; then
		pass "rdr-anchor harry/* is present"
	else
		fail 'rdr-anchor "harry/*" is missing from pfctl -sn'
	fi
	if pfctl -sr 2>/dev/null | grep -Fq 'anchor "harry/*"'; then
		pass "filter anchor harry/* is present"
	else
		fail 'anchor "harry/*" is missing from pfctl -sr'
	fi
}

check_devfs() {
	path=/etc/devfs.rules
	if [ ! -f "$path" ]; then
		fail "$path is missing; add the harry devfs ruleset"
		return
	fi
	if grep -Eq '^[[:space:]]*\[harry=[0-9]+\][[:space:]]*$' "$path"; then
		pass "devfs ruleset harry is defined"
	else
		fail "devfs ruleset harry is missing from $path"
	fi
}

check_ssh() {
	if service sshd status >/dev/null 2>&1; then
		pass "sshd is running"
	else
		fail "sshd is not running"
	fi
	if sockstat -4 -l 2>/dev/null | grep -Eq ':22[[:space:]]'; then
		pass "sshd is listening on port 22"
	else
		warn "no IPv4 listener on port 22; verify SSH"
	fi
}

check_helper() {
	policy=/usr/local/etc/harry/potter.yaml
	if [ -f "$policy" ]; then
		pass "helper policy $policy exists"
	else
		fail "helper policy $policy is missing; run harry helper setup"
	fi
	if service potter status >/dev/null 2>&1; then
		pass "potter service is running"
	else
		fail "potter service is not running; run harry helper setup"
	fi
	socket=/var/run/harry/potter.sock
	if [ -S "$socket" ]; then
		if [ "$(stat -f '%Su:%Sg:%Sp' "$socket" 2>/dev/null || true)" = "root:harry:srw-rw----" ]; then
			pass "helper socket $socket is root:harry 0660"
		else
			fail "helper socket $socket ownership or mode is not root:harry 0660"
		fi
	else
		fail "helper socket $socket is missing"
	fi
}

check_config() {
	if [ ! -f "$config" ]; then
		fail "test configuration $config is missing; copy docs/test-host-config.yaml"
		return
	fi
	pass "test configuration $config exists"

	if grep -Eq '^[[:space:]]*dataset:[[:space:]]*'"$pool"'/' "$config"; then
		pass "zfs.dataset points inside $pool"
	else
		fail "zfs.dataset does not point inside $pool"
	fi
	if grep -Eq '^[[:space:]]+state:[[:space:]]+[^[:space:]]*\.harry/state([[:space:]]|$)' "$config"; then
		pass "paths.state points at a user-private harry path"
	else
		fail "paths.state is not a user-private ~/.harry/state path"
	fi
	if grep -Eq '^[[:space:]]+log:[[:space:]]+[^[:space:]]*\.harry/logs([[:space:]]|$)' "$config"; then
		pass "paths.log points at a user-private harry path"
	else
		fail "paths.log is not a user-private ~/.harry/logs path"
	fi
	if grep -Eq 'zroot/harry|/var/db/harry([[:space:]]|$)' "$config"; then
		fail "test configuration contains a production path"
	else
		pass "no production path found in the test configuration"
	fi
}

main() {
	require_freebsd
	require_root
	require_test_names

	printf 'Test host check: pool=%s dataset=%s config=%s\n\n' "$pool" "$dataset" "$config"

	check_versions
	check_boot_environments
	check_pool
	check_bhyve
	check_pf
	check_devfs
	check_ssh
	check_helper
	check_config

	printf '\nManual checks: console access and a new SSH session after the pf reload.\n'
	if [ "$failures" -gt 0 ]; then
		printf '\nFAILED: %d check(s) failed, %d warning(s).\n' "$failures" "$warnings"
		exit 1
	fi
	printf '\nPASS: all automated checks passed, %d warning(s).\n' "$warnings"
}

main

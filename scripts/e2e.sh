#!/bin/sh

# Run the FreeBSD acceptance harness with visible retries and artefact logs.
#
# Run this only inside an isolated FreeBSD guest or on a dedicated test host,
# never on a production system. The harness creates and removes its own
# file-backed pool, dataset, image, state file and test anchor per attempt.
#
# Environment:
#   HP_E2E_BINARY     prebuilt FreeBSD test binary (default: go test ./e2e)
#   HP_E2E_CLI        CLI binary (default bin/harry-potter, built if absent)
#   HP_E2E_ATTEMPTS   attempts before failing (default 2; timeouts are not retried)
#   HP_E2E_TIMEOUT    Go test timeout (default 15m)
#   HP_E2E_ARTEFACTS  log and diagnostics directory (default artefacts/e2e)

set -eu

attempts=${HP_E2E_ATTEMPTS:-2}
timeout=${HP_E2E_TIMEOUT:-15m}
artefacts=${HP_E2E_ARTEFACTS:-artefacts/e2e}
repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

die() {
  printf 'e2e: %s\n' "$*" >&2
  exit 1
}

emit_diagnostic() {
  value=$(printf '%s' "${2:-}" | tr '\r\n\t' '   ' | tr -cd '[:print:]' |
    sed 's/^ *//; s/ *$//' | cut -c1-160)
  [ -n "$value" ] || value=unavailable
  printf '%s=%s\n' "$1" "$value"
}

guest_diagnostics() {
  emit_diagnostic freebsd_version "$(freebsd-version -kru 2>/dev/null | tr '\n' ' ' || true)"
  emit_diagnostic uname "$(uname -K -U -m 2>/dev/null || true)"
  emit_diagnostic cpu_model "$(sysctl -n hw.model 2>/dev/null || true)"
  emit_diagnostic cpu_count "$(sysctl -n hw.ncpu 2>/dev/null || true)"
  emit_diagnostic memory_bytes "$(sysctl -n hw.physmem 2>/dev/null || true)"
  emit_diagnostic vm_guest "$(sysctl -n kern.vm_guest 2>/dev/null || true)"
}

[ "$(uname -s)" = FreeBSD ] || die "this script runs only on FreeBSD"
[ "$(id -u)" -eq 0 ] || die "this script must run as root"

case "$attempts" in
  '' | *[!0-9]* | 0) die "HP_E2E_ATTEMPTS must be a positive integer" ;;
esac
[ -n "$timeout" ] || die "HP_E2E_TIMEOUT must not be empty"

# Remove resources left behind by a timed-out or killed attempt. The harness
# cleans up after a normal run; a hard timeout kills it before its cleanup can
# run, and stale loopback routes then collide with the next attempt's subnets.
cleanup_stale() {
  for pool in $(zpool list -H -o name 2>/dev/null | grep '^hp-test-e2e-' || true); do
    zpool destroy -f "$pool" 2>/dev/null || true
  done

  for unit in $(mdconfig -l -t vnode 2>/dev/null || true); do
    detail=$(mdconfig -lv -u "$unit" 2>/dev/null || true)
    case "$detail" in
      *"/tmp/harry-potter-e2e-"*) mdconfig -d -u "$unit" 2>/dev/null || true ;;
    esac
  done
  rm -f /tmp/harry-potter-e2e-*.img 2>/dev/null || true
  for dir in /tmp/harry-potter-e2e-seed-*; do
    [ -d "$dir" ] || continue
    rm -rf "$dir"
  done

  for anchor in $(pfctl -sA 2>/dev/null | awk '$1 ~ /^harry-potter\/test\/e2e-/ {print $1}' || true); do
    pfctl -a "$anchor" -F all 2>/dev/null || true
  done

  for interface in $(ifconfig -l 2>/dev/null | tr ' ' '\n' | grep '^lo' || true); do
    [ "$interface" = "lo0" ] && continue
    config=$(ifconfig "$interface" 2>/dev/null || true)
    case "$config" in
      *"inet 10.96."* | *"inet 10.97."* | *"inet 10.99."*) ifconfig "$interface" destroy 2>/dev/null || true ;;
    esac
  done
}

cd "$repo_root"

if [ -z "${HP_E2E_CLI:-}" ]; then
  HP_E2E_CLI=bin/harry-potter
  if [ ! -x "$HP_E2E_CLI" ]; then
    command -v go >/dev/null 2>&1 || die "go is not installed and HP_E2E_CLI is not set"
    mkdir -p bin
    CGO_ENABLED=0 go build -o "$HP_E2E_CLI" .
  fi
  export HP_E2E_CLI
fi
[ -x "$HP_E2E_CLI" ] || die "$HP_E2E_CLI is not executable"

if [ -n "${HP_E2E_BINARY:-}" ]; then
  [ -x "$HP_E2E_BINARY" ] || die "$HP_E2E_BINARY is not executable"
else
  command -v go >/dev/null 2>&1 || die "go is not installed and HP_E2E_BINARY is not set"
fi

mkdir -p "$artefacts"

guest_diagnostics >"$artefacts/guest-diagnostics.txt"

attempt=1
while [ "$attempt" -le "$attempts" ]; do
  log="$artefacts/e2e-attempt-$attempt.log"
  status_file="$artefacts/e2e-attempt-$attempt.status"
  cleanup_stale
  rm -f "$status_file"
  {
    printf 'e2e: attempt %s of %s\n' "$attempt" "$attempts"
    guest_diagnostics | sed 's/^/e2e: guest /'
    if [ -f "$artefacts/runner-diagnostics.txt" ]; then
      sed 's/^/e2e: runner /' "$artefacts/runner-diagnostics.txt"
    fi
  } | tee "$log"

  started=$(date +%s)
  set +e
  if [ -n "${HP_E2E_BINARY:-}" ]; then
    {
      HP_E2E=1 "$HP_E2E_BINARY" -test.v -test.timeout="$timeout" 2>&1
      printf '%s\n' "$?" >"$status_file"
    } | tee -a "$log"
  else
    {
      HP_E2E=1 go test -v -timeout "$timeout" ./e2e 2>&1
      printf '%s\n' "$?" >"$status_file"
    } | tee -a "$log"
  fi
  status=$(cat "$status_file" 2>/dev/null || printf '1')
  rm -f "$status_file"
  set -e
  ended=$(date +%s)
  elapsed=$((ended - started))

  cleanup_stale
  if [ "$status" -eq 0 ]; then
    printf 'e2e: attempt %s passed in %ss\n' "$attempt" "$elapsed" | tee -a "$log"
    exit 0
  fi

  printf 'e2e: attempt %s failed with status %s after %ss\n' "$attempt" "$status" "$elapsed" | tee -a "$log" >&2
  if grep -q '^panic: test timed out after ' "$log"; then
    printf 'e2e: attempt %s timed out after %s; not retrying a timed-out suite (elapsed %ss)\n' "$attempt" "$timeout" "$elapsed" | tee -a "$log" >&2
    exit 1
  fi
  attempt=$((attempt + 1))
done

printf 'e2e: all %s attempts failed\n' "$attempts" >&2
exit 1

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
#   HP_E2E_ATTEMPTS   attempts before failing (default 2)
#   HP_E2E_ARTEFACTS  log and host-version directory (default artefacts/e2e)

set -eu

attempts=${HP_E2E_ATTEMPTS:-2}
artefacts=${HP_E2E_ARTEFACTS:-artefacts/e2e}
repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

die() {
  printf 'e2e: %s\n' "$*" >&2
  exit 1
}

[ "$(uname -s)" = FreeBSD ] || die "this script runs only on FreeBSD"
[ "$(id -u)" -eq 0 ] || die "this script must run as root"

case "$attempts" in
  '' | *[!0-9]* | 0) die "HP_E2E_ATTEMPTS must be a positive integer" ;;
esac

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

{
  printf 'freebsd-version -kru:\n'
  freebsd-version -kru 2>&1 || true
  printf 'uname -K -U -m:\n'
  uname -K -U -m 2>&1 || true
} >"$artefacts/host-version.txt"
cat "$artefacts/host-version.txt"

attempt=1
while [ "$attempt" -le "$attempts" ]; do
  log="$artefacts/e2e-attempt-$attempt.log"
  printf 'e2e: attempt %s of %s\n' "$attempt" "$attempts" >"$log"

  set +e
  if [ -n "${HP_E2E_BINARY:-}" ]; then
    HP_E2E=1 "$HP_E2E_BINARY" -test.v -test.timeout=20m >>"$log" 2>&1
  else
    HP_E2E=1 go test -v -timeout 20m ./e2e >>"$log" 2>&1
  fi
  status=$?
  set -e

  cat "$log"
  if [ "$status" -eq 0 ]; then
    printf 'e2e: attempt %s passed\n' "$attempt"
    exit 0
  fi

  printf 'e2e: attempt %s failed with status %s\n' "$attempt" "$status" >&2
  attempt=$((attempt + 1))
done

printf 'e2e: all %s attempts failed\n' "$attempts" >&2
exit 1

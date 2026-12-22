#!/bin/sh

# Enforce 100% statement coverage for every included package.
#
# Usage: scripts/quality-checks/coverage-gate.sh [profile]
#
# The profile is produced by `go test -coverprofile`. The following are outside
# the policy and never fail the gate:
#
# - main.go;
# - generated code (*_gen.go, *_generated.go, zz_generated* and *.pb.go, or a
#   file whose first line carries the Go generated-code marker);
# - the osExecRunner wrapper.
#
# Every other package must show 100% statement coverage. A package with no
# statements passes.

set -eu

profile=${1:-coverage.out}
script_dir=$(CDPATH="" cd -- "$(dirname -- "$0")" && pwd)

if [ ! -f "$profile" ]; then
  printf 'coverage profile not found: %s\n' "$profile" >&2
  exit 2
fi

module=$(go list -m)
funcs=$(mktemp "${TMPDIR:-/tmp}/coverage-func.XXXXXX")

cleanup() {
  rm -f "$funcs"
}
trap cleanup EXIT INT TERM

go tool cover -func="$profile" >"$funcs"

awk -v module="$module" -f "$script_dir/awk/coverage-gate.awk" "$funcs" "$profile"

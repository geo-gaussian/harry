#!/bin/sh

# Print the function-level coverage report and enforce the per-package gate.
#
# Usage: scripts/quality-checks/coverage-report.sh [profile]
#
# The profile is produced by `make coverage`. The gate excludes main.go,
# generated code and the osExecRunner wrapper; every other package must reach
# 100% statement coverage.

set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$repo_root"

profile=${1:-coverage.out}
if [ ! -f "$profile" ]; then
  printf 'coverage profile not found: %s\n' "$profile" >&2
  exit 2
fi

printf 'Coverage report from %s\n\n' "$profile"
printf 'Excluded from the gate: main.go, generated code and the osExecRunner wrapper.\n\n'
go tool cover -func="$profile"
printf '\n'
scripts/quality-checks/coverage-gate.sh "$profile"

#!/bin/sh

# Verify that the README Docker-compatibility badge matches the documented
# compatibility tables and that the licence badge links the licence.
#
# Usage: scripts/check-docker-compat.sh

set -eu

usage() {
	cat <<'EOF'
usage: scripts/check-docker-compat.sh

Counts Supported, Partial and Planned rows in docs/docker-compatibility.md and
checks the README Docker-compatible features badge and licence badge.
EOF
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
"") ;;
*)
	usage >&2
	exit 2
	;;
esac

root=$(git rev-parse --show-toplevel 2>/dev/null) || {
	printf 'check-docker-compat: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

doc=docs/docker-compatibility.md
readme=README.md
for file in "$doc" "$readme"; do
	[ -f "$file" ] || {
		printf 'check-docker-compat: missing %s\n' "$file" >&2
		exit 2
	}
done

counts=$(awk -F'|' '
	/^\|/ {
		status = $3
		gsub(/^[ \t]+|[ \t]+$/, "", status)
		if (status == "Status" || status ~ /^:---/) {
			next
		}
		if (status == "Supported") {
			supported++
		} else if (status == "Partial") {
			partial++
		} else if (status == "Planned") {
			planned++
		} else {
			printf "unknown compatibility status %s\n", status > "/dev/stderr"
			bad = 1
		}
	}
	END {
		if (bad) {
			exit 2
		}
		print supported + 0, partial + 0, planned + 0
	}
' "$doc") || exit 2
set -- $counts
supported=$1
partial=$2
planned=$3
total=$((supported + partial + planned))
if [ "$total" -le 0 ]; then
	printf 'check-docker-compat: no compatibility rows found\n' >&2
	exit 2
fi
percent=$(awk -v supported="$supported" -v total="$total" \
	'BEGIN { printf "%.0f", 100 * supported / total }')

badge=$(sed -n \
	's/.*img\.shields\.io\/badge\/Docker--compatible_features-\([0-9][0-9]*\)%2F\([0-9][0-9]*\)_%28\([0-9][0-9]*\)%25%29-blue.*/\1 \2 \3/p' \
	"$readme")
if [ -z "$badge" ]; then
	printf 'FAIL: %s: missing Docker-compatibility badge\n' "$readme" >&2
	exit 1
fi
matches=$(printf '%s\n' "$badge" | wc -l | tr -d ' ')
if [ "$matches" -ne 1 ]; then
	printf 'FAIL: %s: expected one Docker-compatibility badge, found %s\n' \
		"$readme" "$matches" >&2
	exit 1
fi
set -- $badge
if [ "$1" -ne "$supported" ] || [ "$2" -ne "$total" ] || [ "$3" -ne "$percent" ]; then
	printf 'FAIL: %s badge is %s/%s (%s%%), expected %s/%s (%s%%)\n' \
		"$readme" "$1" "$2" "$3" "$supported" "$total" "$percent" >&2
	exit 1
fi

if ! grep -q 'img.shields.io/badge/License-BSD_3--Clause-blue' "$readme" ||
	! grep -q '](LICENSE)' "$readme"; then
	printf 'FAIL: %s: missing BSD-3-Clause licence badge linking LICENSE\n' \
		"$readme" >&2
	exit 1
fi

printf 'PASS: Docker compatibility %s/%s (%s%%) matches README badge.\n' \
	"$supported" "$total" "$percent"

#!/bin/sh

# Enforce reviewable source, script and test file sizes.
#
# Usage: scripts/quality-checks/file-lengths.sh

set -eu

SOURCE_LIMIT=400
TEST_LIMIT=800
BASELINE=scripts/quality-checks/file-lengths-baseline.txt

usage() {
	cat <<'EOF'
usage: scripts/quality-checks/file-lengths.sh

Checks tracked functional Go files and scripts/*.sh against 400 lines and
tracked *_test.go files against 800 lines. Existing over-limit files are
allowed up to their recorded maximum in scripts/quality-checks/file-lengths-baseline.txt but
must not grow; stale baseline entries must be removed.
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
	printf 'file-lengths: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

[ -f "$BASELINE" ] || {
	printf 'file-lengths: missing %s\n' "$BASELINE" >&2
	exit 2
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-file-length.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

: >"$tmp/baseline"
fail=0
while IFS="$(printf '\t')" read -r path max || [ -n "${path:-}" ]; do
	case "$path" in
	'' | '#'*) continue ;;
	esac
	case "${max:-}" in
	'' | *[!0-9]*)
		printf 'FAIL: %s has an invalid baseline entry for %s\n' \
			"$BASELINE" "$path" >&2
		fail=1
		continue
		;;
	esac
	if [ ! -f "$path" ]; then
		printf 'FAIL: %s lists missing file %s\n' "$BASELINE" "$path" >&2
		fail=1
		continue
	fi
	printf '%s\t%s\n' "$path" "$max" >>"$tmp/baseline"
done <"$BASELINE"

git ls-files | grep -E '^scripts/.*\.sh$|\.go$' | sort >"$tmp/files"

baseline_used=0
while IFS= read -r file; do
	[ -n "$file" ] || continue
	case "$file" in
	*_test.go) limit=$TEST_LIMIT ;;
	*.go) limit=$SOURCE_LIMIT ;;
	scripts/*.sh) limit=$SOURCE_LIMIT ;;
	*) continue ;;
	esac

	lines=$(wc -l <"$file" | tr -d ' ')
	base=$(awk -F '\t' -v path="$file" \
		'$1 == path { print $2; exit }' "$tmp/baseline")
	if [ -n "$base" ]; then
		if [ "$lines" -gt "$base" ]; then
			printf 'FAIL: %s has %s lines, above its baseline of %s (limit %s)\n' \
				"$file" "$lines" "$base" "$limit" >&2
			fail=1
		elif [ "$lines" -le "$limit" ]; then
			printf 'FAIL: %s is within the %s-line limit; remove its stale baseline entry\n' \
				"$file" "$limit" >&2
			fail=1
		else
			baseline_used=$((baseline_used + 1))
		fi
	elif [ "$lines" -gt "$limit" ]; then
		printf 'FAIL: %s has %s lines, above the %s-line limit\n' \
			"$file" "$lines" "$limit" >&2
		fail=1
	fi
done <"$tmp/files"

while IFS="$(printf '\t')" read -r path max; do
	if ! grep -Fqx "$path" "$tmp/files"; then
		printf 'FAIL: %s entry %s is not a tracked Go file or scripts program\n' \
			"$BASELINE" "$path" >&2
		fail=1
	fi
done <"$tmp/baseline"

if [ "$fail" -ne 0 ]; then
	exit 1
fi
printf 'PASS: file lengths within limits (%s baseline exception(s)).\n' \
	"$baseline_used"

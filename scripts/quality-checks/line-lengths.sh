#!/bin/sh

# Enforce the .editorconfig maximum line lengths with a baseline for existing
# violations.
#
# Usage: scripts/quality-checks/line-lengths.sh

set -eu

BASELINE=scripts/quality-checks/line-lengths-baseline.txt

usage() {
	cat <<'EOF'
usage: scripts/quality-checks/line-lengths.sh

Checks tracked project-owned text files against the effective .editorconfig
maximum line lengths, expanding tabs using the configured tab width. Existing
violations are allowed up to their recorded maximum in
scripts/quality-checks/line-lengths-baseline.txt but may not grow; new
violations fail and stale baseline entries must be removed.
EOF
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
"")
	;;
*)
	usage >&2
	exit 2
	;;
esac

script_dir=$(CDPATH="" cd -- "$(dirname -- "$0")" && pwd)
awk_file="$script_dir/awk/line-lengths.awk"
root=$(git rev-parse --show-toplevel 2>/dev/null) || {
	printf 'line-lengths: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

[ -f "$awk_file" ] || {
	printf 'line-lengths: missing %s\n' "$awk_file" >&2
	exit 2
}
[ -f "$BASELINE" ] || {
	printf 'line-lengths: missing %s\n' "$BASELINE" >&2
	exit 2
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-line-lengths.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM
: >"$tmp/files"
: >"$tmp/actual"

git ls-files --cached --others --exclude-standard | sort >"$tmp/tracked"
while IFS= read -r file; do
	[ -n "$file" ] || continue
	case "$file" in
	.specify/* | testdata/* | */testdata/* | .github/skills/* | .opencode/* | \
		vendor/* | node_modules/* | go.sum | pnpm-lock.yaml)
		continue
		;;
	esac
	base=${file##*/}
	case "$base" in
	LICENSE | COPYING | NOTICE | CHANGELOG | AUTHORS)
		continue
		;;
	esac
	case "$file" in
	*.md | *.json)
		continue
		;;
	*.go | *.yaml | *.yml | *.sh | *.bash | *.zsh | *.fish | *.xml | *.html | *.htm | *.svg)
		limit=120
		;;
	*.css | *.scss | *.less | *.sass | *.ts | *.tsx | *.js | *.jsx | *.mjs | *.cjs | *.proto)
		limit=100
		;;
	*)
		limit=100
		;;
	esac
	if ! LC_ALL=C grep -Iq . "$file" 2>/dev/null; then
		continue
	fi
	printf '%s\n' "$file" >>"$tmp/files"
	count=$(LC_ALL=C awk -v limit="$limit" -v tab_width=2 -f "$awk_file" "$file")
	if [ "$count" -gt 0 ]; then
		printf '%s\t%s\t%s\n' "$file" "$count" "$limit" >>"$tmp/actual"
	fi
done <"$tmp/tracked"

: >"$tmp/baseline"
: >"$tmp/baseline-paths"
fail=0
base_used=0
while IFS="$(printf '\t')" read -r path max || [ -n "${path:-}" ]; do
	case "$path" in
	'' | '#'*) continue ;;
	esac
	case "${max:-}" in
	'' | *[!0-9]* | 0)
		printf 'FAIL: %s has an invalid baseline entry for %s\n' "$BASELINE" "$path" >&2
		fail=1
		continue
		;;
	esac
	if grep -Fqx "$path" "$tmp/baseline-paths"; then
		printf 'FAIL: %s lists %s more than once\n' "$BASELINE" "$path" >&2
		fail=1
		continue
	fi
	printf '%s\n' "$path" >>"$tmp/baseline-paths"
	if ! grep -Fqx "$path" "$tmp/files"; then
		printf 'FAIL: %s lists excluded or missing file %s\n' "$BASELINE" "$path" >&2
		fail=1
		continue
	fi
	actual=$(awk -F '\t' -v path="$path" '$1 == path { print $2; exit }' "$tmp/actual")
	actual=${actual:-0}
	if [ "$actual" -eq 0 ]; then
		printf 'FAIL: %s lists clean file %s; remove its baseline entry\n' "$BASELINE" "$path" >&2
		fail=1
	elif [ "$actual" -gt "$max" ]; then
		printf 'FAIL: %s has %s lines over the column limit, above baseline %s\n' "$path" "$actual" "$max" >&2
		fail=1
	else
		printf '%s\t%s\n' "$path" "$max" >>"$tmp/baseline"
		base_used=$((base_used + 1))
	fi
done <"$BASELINE"

while IFS="$(printf '\t')" read -r path count limit; do
	[ -n "$path" ] || continue
	if grep -Fqx "$path" "$tmp/baseline-paths"; then
		continue
	fi
	printf 'FAIL: %s has %s lines over its %s-column limit\n' "$path" "$count" "$limit" >&2
	fail=1
done <"$tmp/actual"

if [ "$fail" -ne 0 ]; then
	exit 1
fi
printf 'PASS: line lengths within limits (%s baseline exception(s)).\n' "$base_used"

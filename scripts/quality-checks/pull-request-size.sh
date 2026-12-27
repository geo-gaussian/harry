#!/bin/sh

# Enforce reviewable pull-request size limits.
#
# Usage: scripts/quality-checks/pull-request-size.sh [--base REF] [--head REF]

set -eu

FILE_LIMIT=20
LINE_LIMIT=800

usage() {
	cat <<'EOF'
usage: scripts/quality-checks/pull-request-size.sh [--base REF] [--head REF]

Checks the diff from base...head against 20 changed files and 800 added lines,
excluding fixture files under testdata/ directories. The base defaults to
origin/$GITHUB_BASE_REF for pull-request CI, then origin/main (falling back to
main), and the head defaults to HEAD.
EOF
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
"") ;;
*)
	if [ "${1#--}" = "$1" ]; then
		usage >&2
		exit 2
	fi
	;;
esac

base_arg=""
head_arg=""
while [ $# -gt 0 ]; do
	case "$1" in
	--base)
		if [ $# -lt 2 ] || [ -z "$2" ]; then
			printf 'pull-request-size: --base requires a ref\n' >&2
			exit 2
		fi
		base_arg=$2
		shift 2
		;;
	--base=*)
		base_arg=${1#*=}
		if [ -z "$base_arg" ]; then
			printf 'pull-request-size: --base requires a ref\n' >&2
			exit 2
		fi
		shift
		;;
	--head)
		if [ $# -lt 2 ] || [ -z "$2" ]; then
			printf 'pull-request-size: --head requires a ref\n' >&2
			exit 2
		fi
		head_arg=$2
		shift 2
		;;
	--head=*)
		head_arg=${1#*=}
		if [ -z "$head_arg" ]; then
			printf 'pull-request-size: --head requires a ref\n' >&2
			exit 2
		fi
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		usage >&2
		exit 2
		;;
	esac
done

root=$(git rev-parse --show-toplevel 2>/dev/null) || {
	printf 'pull-request-size: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

if [ -n "$base_arg" ]; then
	base_ref=$base_arg
elif [ -n "${BASE_REF:-}" ]; then
	base_ref=$BASE_REF
elif [ -n "${GITHUB_BASE_REF:-}" ]; then
	base_ref="origin/${GITHUB_BASE_REF}"
else
	base_ref="origin/main"
fi
if [ -n "$head_arg" ]; then
	head_ref=$head_arg
elif [ -n "${HEAD_REF:-}" ]; then
	head_ref=$HEAD_REF
else
	head_ref="HEAD"
fi

resolve_commit() {
	if git rev-parse --verify --quiet "${1}^{commit}" >/dev/null 2>&1; then
		git rev-parse --verify --quiet "${1}^{commit}"
		return 0
	fi
	return 1
}

if ! base_commit=$(resolve_commit "$base_ref"); then
	if [ "$base_ref" = "origin/main" ] && base_commit=$(resolve_commit "main"); then
		base_ref="main"
	else
		printf 'pull-request-size: cannot resolve base ref %s; fetch the base branch or pass --base\n' \
			"$base_ref" >&2
		exit 2
	fi
fi
if ! head_commit=$(resolve_commit "$head_ref"); then
	printf 'pull-request-size: cannot resolve head ref %s\n' "$head_ref" >&2
	exit 2
fi
if ! git merge-base "$base_commit" "$head_commit" >/dev/null 2>&1; then
	printf 'pull-request-size: base %s and head %s have no common history\n' \
		"$base_ref" "$head_ref" >&2
	exit 2
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-pr-size.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

git diff --numstat --no-renames "$base_commit...$head_commit" >"$tmp/numstat"

files=0
added=0
while IFS="$(printf '\t')" read -r added_field deleted path || [ -n "${path:-}" ]; do
	[ -n "${path:-}" ] || continue
	case "$path" in
	testdata/* | */testdata/*)
		continue
		;;
	esac
	files=$((files + 1))
	case "$added_field" in
	'' | *[!0-9]*) ;;
	*) added=$((added + added_field)) ;;
	esac
done <"$tmp/numstat"

fail_format='FAIL: pull request size is too large: changed files %s (limit %s), added lines %s (limit %s), '
fail_format="${fail_format}"'excluding fixtures under testdata/. Split this work into smaller tickets or '
fail_format="${fail_format}"'stacked pull requests.\n'
pass_format='PASS: pull request size is within limits: changed files %s (limit %s), added lines %s (limit %s), '
pass_format="${pass_format}"'excluding fixtures under testdata/.\n'
if [ "$files" -gt "$FILE_LIMIT" ] || [ "$added" -gt "$LINE_LIMIT" ]; then
	printf "$fail_format" "$files" "$FILE_LIMIT" "$added" "$LINE_LIMIT" >&2
	exit 1
fi
printf "$pass_format" "$files" "$FILE_LIMIT" "$added" "$LINE_LIMIT"

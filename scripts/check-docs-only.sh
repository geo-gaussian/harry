#!/bin/sh

# Report whether a commit range changes only documentation.
#
# Usage: scripts/check-docs-only.sh [--base REF] [--head REF]
#
# Prints docs_only=true when every changed path is documentation and
# docs_only=false otherwise. The base defaults to BASE_REF, then
# origin/$GITHUB_BASE_REF for pull-request CI, then origin/main (falling back
# to main); the head defaults to HEAD_REF, then HEAD. An unresolvable range or
# failed diff prints docs_only=false so callers run the full checks.

set -eu

usage() {
	cat <<'EOF'
usage: scripts/check-docs-only.sh [--base REF] [--head REF]

Checks whether the diff from base...head changes only documentation paths.
Markdown files, LICENSE, the Pages site configuration and documentation
templates are documentation; every other path requires the full checks.
The base defaults to BASE_REF, then origin/$GITHUB_BASE_REF for pull-request
CI, then origin/main (falling back to main), and the head defaults to HEAD_REF,
then HEAD. Prints docs_only=true or docs_only=false.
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
			printf 'check-docs-only: --base requires a ref\n' >&2
			exit 2
		fi
		base_arg=$2
		shift 2
		;;
	--base=*)
		base_arg=${1#*=}
		if [ -z "$base_arg" ]; then
			printf 'check-docs-only: --base requires a ref\n' >&2
			exit 2
		fi
		shift
		;;
	--head)
		if [ $# -lt 2 ] || [ -z "$2" ]; then
			printf 'check-docs-only: --head requires a ref\n' >&2
			exit 2
		fi
		head_arg=$2
		shift 2
		;;
	--head=*)
		head_arg=${1#*=}
		if [ -z "$head_arg" ]; then
			printf 'check-docs-only: --head requires a ref\n' >&2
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
	printf 'check-docs-only: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

fallback() {
	printf 'check-docs-only: %s; treating the range as not documentation-only\n' "$1" >&2
	printf 'docs_only=false\n'
	exit 0
}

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
		fallback "cannot resolve base ref $base_ref"
	fi
fi
if ! head_commit=$(resolve_commit "$head_ref"); then
	fallback "cannot resolve head ref $head_ref"
fi
if ! git merge-base "$base_commit" "$head_commit" >/dev/null 2>&1; then
	fallback "base $base_ref and head $head_ref have no common history"
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-docs-only.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

if ! git diff --name-only --no-renames "$base_commit...$head_commit" >"$tmp/changed"; then
	fallback "cannot diff base $base_ref and head $head_ref"
fi

files=0
while IFS= read -r path || [ -n "${path:-}" ]; do
	[ -n "$path" ] || continue
	files=$((files + 1))
	case "$path" in
	*.md | LICENSE | docs/_config.yml | .github/DISCUSSION_TEMPLATE/*.yml | .github/DISCUSSION_TEMPLATE/*.yaml)
		;;
	*)
		printf 'check-docs-only: non-documentation path changed: %s\n' "$path" >&2
		printf 'docs_only=false\n'
		exit 0
		;;
	esac
done <"$tmp/changed"

printf 'check-docs-only: %s changed path(s) are documentation-only\n' "$files" >&2
printf 'docs_only=true\n'

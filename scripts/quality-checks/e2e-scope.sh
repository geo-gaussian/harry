#!/bin/sh

# Report whether a commit range can skip the FreeBSD E2E job.
#
# Usage: scripts/quality-checks/e2e-scope.sh [--base REF] [--head REF]
#
# Prints skip_e2e=true when every changed path is an explicitly allowlisted
# non-runtime path and skip_e2e=false otherwise. Pull requests use their base
# and head SHAs; branch pushes use EVENT_NAME=push with EVENT_REF=refs/heads/*
# and the before..sha range. Tag pushes always require E2E. The base defaults
# to BASE_REF, then origin/$GITHUB_BASE_REF, then origin/main (falling back to
# main); the head defaults to HEAD_REF, then HEAD. An unresolvable range or
# failed diff prints skip_e2e=false so callers run the full E2E job.

set -eu

usage() {
	cat <<'EOF'
usage: scripts/quality-checks/e2e-scope.sh [--base REF] [--head REF]

Checks whether the diff from base...head changes only explicitly allowlisted
non-runtime paths that cannot affect the FreeBSD E2E suite. Documentation,
process and repository metadata, issue and discussion templates, and lint or
maintainer-only scripts are skippable; runtime code, Makefile, testdata, E2E
and host scripts, workflow files and this classifier are not. The base defaults
to BASE_REF, then origin/$GITHUB_BASE_REF for pull-request CI, then origin/main
(falling back to main), and the head defaults to HEAD_REF, then HEAD. Prints
skip_e2e=true or skip_e2e=false.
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
			printf 'e2e-scope: --base requires a ref\n' >&2
			exit 2
		fi
		base_arg=$2
		shift 2
		;;
	--base=*)
		base_arg=${1#*=}
		if [ -z "$base_arg" ]; then
			printf 'e2e-scope: --base requires a ref\n' >&2
			exit 2
		fi
		shift
		;;
	--head)
		if [ $# -lt 2 ] || [ -z "$2" ]; then
			printf 'e2e-scope: --head requires a ref\n' >&2
			exit 2
		fi
		head_arg=$2
		shift 2
		;;
	--head=*)
		head_arg=${1#*=}
		if [ -z "$head_arg" ]; then
			printf 'e2e-scope: --head requires a ref\n' >&2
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
	printf 'e2e-scope: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

if [ "${EVENT_NAME:-}" = "push" ]; then
	case "${EVENT_REF:-}" in
	refs/heads/*) : ;;
	*)
		printf 'e2e-scope: non-branch push; treating the range as E2E-required\n' >&2
		printf 'skip_e2e=false\n'
		exit 0
		;;
	esac
fi

fallback() {
	printf 'e2e-scope: %s; treating the range as E2E-required\n' "$1" >&2
	printf 'skip_e2e=false\n'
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

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-e2e-skip.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

if ! git diff --name-only --no-renames "$base_commit...$head_commit" >"$tmp/changed"; then
	fallback "cannot diff base $base_ref and head $head_ref"
fi

files=0
while IFS= read -r path || [ -n "${path:-}" ]; do
	[ -n "$path" ] || continue
	files=$((files + 1))
	case "$path" in
	*.md | LICENSE | docs/_config.yml | \
		.github/ISSUE_TEMPLATE/* | .github/DISCUSSION_TEMPLATE/*.yml | \
		.github/DISCUSSION_TEMPLATE/*.yaml | \
		.specify/* | .cspell/* | cspell.config.yaml | .editorconfig | \
		.npmrc | pnpm-lock.yaml | package.json | codecov.yaml | \
		scripts/quality-checks/ticket-audit.sh | scripts/quality-checks/phase-exit-audit.sh | \
			scripts/quality-checks/ticket-key.sh | scripts/quality-checks/documentation-links.sh | \
		scripts/quality-checks/formatting.sh | scripts/quality-checks/file-extensions.sh | \
		scripts/quality-checks/docker-compatibility.sh | scripts/quality-checks/file-lengths.sh | \
		scripts/quality-checks/inline-programs.sh | scripts/quality-checks/pull-request-description.sh | \
		scripts/quality-checks/pull-request-size.sh | scripts/quality-checks/sensitive-assets.sh | \
		scripts/quality-checks/stack-gate.sh | \
		scripts/quality-checks/sync-pull-request-state.sh | \
		scripts/quality-checks/windows-build.sh | \
		scripts/quality-checks/line-lengths.sh | \
		scripts/quality-checks/line-lengths-baseline.txt | \
		scripts/quality-checks/awk/line-lengths.awk | \
		scripts/quality-checks/coverage-*.sh)
		;;
	*)
		printf 'e2e-scope: E2E-required path changed: %s\n' "$path" >&2
		printf 'skip_e2e=false\n'
		exit 0
		;;
	esac
done <"$tmp/changed"

if [ "$files" -eq 0 ]; then
	fallback "no changed paths"
fi

printf 'e2e-scope: %s changed path(s) are in the non-runtime list\n' "$files" >&2
printf 'skip_e2e=true\n'

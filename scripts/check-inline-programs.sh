#!/bin/sh

# Enforce Principle VI: programs, scripts, build files and runtime templates
# belong in standalone files, not inline in workflows, Makefiles, CI, shell
# scripts or Go source.
#
# Usage: scripts/check-inline-programs.sh

set -eu

usage() {
	cat >&2 <<'EOF'
usage: scripts/check-inline-programs.sh

Checks workflows, Makefile recipes, shell scripts and Go source for inline
multi-line programs, scripts, build-file fixtures and embedded shebangs.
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

script_dir=$(CDPATH="" cd -- "$(dirname -- "$0")" && pwd)
awk_dir="$script_dir/awk"
root=$(git rev-parse --show-toplevel 2>/dev/null) || {
	printf 'check-inline-programs: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-inline-programs.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM
violations="$tmp/violations"
: >"$violations"

# Workflow run: steps must be a single command or script invocation.
git ls-files --cached --others --exclude-standard '*.yaml' '*.yml' |
	grep -E '^(\.github/workflows/|\.forgejo/workflows/|\.github/actions/)' >"$tmp/workflows" || true
while IFS= read -r file; do
	[ -n "$file" ] || continue
	awk -f "$awk_dir/check-workflows.awk" -v f="$file" "$file" >>"$violations"
done <"$tmp/workflows"

# Makefile recipes must be single commands; no continuations, heredocs or
# inline shell control blocks.
if [ -f Makefile ]; then
	awk -f "$awk_dir/check-makefile.awk" -v f=Makefile Makefile >>"$violations"
fi

# Shell scripts must not embed multi-line filter or interpreter programs.
git ls-files --cached --others --exclude-standard 'scripts/*.sh' '.githooks/*' >"$tmp/shellfiles" || true
while IFS= read -r file; do
	[ -f "$file" ] || continue
	awk -f "$awk_dir/check-shell-programs.awk" -v f="$file" "$file" >>"$violations"
done <"$tmp/shellfiles"

# Go source must not embed shebangs or multi-line program/build-file text.
# Shell scripts and fixtures belong in scripts/, testdata/ or embedded
# template files.
git ls-files --cached --others --exclude-standard '*.go' |
	grep -v -E '^(node_modules|vendor)/' >"$tmp/go_files" || true
while IFS= read -r file; do
	[ -n "$file" ] || continue
	awk -f "$awk_dir/check-go-shebang.awk" -v f="$file" "$file" >>"$violations"
	awk -f "$awk_dir/check-go-raw.awk" -v f="$file" "$file" >>"$violations"
done <"$tmp/go_files"

if [ -s "$violations" ]; then
	cat "$violations" >&2
	exit 1
fi
printf 'PASS: no inline programs or scripts found.\n'

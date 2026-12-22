#!/bin/sh

# Check project-authored Markdown for broken relative links.
#
# Usage: scripts/quality-checks/documentation-links.sh
#
# Only relative file links are checked. External URLs, Markdown anchors and
# links inside fenced code are outside this check and remain manual review
# items. Managed Spec Kit, skill and dependency assets are skipped. Issue and
# pull request templates resolve relative links from the repository root,
# matching how GitHub renders them.

set -eu

root=$(git rev-parse --show-toplevel 2>/dev/null) || {
	printf 'documentation-links: not inside a Git repository\n' >&2
	exit 2
}
cd "$root"

files=$(git ls-files '*.md' |
	grep -v -E '^(\.specify|\.opencode|\.github/skills|node_modules)/' || true)

if [ -z "$files" ]; then
	printf 'documentation-links: no Markdown files found\n'
	exit 0
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-documentation-links.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM
: >"$tmp/links"
: >"$tmp/findings"
checked=0

for file in $files; do
	awk -v file="$file" -f "$root/scripts/quality-checks/awk/documentation-links.awk" "$file" >>"$tmp/links"
done

while IFS="$(printf '\t')" read -r file line target; do
	[ -n "$file" ] || continue
	case "$target" in
	http://* | https://* | mailto:* | tel:* | '#'* | '{'* | '<'*)
		continue
		;;
	esac

	path=${target%%#*}
	[ -n "$path" ] || continue
	checked=$((checked + 1))

	case "$file" in
	.github/ISSUE_TEMPLATE/* | .github/DISCUSSION_TEMPLATE/* | .github/pull_request_template.md)
		dir=.
		;;
	*)
		dir=$(dirname "$file")
		;;
	esac

	if [ ! -e "$dir/$path" ]; then
		printf 'FAIL %s:%s: missing %s\n' "$file" "$line" "$target" \
			>>"$tmp/findings"
	fi
done <"$tmp/links"

if [ -s "$tmp/findings" ]; then
	cat "$tmp/findings"
	printf '\nFAIL: broken relative Markdown links found.\n' >&2
	exit 1
fi

count=$(printf '%s\n' "$files" | wc -l | tr -d ' ')
printf 'PASS: checked %s relative Markdown links in %s files; all targets exist.\n' \
	"$checked" "$count"

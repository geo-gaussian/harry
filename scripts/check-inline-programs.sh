#!/bin/sh

# Enforce Principle VI: programs, scripts, build files and runtime templates
# belong in standalone files, not inline in workflows, Makefiles, CI or Go
# source.
#
# Usage: scripts/check-inline-programs.sh

set -eu

usage() {
	cat >&2 <<'EOF'
usage: scripts/check-inline-programs.sh

Checks workflows, Makefile recipes and Go source for inline multi-line
programs, scripts, build-file fixtures and embedded shebangs.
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
	awk -v f="$file" '
		/^[[:space:]]*(-[[:space:]]+)?run:[[:space:]]*/ {
			value = $0
			sub(/^[[:space:]]*(-[[:space:]]+)?run:[[:space:]]*/, "", value)
			if (value == "" || value ~ /^[|>]/) {
				printf "FAIL: %s:%d: workflow run must be one command or script invocation\n", f, NR
			} else if (value ~ /&&|\|\||;/) {
				printf "FAIL: %s:%d: workflow run must not chain shell commands\n", f, NR
			}
		}
	' "$file" >>"$violations"
done <"$tmp/workflows"

# Makefile recipes must be single commands; no continuations, heredocs or
# inline shell control blocks.
if [ -f Makefile ]; then
	awk -v f=Makefile '
		/^\t/ {
			if ($0 ~ /\\[[:space:]]*$/) {
				printf "FAIL: %s:%d: Makefile recipe must not use line continuation\n", f, NR
			}
			if ($0 ~ /<<-?[[:space:]]*[A-Za-z_]/) {
				printf "FAIL: %s:%d: Makefile recipe must not embed a heredoc\n", f, NR
			}
			if ($0 ~ /^[[:space:]]*[@+-]?[[:space:]]*(if|for|while|until|case|function)[[:space:]]/) {
				printf "FAIL: %s:%d: Makefile recipe must not embed a shell control block\n", f, NR
			}
			if ($0 ~ /&&|\|\||;/) {
				printf "FAIL: %s:%d: Makefile recipe must invoke one command\n", f, NR
			}
		}
	' Makefile >>"$violations"
fi

# Go source must not embed shebangs or multi-line program/build-file text.
# Shell scripts and fixtures belong in scripts/, testdata/ or embedded
# template files.
git ls-files --cached --others --exclude-standard '*.go' |
	grep -v -E '^(node_modules|vendor)/' >"$tmp/go_files" || true
while IFS= read -r file; do
	[ -n "$file" ] || continue
	awk -v f="$file" '
		index($0, "#!/") > 0 || $0 ~ /#![[:space:]]+\// {
			printf "FAIL: %s:%d: Go source must not embed a shebang; use a script or template file\n", f, NR
		}
	' "$file" >>"$violations"
	awk -v f="$file" '
		BEGIN { inside_raw = 0; start = 0; raw = "" }
		{
			line = $0
			count = 0
			rest = line
			while ((index_at = index(rest, "`")) > 0) {
				count++
				rest = substr(rest, index_at + 1)
			}
			if (!inside_raw) {
				if (count % 2 == 1) {
					inside_raw = 1
					start = NR
					index_at = index(line, "`")
					raw = substr(line, index_at + 1)
				}
				next
			}
			if (count % 2 == 1) {
				index_at = index(line, "`")
				raw = raw "\n" substr(line, 1, index_at - 1)
				check_raw(f, start, raw)
				inside_raw = 0
				raw = ""
				next
			}
			raw = raw "\n" line
		}
		function check_raw(file, line_number, content, parts, total, part, line) {
			if (content !~ /\n/) {
				return
			}
			total = split(content, parts, "\n")
			for (part = 1; part <= total; part++) {
				line = parts[part]
				if (line ~ /^[[:space:]]*(#!|FROM[[:space:]]|RUN[[:space:]]|COPY[[:space:]]|ADD[[:space:]]|ENV[[:space:]]|EXPOSE[[:space:]]|WORKDIR[[:space:]]|USER[[:space:]]|SHELL[[:space:]]|LABEL[[:space:]]|MAINTAINER[[:space:]]|ENTRYPOINT[[:space:]]|CMD[[:space:]]|VOLUME[[:space:]]|STOPSIGNAL[[:space:]]|HEALTHCHECK[[:space:]]|ARG[[:space:]]|ONBUILD[[:space:]]|set -e[[:space:]]*$|exec[[:space:]]|\/bin\/|\/usr\/[^\/]*\/)/) {
					printf "FAIL: %s:%d: multi-line program/build text must live in a file (testdata or template)\n", file, line_number
					return
				}
			}
		}
	' "$file" >>"$violations"
done <"$tmp/go_files"

if [ -s "$violations" ]; then
	cat "$violations" >&2
	exit 1
fi
printf 'PASS: no inline programs or scripts found.\n'

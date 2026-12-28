#!/bin/sh

# cspell:ignore pousr AKIA abprs earer

# Sanity-check spike attachments before uploading them to a Discussion or Pages.
#
# Usage: scripts/quality-checks/sensitive-assets.sh [directory]
#
# The default directory is bin/spikes. The check reports common secret patterns
# without printing the matching text. It skips binary files. A pass is not a
# guarantee: review every attachment manually before uploading it. If the
# default directory is absent, the check reports that nothing is staged and
# exits successfully; a different missing directory is an error.

set -eu

dir=${1:-bin/spikes}

if [ ! -d "$dir" ]; then
	if [ "$dir" = "bin/spikes" ]; then
		printf 'sensitive-assets: no staged attachments in %s; nothing to check\n' "$dir"
		exit 0
	fi
	printf 'sensitive-assets: %s is not a directory\n' "$dir" >&2
	exit 2
fi

findings=$(mktemp "${TMPDIR:-/tmp}/hp-spike-assets.XXXXXX")
trap 'rm -f "$findings"' EXIT INT TERM

check() {
	label=$1
	pattern=$2
	find "$dir" -type f -print | while IFS= read -r file; do
		line=$(grep -I -n -m1 -E -e "$pattern" "$file" 2>/dev/null | cut -d: -f1 || true)
		if [ -n "$line" ]; then
			printf 'FAIL %s:%s: possible %s\n' "$file" "$line" "$label" >>"$findings"
		fi
	done
}

check "private key" '-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----'
check "GitHub token" 'gh[pousr]_[A-Za-z0-9_]{20,}'
check "GitHub fine-grained token" 'github_pat_[A-Za-z0-9_]{20,}'
check "AWS access key" 'AKIA[0-9A-Z]{16}'
check "Slack token" 'xox[abprs]-[A-Za-z0-9-]{10,}'
check "Google API key" 'AIza[0-9A-Za-z_-]{35}'
check "OpenAI API key" 'sk-[A-Za-z0-9]{20,}'
check "bearer token" '[Bb]earer [A-Za-z0-9._~+/-]{20,}'
check "credentials in a URL" '://[^/:@[:space:]]+:[^/@[:space:]]+@'
secret_pattern='(password|passwd|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret)'
secret_pattern="${secret_pattern}"'[[:space:]]*[:=][[:space:]]*[^[:space:]]{8,}'
check "secret assignment" "$secret_pattern"

if [ -s "$findings" ]; then
	cat "$findings"
	printf '\nFAIL: possible sensitive values found. Review and redact before uploading.\n' >&2
	exit 1
fi

printf 'PASS: no common secret patterns found in %s\n' "$dir"
printf 'Manual review is still required; this is a sanity check, not a guarantee.\n'

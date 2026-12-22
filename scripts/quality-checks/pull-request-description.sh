#!/bin/sh

# Validate a pull request description against the repository template rules.
#
# Usage: scripts/quality-checks/pull-request-description.sh
#
# Reads the pull request metadata from the environment provided by the pull
# request metadata workflow. See DEVELOPMENT.md for the rules.

set -eu

usage() {
	cat <<'EOF'
usage: scripts/quality-checks/pull-request-description.sh

Environment:
  PR_BODY      pull request description from the template
  PR_TITLE     pull request title
  PR_AUTHOR    pull request author login
  PR_IS_DRAFT  true when the pull request is a draft
  PR_ACTION    pull request event action

Validates the required headings, the Task and Requirements tracking lines,
the Closes/Refs/Part of ticket line, the concise Summary budget,
checkbox-only Testing items and draft/ready state. Dependabot-authored pull
requests are exempt.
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

case "${PR_AUTHOR:-}" in
dependabot | 'dependabot[bot]' | app/dependabot)
	printf 'pull-request-description: Dependabot pull request exempt\n'
	exit 0
	;;
esac

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-pr-description.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM
: >"$tmp/summary"
: >"$tmp/testing"
: >"$tmp/impact"

printf '%s\n' "${PR_BODY:-}" | tr -d '\r' >"$tmp/body"

findings=0
fail() {
	printf 'FAIL  %s\n' "$1" >&2
	findings=$((findings + 1))
}

title_number=""
case "${PR_TITLE:-}" in
HP-[0-9]*)
	title_prefix=${PR_TITLE%%:*}
	title_number=${title_prefix#HP-}
	case "$title_number" in
	'' | *[!0-9]*)
		title_number=""
		fail "pull request title must start with 'HP-<issue number>: '"
		;;
	*)
		case "${PR_TITLE:-}" in
		"HP-$title_number: "*) : ;;
		*)
			title_number=""
			fail "pull request title must start with 'HP-<issue number>: '"
			;;
		esac
		;;
	esac
	;;
*)
	fail "pull request title must start with 'HP-<issue number>: '"
	;;
esac

summary_seen=0
testing_seen=0
impact_seen=0
in_comment=0
section=""
task_count=0
task_value=""
req_count=0
req_value=""

while IFS= read -r line || [ -n "${line:-}" ]; do
	case "$line" in
	*"<!--"*)
		if [ "$in_comment" -eq 0 ]; then
			case "$line" in
			*"-->"*) continue ;;
			esac
			in_comment=1
			continue
		fi
		;;
	esac
	if [ "$in_comment" -eq 1 ]; then
		case "$line" in
		*"-->"*) in_comment=0 ;;
		esac
		continue
	fi

	case "$line" in
	"Task: "*)
		task_count=$((task_count + 1))
		task_value=${line#Task: }
		;;
	"Requirements: "*)
		req_count=$((req_count + 1))
		req_value=${line#Requirements: }
		;;
	esac

	case "$line" in
	"## 📝 Summary")
		summary_seen=1
		section="summary"
		continue
		;;
	"## 🧪 Testing")
		testing_seen=1
		section="testing"
		continue
		;;
	"## 📋 Impact and Documentation")
		impact_seen=1
		section="impact"
		continue
		;;
	"## "*)
		section="other"
		continue
		;;
	esac

	case "$line" in
	*[![:space:]]*)
		case "$section" in
		summary)
			case "$line" in
			"Task: "* | "Requirements: "*) : ;;
			*)
				if ! printf '%s\n' "$line" | grep -i -E -q \
					'^(closes?|closed|fixes?|fixed|resolves?|resolved|refs?|references|part of) #[0-9]+'; then
					printf '%s\n' "$line" >>"$tmp/summary"
				fi
				;;
			esac
			;;
		testing) printf '%s\n' "$line" >>"$tmp/testing" ;;
		impact) printf '%s\n' "$line" >>"$tmp/impact" ;;
		esac
		;;
	esac
done <"$tmp/body"

[ "$summary_seen" -eq 1 ] || fail "missing heading '## 📝 Summary'"
[ "$testing_seen" -eq 1 ] || fail "missing heading '## 🧪 Testing'"
[ "$impact_seen" -eq 1 ] || fail "missing heading '## 📋 Impact and Documentation'"

if [ "$summary_seen" -eq 1 ]; then
	if [ ! -s "$tmp/summary" ]; then
		fail "Summary must not be empty"
	else
		summary_chars=$(tr -d '\n' <"$tmp/summary" | wc -m | tr -d ' ')
		if [ "$summary_chars" -gt 600 ]; then
			fail "Summary must be 600 characters or fewer (found $summary_chars)"
		fi
		summary_bullets=$(grep -c -E '^[-*][[:space:]]' "$tmp/summary" 2>/dev/null || true)
		[ -n "$summary_bullets" ] || summary_bullets=0
		if [ "$summary_bullets" -gt 3 ]; then
			fail "Summary must contain at most three bullets (found $summary_bullets)"
		fi
	fi
fi

if [ "$impact_seen" -eq 1 ] && [ ! -s "$tmp/impact" ]; then
	fail "Impact and Documentation must not be empty"
fi

if [ -n "$title_number" ]; then
	if ! grep -i -E -q \
		"(closes?|closed|fixes?|fixed|resolves?|resolved|refs?|references|part of) #${title_number}([^0-9]|$)" \
		"$tmp/body"; then
		fail "body must reference ticket #$title_number with Closes, Refs or Part of"
	fi
else
	if ! grep -i -E -q \
		"(closes?|closed|fixes?|fixed|resolves?|resolved|refs?|references|part of) #[0-9]+([^0-9]|$)" \
		"$tmp/body"; then
		fail "body must reference a ticket with Closes, Refs or Part of"
	fi
fi

if [ "$task_count" -ne 1 ]; then
	fail "body must contain exactly one 'Task: TNNN' or 'Task: none (reason)' line (found $task_count)"
elif ! printf '%s\n' "$task_value" | grep -E -q '^(T[0-9]+|none \([^()]+\))[[:space:]]*$'; then
	fail "Task line must be TNNN or none (reason)"
fi

if [ "$req_count" -ne 1 ]; then
	fail "body must contain exactly one 'Requirements: ...' line (found $req_count)"
elif ! printf '%s\n' "$req_value" | grep -E -q '^(none( \([^()]+\))?|(FR|US|OD|SC)-?[0-9]+(, (FR|US|OD|SC)-?[0-9]+)*)[[:space:]]*$'; then
	fail "Requirements line must list FR/US/OD/SC IDs or none (reason)"
fi

testing_items=0
testing_unchecked=0
if [ "$testing_seen" -eq 1 ]; then
	while IFS= read -r line || [ -n "${line:-}" ]; do
		case "$line" in
		"- [ ] "*)
			testing_items=$((testing_items + 1))
			testing_unchecked=$((testing_unchecked + 1))
			case "${line#"- [ ] "}" in
			*[![:space:]]*) : ;;
			*) fail "Testing tick box must describe a check: $line" ;;
			esac
			;;
		"- [x] "*)
			testing_items=$((testing_items + 1))
			case "${line#"- [x] "}" in
			*[![:space:]]*) : ;;
			*) fail "Testing tick box must describe a check: $line" ;;
			esac
			;;
		"- [X] "*)
			testing_items=$((testing_items + 1))
			case "${line#"- [X] "}" in
			*[![:space:]]*) : ;;
			*) fail "Testing tick box must describe a check: $line" ;;
			esac
			;;
		*)
			fail "Testing items must be tick boxes: $line"
			;;
		esac
	done <"$tmp/testing"
	if [ "$testing_items" -eq 0 ]; then
		fail "Testing must contain at least one tick box item"
	fi
fi

if [ "${PR_ACTION:-}" = "opened" ] && [ "${PR_IS_DRAFT:-}" != "true" ]; then
	fail "pull requests must be opened as drafts and marked ready after checks and audit"
fi

if [ "${PR_IS_DRAFT:-}" != "true" ] && [ "$testing_unchecked" -gt 0 ]; then
	fail "all Testing tick boxes must be ticked before marking the pull request ready"
fi

if [ "$findings" -eq 0 ]; then
	printf 'PASS: pull request description meets the template rules\n'
	exit 0
fi
printf 'FAIL: %d pull request description finding(s).\n' "$findings" >&2
exit 1

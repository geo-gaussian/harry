#!/bin/sh

# Audit whether a phase's tracker house is clean enough to exit.
#
# Usage: scripts/quality-checks/phase-exit-audit.sh PHASE
#
# Read-only. Requires an authenticated gh CLI with repository access to read
# issues and issue comments. A maintainer comment must be by an OWNER, MEMBER
# or COLLABORATOR author association. Exits 0 when every open phase ticket is
# absent or carries a valid carry-over, 1 on findings and 2 on usage or
# permission problems. Run scripts/quality-checks/ticket-audit.sh as well
# before exiting a phase.

set -eu

usage() {
	cat <<'USAGE'
usage: scripts/quality-checks/phase-exit-audit.sh PHASE

Audit whether a phase house is clean for exit. A phase is the phase number from
phase/N, for example 3 or phase/3. Every open concrete ticket in the phase
either must be closed or must carry:
  - the carry-over/approved label;
  - an assignee;
  - a maintainer comment containing non-empty lines:
      Carry-over approved for phase <PHASE> exit: <reason>
      Receiving phase: <phase>
      Risk: <residual risk>
      Review trigger: <date or condition>

Open partition epics are reported so they close with the phase exit and are not
counted as findings. Phase membership is read from the phase/N label or the
Phase N milestone. Run scripts/quality-checks/ticket-audit.sh as well before a
phase exit.
USAGE
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
esac
[ "$#" -eq 1 ] || {
	usage >&2
	exit 2
}
phase_arg=$1
case "$phase_arg" in
phase/*)
	phase=${phase_arg#phase/}
	;;
*)
	phase=$phase_arg
	;;
esac
case "$phase" in
'' | *[!0-9]*)
	usage >&2
	exit 2
	;;
esac

command -v gh >/dev/null 2>&1 || {
	echo "phase-exit-audit: gh is required" >&2
	exit 2
}
gh auth status >/dev/null 2>&1 || {
	echo "phase-exit-audit: gh must be authenticated" >&2
	exit 2
}

repo=$(gh repo view --json nameWithOwner -q .nameWithOwner)
label="phase/$phase"
milestone_prefix="Phase $phase "

milestone=$(gh api "repos/$repo/milestones?state=all&per_page=100" --paginate \
	--jq '.[] | select(.title | startswith("'"$milestone_prefix"'")) | .title' |
	sed -n '1p')
[ -n "$milestone" ] || {
	echo "phase-exit-audit: no milestone titled 'Phase $phase ...' found" >&2
	exit 2
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-phase-exit.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

link() {
	printf 'https://github.com/%s/issues/%s' "$repo" "$1"
}

findings=0
finding() {
	printf 'FAIL  %s\n' "$1"
	findings=$((findings + 1))
}

if ! gh api "repos/$repo/issues?state=open&per_page=100" --paginate \
	--jq '.[] | select(.pull_request == null)
		| select(any(.labels[]?; .name == "'"$label"'")
			or ((.milestone.title // "") | startswith("'"$milestone_prefix"'")))
		| [.number, (.title // ""), ([.labels[]?.name] | join(",")),
			((.assignees // []) | length)] | @tsv' >"$tmp/open" 2>"$tmp/error"; then
	echo "phase-exit-audit: cannot read issues: $(cat "$tmp/error")" >&2
	exit 2
fi

approval_comment_exists() {
	number=$1
	comments=$(gh api "repos/$repo/issues/$number/comments?per_page=100" --paginate \
		--jq '.[] | select(.author_association == "OWNER"
				or .author_association == "MEMBER"
				or .author_association == "COLLABORATOR")
			| select((.body // "") | test("(?m)^Carry-over approved for phase '"$phase"' exit: .*\\S"))
			| select((.body // "") | test("(?m)^Receiving phase: .*\\S"))
			| select((.body // "") | test("(?m)^Risk: .*\\S"))
			| select((.body // "") | test("(?m)^Review trigger: .*\\S"))
			| "approved"' 2>"$tmp/error") || {
		echo "phase-exit-audit: cannot read comments for #$number: $(cat "$tmp/error")" >&2
		exit 2
	}
	printf '%s\n' "$comments" | grep -qx approved
}

: >"$tmp/carryovers"
open_tickets=0
approved=0
epics=0
while IFS="$(printf '\t')" read -r number title labels assignees; do
	[ -n "$number" ] || continue
	case ",$labels," in
	*,type/epic,*)
		epics=$((epics + 1))
		printf 'EPIC  #%s is open and closes with the phase exit: %s\n' \
			"$number" "$(link "$number")"
		continue
		;;
	esac
	open_tickets=$((open_tickets + 1))
	valid=1
	case ",$labels," in
	*,carry-over/approved,*) ;;
	*)
		finding "#$number is open in $label without carry-over/approved ($(link "$number"))"
		valid=0
		;;
	esac
	if [ "$assignees" -eq 0 ]; then
		finding "#$number has no assignee ($(link "$number"))"
		valid=0
	fi
	if ! approval_comment_exists "$number"; then
		finding "#$number has no matching maintainer approval comment for phase $phase exit ($(link "$number"))"
		valid=0
	fi
	if [ "$valid" -eq 1 ]; then
		approved=$((approved + 1))
		printf '%s #%s %s (%s)\n' '-' "$number" "$title" "$(link "$number")" >>"$tmp/carryovers"
	fi
done <"$tmp/open"

if [ -s "$tmp/carryovers" ]; then
	printf 'Approved carry-overs to record in the phase exit report:\n'
	cat "$tmp/carryovers"
fi

pass_format='PASS: phase %s house is clean for exit (%s open ticket(s), %s approved carry-over(s), '
pass_format="${pass_format}"'%s open partition epic(s) to close with the exit).\n'
fail_format='FAIL: phase %s has %s finding(s) blocking exit; close the tickets or obtain a maintainer-approved '
fail_format="${fail_format}"'carry-over.\n'
if [ "$findings" -eq 0 ]; then
	printf "$pass_format" "$phase" "$open_tickets" "$approved" "$epics"
	exit 0
fi
printf "$fail_format" "$phase" "$findings" >&2
exit 1

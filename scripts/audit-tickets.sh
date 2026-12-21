#!/bin/sh

# Audit ticket and board hygiene against the project's tracking rules.
#
# Usage: scripts/audit-tickets.sh
#
# Read-only. Requires an authenticated gh CLI with project scope. See
# DEVELOPMENT.md for when to run it. Exits 0 when clean, 1 on findings and 2 on
# a usage or permission problem.
#
# Environment:
#   HP_AUDIT_PROJECT_OWNER   project owner (default: repository owner)
#   HP_AUDIT_PROJECT_NUMBER  project number (default: 1)
#   HP_AUDIT_SINCE           pull request cutoff date (default: 2026-12-11)
#   HP_AUDIT_NUMBER_SINCE    ticket-number cutoff date (default: 2026-12-21)
#   HP_AUDIT_PARENT_SINCE    ticket hierarchy cutoff (default: 2026-12-21T13:33:04Z)

set -eu

usage() {
	cat <<'EOF'
usage: scripts/audit-tickets.sh

Checks:
  - every issue is on the project board;
  - in-progress items have an assignee;
  - phase-labelled delivery tickets sit in their phase milestone;
  - each phase milestone from the hierarchy cutoff matches the union of its
    partition epics' children;
  - partition epics have no parent and are not in a milestone;
  - closed tickets have no unresolved unchecked items;
  - pull requests since the cutoff link an issue, unless Dependabot authored
    them with the HPDU prefix;
  - issues created since the ticket-number cutoff are titled HP-<issue number>;
  - human pull requests created since that cutoff are titled HP-<issue number>
    and cite an existing issue;
  - concrete tickets created since the hierarchy cutoff are children of a
    same-phase partition epic.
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

command -v gh >/dev/null 2>&1 || {
	echo "audit-tickets: gh is required" >&2
	exit 2
}
gh auth status >/dev/null 2>&1 || {
	echo "audit-tickets: gh must be authenticated" >&2
	exit 2
}

repo=$(gh repo view --json nameWithOwner -q .nameWithOwner)
project_owner=${HP_AUDIT_PROJECT_OWNER:-${repo%%/*}}
project_number=${HP_AUDIT_PROJECT_NUMBER:-1}
since=${HP_AUDIT_SINCE:-2026-12-11}
number_since=${HP_AUDIT_NUMBER_SINCE:-2026-12-21}
parent_since=${HP_AUDIT_PARENT_SINCE:-2026-12-21T13:33:04Z}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-audit.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM
: >"$tmp/findings"

finding() {
	printf 'FAIL  %s\n' "$1"
	printf '%s\n' "$1" >>"$tmp/findings"
}

link() {
	printf 'https://github.com/%s/issues/%s' "$repo" "$1"
}

printf 'Ticket audit for %s\n' "$repo"
printf 'Project: %s/%s, pull requests since %s, ticket numbers since %s, hierarchy since %s\n\n' \
	"$project_owner" "$project_number" "$since" "$number_since" "$parent_since"

# Issues and project membership.
gh api "repos/$repo/issues?state=all&per_page=100" --paginate \
	--jq '.[] | select(.pull_request == null) | .number' | sort >"$tmp/issues"

if ! gh project item-list "$project_number" --owner "$project_owner" \
	--format json --limit 200 \
	--jq '.items[] | select(.content.type == "Issue")
		| [.content.number, (.status // ""), ((.assignees // []) | join(","))]
		| @tsv' >"$tmp/items" 2>/dev/null; then
	echo "audit-tickets: cannot read the project; gh needs project scope" >&2
	exit 2
fi
cut -f1 "$tmp/items" | sort >"$tmp/board"

while IFS= read -r number; do
	[ -n "$number" ] && finding "#$number is not on the project board ($(link "$number"))"
done <<EOF
$(comm -23 "$tmp/issues" "$tmp/board")
EOF

while IFS="$(printf '\t')" read -r number item_status assignees; do
	[ -n "$number" ] || continue
	if [ "$item_status" = "In Progress" ] && [ -z "$assignees" ]; then
		finding "#$number is In Progress but has no assignee"
	fi
done <"$tmp/items"

# Phase-labelled delivery tickets must sit in their phase milestone.
gh api "repos/$repo/milestones?state=all&per_page=100" \
	--jq '.[] | "\(.number)\t\(.title)"' >"$tmp/milestones"

milestone_for_phase() {
	awk -F '\t' -v prefix="Phase $1 " 'index($2, prefix) == 1 { print $1; exit }' "$tmp/milestones"
}

gh api "repos/$repo/issues?state=all&per_page=100" --paginate \
	--jq '.[] | select(.pull_request == null)
		| select(any(.labels[]; .name | startswith("phase/")))
		| select(any(.labels[]; .name == "type/feature" or .name == "type/test"))
		| [.number, (.milestone.title // ""),
			([.labels[].name | select(startswith("phase/"))] | .[0])]
		| @tsv' >"$tmp/delivery"

delivery_count=$(wc -l <"$tmp/delivery" | tr -d ' ')

while IFS="$(printf '\t')" read -r number milestone phase; do
	[ -n "$number" ] || continue
	index=${phase#phase/}
	case "$milestone" in
	"Phase $index "*) : ;;
	*) finding "#$number ($phase) is not in its phase milestone (found '${milestone:-none}')" ;;
	esac
done <"$tmp/delivery"

# Partition epics are top-level, labelled for a phase, outside milestones, and
# their combined children must match the phase milestone.
gh api "repos/$repo/issues?labels=type/epic&state=all&per_page=100" --paginate \
	--jq '.[] | select(.pull_request == null)
		| [.number, ([.labels[].name | select(startswith("phase/"))] | .[0] // "none"),
			(.milestone.title // "none"), (.parent_issue_url // "none"), .created_at]
		| @tsv' >"$tmp/epics"

epic_count=$(wc -l <"$tmp/epics" | tr -d ' ')

while IFS="$(printf '\t')" read -r epic phase milestone_title parent_url epic_created; do
	[ -n "$epic" ] || continue
	if [ "$phase" = "none" ]; then
		finding "epic #$epic has no phase label ($(link "$epic"))"
	fi
	if [ "$parent_url" != "none" ]; then
		finding "epic #$epic must not have a parent"
	fi
	if [ "$milestone_title" != "none" ]; then
		finding "epic #$epic must not be in a milestone (found '$milestone_title')"
	fi
done <"$tmp/epics"

cut -f2 "$tmp/epics" | grep -v -E '^(none)?$' | sort -u >"$tmp/epic-phases"
while IFS= read -r phase; do
	[ -n "$phase" ] || continue
	index=${phase#phase/}
	milestone=$(milestone_for_phase "$index")
	awk -F '\t' -v p="$phase" '$2 == p {print $1}' "$tmp/epics" >"$tmp/phase-epics"
	if [ -z "$milestone" ]; then
		while IFS= read -r epic; do
			finding "epic #$epic ($phase) has no matching milestone"
		done <"$tmp/phase-epics"
		continue
	fi
	# Phases whose epics all predate the hierarchy cutoff keep their recorded
	# historical hierarchy and are not checked for milestone union parity.
	if ! awk -F '\t' -v p="$phase" -v cutoff="$parent_since" \
		'$2 == p && $5 >= cutoff { found = 1 } END { exit found ? 0 : 1 }' \
		"$tmp/epics"; then
		continue
	fi

	: >"$tmp/children"
	while IFS= read -r epic; do
		gh api "repos/$repo/issues/$epic/sub_issues" --paginate \
			--jq '.[].number' >>"$tmp/children"
	done <"$tmp/phase-epics"
	sort -u "$tmp/children" -o "$tmp/children"
	gh api "repos/$repo/issues?milestone=$milestone&state=all&per_page=100" --paginate \
		--jq '.[] | select(.pull_request == null) | .number' | sort -u >"$tmp/milestone-issues"

	while IFS= read -r number; do
		[ -n "$number" ] && finding "#$number is in the $phase milestone but not under any $phase epic"
	done <<EOF
$(comm -13 "$tmp/children" "$tmp/milestone-issues")
EOF
	while IFS= read -r number; do
		[ -n "$number" ] && finding "#$number is under a $phase epic but not in the $phase milestone"
	done <<EOF
$(comm -23 "$tmp/children" "$tmp/milestone-issues")
EOF
done <"$tmp/epic-phases"

# Closed tickets must not keep unresolved unchecked items.
gh api "repos/$repo/issues?state=all&per_page=100" --paginate \
	--jq '.[] | select(.pull_request == null)
		| select(.state == "closed")
		| select((.body // "") | split("\n")
			| map(select(test("^\\s*- \\[ \\]")) | select(contains("~~") | not))
			| length > 0)
		| select((.body // "") | contains("[!NOTE]") | not)
		| .number' >"$tmp/boxes"

while IFS= read -r number; do
	[ -n "$number" ] && finding "#$number is closed with an unresolved unchecked item"
done <"$tmp/boxes"

# Issues created since the ticket-number cutoff must use their own HP number.
gh api "repos/$repo/issues?state=all&per_page=100" --paginate \
	--jq '.[] | select(.pull_request == null)
		| select(.created_at >= "'"$number_since"'")
		| [.number, .title] | @tsv' >"$tmp/issue-titles"

while IFS="$(printf '\t')" read -r number title; do
	[ -n "$number" ] || continue
	prefix="HP-$number: "
	case "$title" in
	"$prefix"*) : ;;
	*) finding "#$number title must start with '$prefix' (found '$title')" ;;
	esac
done <"$tmp/issue-titles"

# Concrete tickets created since the hierarchy cutoff must be direct children
# of a partition epic with the same phase label and milestone.
gh api "repos/$repo/issues?state=all&per_page=100" --paginate \
	--jq '.[] | select(.pull_request == null)
		| select(.created_at >= "'"$parent_since"'")
		| select(any(.labels[]; .name == "type/epic") | not)
		| [.number, (.parent_issue_url // "none"),
			([.labels[].name | select(startswith("phase/"))] | join(",")
				| if . == "" then "none" else . end),
			(.milestone.title // "none")]
		| @tsv' >"$tmp/concrete"

concrete_count=$(wc -l <"$tmp/concrete" | tr -d ' ')
cut -f1 "$tmp/epics" >"$tmp/epic-numbers"

while IFS="$(printf '\t')" read -r number parent_url child_phases milestone_title; do
	[ -n "$number" ] || continue
	if [ "$parent_url" = "none" ]; then
		finding "#$number must be a direct sub-issue of a phase partition epic"
		continue
	fi
	parent=${parent_url##*/}
	if ! grep -qx "$parent" "$tmp/epic-numbers"; then
		finding "#$number parent #$parent is not a partition epic"
		continue
	fi
	parent_phase=$(awk -F '\t' -v p="$parent" '$1 == p {print $2; exit}' "$tmp/epics")
	if [ -n "$parent_phase" ] && [ "$parent_phase" != "none" ]; then
		if [ "$child_phases" != "$parent_phase" ]; then
			finding "#$number phase labels '$child_phases' must match parent epic #$parent ($parent_phase)"
		fi
		index=${parent_phase#phase/}
		case "$milestone_title" in
		"Phase $index "*) : ;;
		*) finding "#$number must be in its phase milestone (found '${milestone_title:-none}')" ;;
		esac
	fi
done <"$tmp/concrete"

# Pull requests since the cutoff must link an issue. Dependabot-authored
# dependency updates may use the HPDU prefix instead; the prefix does not
# exempt human-authored pull requests.
gh pr list --state all --limit 200 --json number,state,title,body,createdAt,author \
	--jq '.[] | select(.createdAt >= "'"$since"'")
		| select(.state != "CLOSED")
		| select(((.title + " " + (.body // "")) | test("#[0-9]+|HP-[0-9]+")) | not)
		| select(
			(((.author.login // "") | test("^(app/)?dependabot(\\[bot\\])?$"))
				and (.title | startswith("HPDU: "))) | not)
		| "\(.number)\t\(.title)"' >"$tmp/prs"

while IFS="$(printf '\t')" read -r number title; do
	[ -n "$number" ] && finding "PR #$number does not link an issue: $title"
done <"$tmp/prs"

# Human pull requests created since the ticket-number cutoff must use
# HP-<issue number> and cite an existing issue. Historical pull requests and
# Dependabot-authored HPDU updates are exempt.
gh pr list --state all --limit 200 --json number,state,title,createdAt,author \
	--jq '.[] | select(.createdAt >= "'"$number_since"'")
		| select(.state != "CLOSED")
		| select(
			(((.author.login // "") | test("^(app/)?dependabot(\\[bot\\])?$"))
				and (.title | startswith("HPDU: "))) | not)
		| [.number, .title] | @tsv' >"$tmp/pr-titles"

while IFS="$(printf '\t')" read -r number title; do
	[ -n "$number" ] || continue
	case "$title" in
	HP-[0-9]*)
		prefix=${title%%:*}
		digits=${prefix#HP-}
		case "$digits" in
		'' | *[!0-9]*)
			finding "PR #$number title must start with 'HP-<issue number>: ' (found '$title')"
			continue
			;;
		esac
		case "$title" in
		"HP-$digits: "*) : ;;
		*)
			finding "PR #$number title must start with 'HP-<issue number>: ' (found '$title')"
			continue
			;;
		esac
		if ! grep -qx "$digits" "$tmp/issues"; then
			finding "PR #$number cites HP-$digits but issue #$digits does not exist"
		fi
		;;
	*)
		finding "PR #$number title must start with 'HP-<issue number>: ' (found '$title')"
		;;
	esac
done <"$tmp/pr-titles"

findings=$(wc -l <"$tmp/findings" | tr -d ' ')
issues=$(wc -l <"$tmp/issues" | tr -d ' ')

printf '\nChecked %s issues, %s delivery tickets, %s concrete tickets and %s epics.\n' \
	"$issues" "$delivery_count" "$concrete_count" "$epic_count"
if [ "$findings" -eq 0 ]; then
	printf 'PASS: no ticket or board drift found.\n'
	exit 0
fi
printf 'FAIL: %s finding(s).\n' "$findings"
exit 1

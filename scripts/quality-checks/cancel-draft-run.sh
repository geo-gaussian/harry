#!/bin/sh

# Cancel workflow runs for draft pull requests before code-check jobs start.
#
# Usage: scripts/quality-checks/cancel-draft-run.sh
#
# Required environment for draft pull requests:
#   API_URL, REPOSITORY, RUN_ID, GITHUB_TOKEN
# Optional:
#   CANCEL_DRAFT_WAIT_SECONDS (default 60)

set -eu

usage() {
	cat >&2 <<'EOF'
usage: scripts/quality-checks/cancel-draft-run.sh

Exits successfully for non-pull-request events and non-draft pull requests.
Draft pull requests cancel their own workflow run and wait for shutdown so
downstream code-check jobs cannot start.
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

if [ "${EVENT_NAME:-}" != "pull_request" ]; then
	printf 'draft-check: not a pull request; continuing.\n'
	exit 0
fi
if [ "${PR_DRAFT:-}" != "true" ]; then
	printf 'draft-check: pull request is not a draft; continuing.\n'
	exit 0
fi

: "${API_URL:?draft-check requires API_URL}"
: "${REPOSITORY:?draft-check requires REPOSITORY}"
: "${RUN_ID:?draft-check requires RUN_ID}"
: "${GITHUB_TOKEN:?draft-check requires GITHUB_TOKEN}"

wait_seconds=${CANCEL_DRAFT_WAIT_SECONDS:-60}
case "$wait_seconds" in
'' | *[!0-9]*)
	printf 'draft-check: CANCEL_DRAFT_WAIT_SECONDS %s must be a non-negative integer\n' \
		"$wait_seconds" >&2
	exit 2
	;;
esac

response=$(mktemp "${TMPDIR:-/tmp}/cancel-draft-run.XXXXXX") || {
	printf 'draft-check: creating a temporary response file failed\n' >&2
	exit 1
}
trap 'rm -f "$response"' 0
trap 'rm -f "$response"; exit 1' 1 2 15

cancel_url="${API_URL%/}/repos/${REPOSITORY}/actions/runs/${RUN_ID}/cancel"
status=$(curl -sS -o "$response" -w '%{http_code}' -X POST \
	-H 'Accept: application/json' \
	-H "Authorization: Bearer ${GITHUB_TOKEN}" \
	"$cancel_url") || {
	printf 'draft-check: requesting cancellation of run %s failed\n' "$RUN_ID" >&2
	exit 1
}

case "$status" in
200 | 202 | 204)
	printf 'draft-check: cancelled draft pull request run %s; waiting for shutdown.\n' \
		"$RUN_ID"
	;;
409)
	printf 'draft-check: run %s is already cancelling or finished (HTTP %s).\n' \
		"$RUN_ID" "$status"
	;;
*)
	cat "$response" >&2
	printf '\ndraft-check: cancelling run %s returned HTTP %s\n' "$RUN_ID" "$status" >&2
	exit 1
	;;
esac

if [ "$wait_seconds" -gt 0 ]; then
	sleep "$wait_seconds"
fi
printf 'draft-check: run %s stayed active after cancellation\n' "$RUN_ID" >&2
exit 1

#!/bin/sh

# Restrict pull-request CI to the current bottom layer of a native stack.
#
# Usage: scripts/quality-checks/stack-gate.sh
#
# Reads GitHub native stack metadata for the pull request. The lowest-position
# entry whose pull request is still open is the current bottom layer; that
# layer writes proceed=true, while upper layers write proceed=false and cancel
# their own workflow run. Non-pull-request events, standalone pull requests and
# providers without native stack metadata proceed.

set -eu

usage() {
	cat >&2 <<'EOF'
usage: scripts/quality-checks/stack-gate.sh

Required environment:
  GITHUB_OUTPUT, EVENT_NAME and PULL_REQUEST_STATE_PROVIDER (github or forgejo).

For GitHub pull requests:
  API_URL, REPOSITORY, PULL_REQUEST_NUMBER and GITHUB_TOKEN. Upper layers also
  require GITHUB_RUN_ID so they can cancel the current run.

Writes proceed=true for the current bottom open stack layer, standalone
requests and non-pull-request events; writes proceed=false and cancels the run
for upper stack layers.
EOF
}

fail() {
	printf 'stack-gate: %s\n' "$1" >&2
	exit "${2:-1}"
}

require_value() {
	if [ -z "${2:-}" ]; then
		usage
		printf '\nstack-gate: %s is required\n' "$1" >&2
		exit 2
	fi
}

write_proceed() {
	printf 'proceed=%s\n' "$1" >>"$GITHUB_OUTPUT"
}

proceed() {
	write_proceed true
	printf 'stack-gate: %s\n' "$1"
	exit 0
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
"")
	;;
*)
	usage
	exit 2
	;;
esac

require_value GITHUB_OUTPUT "${GITHUB_OUTPUT:-}"
case "${EVENT_NAME:-}" in
"")
	usage
	printf '\nstack-gate: EVENT_NAME is required\n' >&2
	exit 2
	;;
pull_request) ;;
*)
	proceed "not a pull request; proceeding."
	;;
esac

case "${PULL_REQUEST_STATE_PROVIDER:-}" in
github | forgejo) ;;
"")
	usage
	printf '\nstack-gate: PULL_REQUEST_STATE_PROVIDER is required\n' >&2
	exit 2
	;;
*)
	fail "unsupported PULL_REQUEST_STATE_PROVIDER" 2
	;;
esac
if [ "$PULL_REQUEST_STATE_PROVIDER" != "github" ]; then
	proceed "provider has no native stack metadata; proceeding."
fi

for name in API_URL REPOSITORY PULL_REQUEST_NUMBER GITHUB_TOKEN; do
	eval "value=\${$name:-}"
	require_value "$name" "$value"
done
case "$PULL_REQUEST_NUMBER" in
*[!0-9]*)
	fail "PULL_REQUEST_NUMBER must be numeric" 2
	;;
esac
owner=${REPOSITORY%%/*}
repo=${REPOSITORY#*/}
if [ -z "$owner" ] || [ -z "$repo" ] || [ "$owner" = "$repo" ]; then
	fail "REPOSITORY must be owner/name" 2
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-stack-gate.XXXXXX") || {
	fail "creating a temporary directory failed"
}
trap 'rm -rf "$tmp"' EXIT INT TERM
response="$tmp/response"
cancel_response="$tmp/cancel-response"

query='query($owner: String!, $repo: String!, $number: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      stackEntry { position }
      stack {
        entries(first: 100) {
          nodes { position pullRequest { state } }
        }
      }
    }
  }
}'
payload=$(jq -n --arg query "$query" --arg owner "$owner" --arg repo "$repo" \
	--argjson number "$PULL_REQUEST_NUMBER" \
	'{query: $query, variables: {owner: $owner, repo: $repo, number: $number}}')

graphql_url="${API_URL%/}/graphql"
status=$(curl -sS -o "$response" -w '%{http_code}' -X POST \
	-H 'Accept: application/json' \
	-H 'Content-Type: application/json' \
	-H "Authorization: Bearer ${GITHUB_TOKEN}" \
	-d "$payload" "$graphql_url") || {
	fail "reading native stack metadata failed"
}
if [ "$status" != "200" ]; then
	cat "$response" >&2
	fail "reading native stack metadata returned HTTP $status"
fi
decision=$(jq -r '
  if ((.errors // []) | length) > 0 then "error"
  elif (.data.repository.pullRequest == null) then "error"
  elif (.data.repository.pullRequest.stack == null) then "none"
  else
    (.data.repository.pullRequest.stackEntry.position // 0) as $current
    | ([.data.repository.pullRequest.stack.entries.nodes[]?
        | select(.pullRequest != null and .pullRequest.state == "OPEN")
        | .position] | min // 0) as $bottom
    | if $current == 0 or $bottom == 0 then "none"
      elif $current == $bottom then "bottom:\($bottom)"
      else "upper:\($current):\($bottom)"
      end
  end' "$response") || {
	cat "$response" >&2
	fail "decoding native stack metadata failed"
}

case "$decision" in
none | bottom:*)
	proceed "pull request #${PULL_REQUEST_NUMBER} is not above another open stack layer; proceeding."
	;;
upper:*)
	write_proceed false
	positions=${decision#upper:}
	current=${positions%%:*}
	bottom=${positions##*:}
	require_value GITHUB_RUN_ID "${GITHUB_RUN_ID:-}"
	case "$GITHUB_RUN_ID" in
	*[!0-9]*)
		fail "GITHUB_RUN_ID must be numeric" 2
		;;
	esac
	printf 'stack-gate: pull request #%s is stack layer %s above open bottom layer %s; cancelling run %s.\n' \
		"$PULL_REQUEST_NUMBER" "$current" "$bottom" "$GITHUB_RUN_ID"
	cancel_url="${API_URL%/}/repos/${REPOSITORY}/actions/runs/${GITHUB_RUN_ID}/cancel"
	cancel_status=$(curl -sS -o "$cancel_response" -w '%{http_code}' -X POST \
		-H 'Accept: application/vnd.github+json' \
		-H 'X-GitHub-Api-Version: 2022-11-28' \
		-H "Authorization: Bearer ${GITHUB_TOKEN}" \
		"$cancel_url") || {
		fail "cancelling upper-layer run ${GITHUB_RUN_ID} failed"
	}
	case "$cancel_status" in
	200 | 202)
		printf 'stack-gate: requested cancellation of run %s.\n' "$GITHUB_RUN_ID"
		exit 0
		;;
	*)
		cat "$cancel_response" >&2
		fail "cancelling upper-layer run ${GITHUB_RUN_ID} returned HTTP $cancel_status"
		;;
	esac
	;;
*)
	cat "$response" >&2
	fail "native stack metadata returned an unexpected decision: $decision"
	;;
esac

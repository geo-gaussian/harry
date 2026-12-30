#!/bin/sh

# Synchronise pull request draft state after every CI job finishes.
#
# Usage: scripts/quality-checks/sync-pull-request-state.sh
#
# Marks a draft pull request ready after all required jobs succeed, and returns
# a ready pull request to draft after any required job fails. It skips
# non-pull-request events, cancelled runs, non-main targets, Dependabot pull
# requests and fork pull requests.

set -eu

usage() {
	cat >&2 <<'EOF'
usage: scripts/quality-checks/sync-pull-request-state.sh

Required environment:
  EVENT_NAME, PR_STATE_PROVIDER (github or forgejo), API_URL, REPOSITORY,
  PR_NUMBER, PR_AUTHOR, PR_HEAD_REPO, TARGET_BRANCH, GITHUB_TOKEN and the
  RESULT_LINT, RESULT_TEST, RESULT_E2E, RESULT_BUILD_AMD64 and
  RESULT_BUILD_ARM64 job results.

Promotes draft pull requests to ready when all results are success or skipped,
and converts ready pull requests to draft on failure. Cancelled results,
non-main targets, Dependabot pull requests and fork pull requests are skipped.
EOF
}

fail() {
	printf 'pull-request-state: %s\n' "$1" >&2
	exit "${2:-1}"
}

require_value() {
	if [ -z "${2:-}" ]; then
		usage
		printf '\npull-request-state: %s is required\n' "$1" >&2
		exit 2
	fi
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

case "${EVENT_NAME:-}" in
"")
	usage
	exit 2
	;;
pull_request) ;;
*)
	printf 'pull-request-state: not a pull request; skipping.\n'
	exit 0
	;;
esac

for name in PR_STATE_PROVIDER API_URL REPOSITORY PR_NUMBER PR_AUTHOR \
	PR_HEAD_REPO TARGET_BRANCH GITHUB_TOKEN RESULT_LINT RESULT_TEST \
	RESULT_E2E RESULT_BUILD_AMD64 RESULT_BUILD_ARM64; do
	eval "value=\${$name:-}"
	require_value "$name" "$value"
done

case "$PR_NUMBER" in
*[!0-9]*)
	fail "PR_NUMBER must be numeric" 2
	;;
esac
case "$PR_STATE_PROVIDER" in
github | forgejo) ;;
*)
	fail "unsupported PR_STATE_PROVIDER" 2
	;;
esac
if [ "$TARGET_BRANCH" != "main" ]; then
	printf 'pull-request-state: target branch is not main; skipping.\n'
	exit 0
fi
if [ "$PR_HEAD_REPO" != "$REPOSITORY" ]; then
	printf 'pull-request-state: fork pull request; skipping.\n'
	exit 0
fi
case "$PR_AUTHOR" in
dependabot | 'dependabot[bot]' | app/dependabot)
	printf 'pull-request-state: Dependabot pull request; skipping.\n'
	exit 0
	;;
esac

outcome=success
for result in "$RESULT_LINT" "$RESULT_TEST" "$RESULT_E2E" \
	"$RESULT_BUILD_AMD64" "$RESULT_BUILD_ARM64"; do
	case "$result" in
	success | skipped) ;;
	failure) outcome=failure ;;
	cancelled)
		printf 'pull-request-state: run cancelled; skipping.\n'
		exit 0
		;;
	*)
		fail "invalid job result: $result" 2
		;;
	esac
done

tmp=$(mktemp -d "${TMPDIR:-/tmp}/hp-pr-state.XXXXXX") || {
	fail "creating a temporary directory failed"
}
trap 'rm -rf "$tmp"' EXIT INT TERM
response="$tmp/response"

pr_url="${API_URL%/}/repos/${REPOSITORY}/pulls/${PR_NUMBER}"
status=$(curl -sS -o "$response" -w '%{http_code}' -X GET \
	-H 'Accept: application/json' \
	-H "Authorization: Bearer ${GITHUB_TOKEN}" \
	"$pr_url") || {
	fail "reading pull request ${PR_NUMBER} failed"
}
if [ "$status" != "200" ]; then
	cat "$response" >&2
	printf '\npull-request-state: reading pull request returned HTTP %s\n' "$status" >&2
	exit 1
fi
draft=$(sed -E -n 's/^[[:space:]]*"draft"[[:space:]]*:[[:space:]]*(true|false).*/\1/p' \
	"$response" | head -n 1)
case "$draft" in
true | false) ;;
*)
	cat "$response" >&2
	printf '\npull-request-state: pull request response has no draft state\n' >&2
	exit 1
	;;
esac

if [ "$outcome" = "success" ]; then
	if [ "$draft" = "false" ]; then
		printf 'pull-request-state: pull request is already ready for review.\n'
		exit 0
	fi
	target_draft=false
	action="marked pull request ready for review"
else
	if [ "$draft" = "true" ]; then
		printf 'pull-request-state: pull request is already a draft.\n'
		exit 0
	fi
	target_draft=true
	action="converted pull request to draft"
fi

if [ "$PR_STATE_PROVIDER" = "github" ]; then
	node_id=$(sed -E -n 's/^[[:space:]]*"node_id"[[:space:]]*:[[:space:]]*"([^"]*)".*/\1/p' \
		"$response" | head -n 1)
	if [ -z "$node_id" ]; then
		fail "pull request response has no node_id"
	fi
	if [ "$target_draft" = "false" ]; then
		mutation='mutation($id:ID!){markPullRequestReadyForReview(input:{pullRequestId:$id}){pullRequest{isDraft}}}'
	else
		mutation='mutation($id:ID!){convertPullRequestToDraft(input:{pullRequestId:$id}){pullRequest{isDraft}}}'
	fi
	payload=$(printf '{"query":"%s","variables":{"id":"%s"}}' "$mutation" "$node_id")
	status=$(curl -sS -o "$response" -w '%{http_code}' -X POST \
		-H 'Accept: application/json' \
		-H 'Content-Type: application/json' \
		-H "Authorization: Bearer ${GITHUB_TOKEN}" \
		-d "$payload" "${API_URL%/}/graphql") || {
		fail "updating pull request ${PR_NUMBER} failed"
	}
	if [ "$status" != "200" ]; then
		cat "$response" >&2
		printf '\npull-request-state: updating pull request returned HTTP %s\n' "$status" >&2
		exit 1
	fi
	if ! grep -Eq "\"isDraft\"[[:space:]]*:[[:space:]]*${target_draft}" "$response"; then
		cat "$response" >&2
		printf '\npull-request-state: pull request state did not change\n' >&2
		exit 1
	fi
else
	payload=$(printf '{"draft":%s}' "$target_draft")
	status=$(curl -sS -o "$response" -w '%{http_code}' -X PATCH \
		-H 'Accept: application/json' \
		-H 'Content-Type: application/json' \
		-H "Authorization: Bearer ${GITHUB_TOKEN}" \
		-d "$payload" "$pr_url") || {
		fail "updating pull request ${PR_NUMBER} failed"
	}
	if [ "$status" != "200" ]; then
		cat "$response" >&2
		printf '\npull-request-state: updating pull request returned HTTP %s\n' "$status" >&2
		exit 1
	fi
	if ! grep -Eq "\"draft\"[[:space:]]*:[[:space:]]*${target_draft}" "$response"; then
		cat "$response" >&2
		printf '\npull-request-state: pull request state did not change\n' >&2
		exit 1
	fi
fi
printf 'pull-request-state: %s.\n' "$action"

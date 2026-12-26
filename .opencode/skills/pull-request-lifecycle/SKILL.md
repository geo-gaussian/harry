---
name: pull-request-lifecycle
description: Follow the harry pull-request lifecycle for ticket preparation, local verification, draft pull requests, CI checks, review feedback, stacked layers, promotion and post-merge tracking.
license: BSD-3-Clause
compatibility: Requires a harry repository checkout with Git, GitHub CLI access to the repository and the repository verification tools.
---

# 🔄 harry Pull-Request Lifecycle

Use this skill for every pull request in this repository. Read
[AGENTS.md](../../../AGENTS.md), [CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md) and
[.github/pull_request_template.md](../../../.github/pull_request_template.md)
first; they remain the canonical rules.

## 🎫 Ticket and Branch Readiness

1. Work only from a concrete issue; create one first if it does not exist.
   Use the `HP-<NNN>` title prefix, phase label, phase milestone, parent
   partition epic, board item, assignee, `Spec task`, `Requirements` and
   `Depends on` fields.
2. Assign the issue to `@me` and set its project status to `In Progress`
   before creating the branch.
3. Update `main` from `origin/main` and create the branch as
   `hp-<issue>/<short-slug>`.
4. Read the relevant specification, contract, architecture and surrounding
   implementation before editing.

## 🛠️ Implement and Verify Locally

1. Keep the change scoped to the ticket and preserve unrelated work.
2. Keep functional Go files and `scripts/*.sh` at or below 400 lines and
   `*_test.go` files at or below 800 lines.
3. Keep each pull request within 20 changed files and 800 added lines,
   excluding fixtures under `testdata/`. Split or stack larger work; do not
   get an after-the-fact exception.
4. Add focused tests for new behaviour and failure cases. Functional changes
   must keep every included package at 100% statement coverage.
5. Put project-owned programs and scripts in standalone files under
   `scripts/`; keep Makefile and workflow commands single-line.
6. Update affected documentation and work through the documentation audit
   checklist in `DEVELOPMENT.md`.
7. Run the relevant checks before opening or promoting the pull request:
   `make check-pr-size`, formatting, spelling, documentation links, YAML
   extensions, file lengths, inline programs, Docker compatibility, vet,
   tests, coverage gate and platform cross-builds as applicable.

## 📝 Draft Pull Requests

1. Push the branch and open a **draft** pull request.
2. Use the template:
   - Title: `HP-<NNN>: <gerund phrase>`
   - Required `Task:` and `Requirements:` lines.
   - `Refs #<issue>` or `Part of #<issue>` for intermediate work; use
     `Closes #<issue>` only when the merge completes the whole ticket.
   - Keep the Summary short (one paragraph or at most three bullets within
     600 characters).
   - Use high-level Testing tick boxes and do not manually wrap prose.
3. Title/body validation happens in the full Lint run; verify the template
   and checkboxes locally before marking ready.
4. Current CI behaviour:
   - Every pull-request event triggers the single quality-assurance workflow.
   - A leading `draft-check` job cancels draft pull-request runs through the
     Actions cancel API before downstream code jobs start.
   - Draft PR events therefore consume only the short `draft-check` runner and
     produce cancelled check contexts, which dismiss older check results.
   - Draft PR description validation is deferred until the PR becomes ready
     or synchronizes while non-draft.
   - Pull-request concurrency uses `ci-<pull-request-number>` with
     `cancel-in-progress: true`; the latest run supersedes older runs.
   - Non-PR pushes use their ref group without cancellation, so `main` pushes
     queue sequentially within GitHub's concurrency limits.
   - Non-draft events run the complete pipeline: Lint, Test, E2E on FreeBSD
     `14.5` `amd64`, and static Build checks for FreeBSD `amd64` and `arm64`.
   - Pull-request size checks use the direct `base.sha` and `head.sha`, so
     each stacked layer is measured against its parent rather than `main`.

## ✅ Promote to Ready

Before marking ready:

1. Recheck the ticket scope and ensure all requested changes are complete.
2. Run local verification for the current head commit.
3. Audit documentation for relevance, currency and consistency.
4. Tick every Testing check box truthfully.
5. For the final PR completing a ticket, tick the matching task in
   `specs/.../tasks.md` and the ticket Definition of Done checkboxes; leave
   the ticket open and `In Progress` until merge.
6. Mark the pull request ready and read back the remote state.

Marking ready triggers the full pipeline. Avoid editing the ready PR body or
branch unnecessarily: every event starts a full run, and the latest completed
non-draft run must own complete passing checks. Wait until `git`/`gh` reports
the PR mergeable and `mergeStateStatus: CLEAN` with all required checks
passing. Never merge, squash, rebase or push to `main`; stop at ready for the
maintainer.

## 🔁 Review Feedback and Changes

1. Determine whether the feedback is in scope for the ticket, a clarification,
   or new scope needing a follow-up ticket.
2. If the PR is ready and needs edits, convert it back to draft before
   editing (`gh pr ready --undo`). This triggers `converted_to_draft` and the
   draft cancellation path, dismissing stale check contexts.
3. Check out and sync the PR branch; reproduce the issue and add or update
   focused tests where needed.
4. Implement the smallest change that addresses the feedback, preserve
   unrelated work and re-run local checks including PR size.
5. Commit with an `HP-<NNN>: <gerund>` subject, push, and reply concisely to
   each review comment.
6. If the PR body changed, update it before readiness. Re-audit documentation,
   tick Testing boxes truthfully again, and mark ready; wait for the new full
   run to pass and read back the state.
7. If feedback arrives after merge, do not reopen or rewrite merged history:
   create a follow-up ticket and branch from updated `main`.

## 🧱 Stacked Pull Requests

1. When a ticket needs more than one pull request, plan the layers and create a
   **GitHub native stack** before opening the pull requests. Do not create
   disconnected branch-to-branch pull requests without a native stack.
2. Use `gh stack init` for a new stack, `gh stack add` for subsequent layers,
   or `gh stack link` for existing pull requests, then `gh stack submit` so
   GitHub records the stack and sets the parent branch targets. Create each
   layer from the branch below it; title and body stay tied to the same
   ticket/task with `Refs #<issue>` until the final layer uses `Closes #<issue>`.
3. Verify the stack with `gh stack view` before marking any layer ready. If
   `gh stack` is unavailable or a native stack cannot be created or linked, stop
   and report the blocker rather than silently falling back to ad hoc stacked
   pull requests.
4. Keep the bottom pull request targeting `main`; upper layers target their
   previous layer branch until the stack view/merge process retargets them. Use
   `gh stack sync` after each merge so the remaining layers are rebuilt on the
   merged parent and confirm each layer's diff contains only that layer.
5. Promote only the bottom ready layer at a time after its complete CI run
   passes; keep upper layers draft until they become the bottom layer.
6. Update `tasks.md` and ticket Definition of Done only in the final PR;
   record new leftover scope as a follow-up ticket.

## 🧹 After Merge

1. Verify the final PR closed the ticket and that the project item moved to
   `Done`; keep partially complete tickets open with follow-up work.
2. Update local `main` and clean up merged branches.
3. Leave evidence in the issue or PR comments using ticket/commit references;
   do not link workflow runs, jobs or expiring artefacts.
4. Start the next ticket from fresh `main` and repeat this lifecycle.

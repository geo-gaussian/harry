---
name: sdd-template-pull-request-lifecycle
description: Use when preparing a ticket branch, opening or promoting a pull request, responding to review feedback, managing stacked layers or verifying post-merge completion in a repository using this workflow.
license: BSD-3-Clause
compatibility: Requires a repository checkout with the repository's documented Git, ticketing and pull-request tooling; some steps need an authenticated GitHub CLI or continuous-integration access when the repository uses them.
metadata:
  module: sdd-template
  module-version: unreleased
  source: skills/pull-request-lifecycle/SKILL.md
---

# 🔄 Pull-Request Lifecycle

Use this skill for every pull request in a repository using this workflow.
Read `AGENTS.md`,
`CONTRIBUTING.md`,
`DEVELOPMENT.md` and the repository pull-request
template, normally `.github/pull_request_template.md`, first; they remain
canonical.

## 🎫 Ticket and Branch Readiness

1. Work only from a concrete issue; create one first if it does not exist.
   Cross-repository work may use the owning repository's issue and a qualified
   ticket reference in the pull request description. Follow the repository's
   ticket identifier grammar from `project.yaml`, issue title wording, labels,
   milestone, parent or partition hierarchy, board item, assignee and required
   task, requirement or dependency fields documented in `CONTRIBUTING.md` and
   `AGENTS.md`.
2. Assign the issue to `@me` and set its board status to `In Progress` before
   creating the branch when the repository uses a project board.
3. Update the default branch from its remote and create the ticket branch
   using the repository's documented naming convention, normally containing
   the ticket identifier and a short slug. If the convention is missing, use
   `<ticket-key>-<issue>/<short-slug>` where `<ticket-key>` is lowercased and
   ask the maintainer if that is not the expected form.
4. Read the relevant specification, contract, architecture and surrounding
   implementation before editing.

## 🛠️ Implement and Verify Locally

1. Keep the change scoped to the ticket and preserve unrelated work.
2. Respect the repository's documented file-length, pull-request size, style
   and architecture limits; split the work before opening a pull request if
   it would exceed them. Do not seek an after-the-fact exception.
3. Add focused tests for new or changed behaviour and relevant failure cases.
   Meet the repository's coverage and verification requirements.
4. Keep project-owned programs and scripts in standalone files; do not embed
   multi-line commands, programs or fixtures in build files, workflows,
   source or test strings beyond the documented exceptions. Follow documented
   fixture, generator and managed-asset rules.
5. Update affected documentation and complete the documentation audit in
   `DEVELOPMENT.md`.
6. Run the relevant checks documented in `DEVELOPMENT.md` and
   `CONTRIBUTING.md` before opening or promoting the pull request, including
   formatting, spelling, documentation links, YAML extensions, file lengths,
   inline programs, compatibility, vet or type-checking, tests, coverage,
   cross-builds and pull-request size as applicable. Report what could not be
   run.

## 📝 Draft Pull Requests

1. Push the branch and open a **draft** pull request unless the repository
   explicitly permits a ready pull request without review (for example an
   automated dependency update).
2. Use the repository template:
   - Title formatted according to `CONTRIBUTING.md`, normally with a ticket
     identifier and a gerund phrase. A cross-repository ticket identifier is
     allowed for cross-repository work.
   - Required task and requirement fields, or their documented equivalents.
   - Put the primary ticket reference in `## 🔗 References` using `Closes`,
     `Fixes`, `Resolves`, `Refs`, `References` or `Part of`; use `Closes` only
     when the merge completes the whole ticket. Use a qualified reference such
     as `owner/repo#N`, an issue or pull-request URL, or the matching
     `<KEY>-<NNN>` identifier for another repository.
   - Keep the summary brief within the documented limit, normally one short
     paragraph or at most three bullets.
   - Make every testing item a tick box and keep items high-level; do not
     enumerate every command.
   - Include `## 🖼️ Captured evidence` with screenshots, rendered images,
     videos, logs, artefact links or other useful evidence, or replace it with
     `Captured evidence: none (<reason>)`.
   - `## 📋 Impact and Documentation` is optional but recommended and must not
     be empty when present. Use `## 🔗 References` for related tickets, pull
     requests, discussions and documentation links.
   - Do not manually wrap issue, pull-request or review prose to a fixed
     width; use itemised reference lists when the repository requires them.
3. Follow the repository's pull-request description validation and continuous
   integration rules for draft pull requests, including the shared
   organisation quality gate. Verify the template, tick all Testing boxes and
   audit documentation locally before opening or updating the pull request.
4. Respect the documented workflow, required checks, concurrency and
   draft-stage behaviour; do not bypass, disable or route around checks.
   Draft pull requests targeting `main` run the full pipeline when they are the
   current bottom open stack layer; GitHub upper-layer runs cancel themselves.
   The final cancellation-safe state-sync job marks a draft ready after every
   required job passes and converts a ready pull request back to draft after a
   failure. Complete required checks still must pass before merge.

## ✅ Promote to Ready

Before marking ready:

1. Recheck the ticket scope and ensure all requested changes are complete.
2. Run local verification for the current head commit.
3. Audit documentation for relevance, currency and consistency.
4. Tick every testing check box truthfully.
5. For the final pull request completing a ticket, tick the matching task in
   the owning tasks list and the ticket definition-of-done check boxes when
   the repository requires them; leave the ticket open and `In Progress`
   until merge.
6. Push the final commit and read back the remote state; the workflow marks the
   draft ready after all required jobs pass. If the workflow is unavailable or
   skipped, mark it ready only after local verification and record why.

The workflow runs on draft pull requests targeting `main`, and its final
state-sync job marks the pull request ready on success or returns it to draft
on failure. Avoid editing the pull request body or branch unnecessarily
because each event can start another run. Wait until the repository reports the
pull request mergeable and `CLEAN` with all required checks passing. Never
merge, squash,
rebase or push to the default branch unless the repository explicitly
authorises that action; stop at ready for maintainer review and merge.

## 🔁 Review Feedback and Changes

1. Determine whether the feedback is in scope for the ticket, a clarification,
   or new scope needing a follow-up ticket.
2. If the pull request is ready and needs edits, convert it back to draft
   before editing when the repository requires that workflow, so stale check
   results do not remain authoritative. The next successful check run
   automatically marks it ready again.
3. Check out and sync the pull-request branch; reproduce the issue and add or
   update focused tests where needed.
4. Implement the smallest change that addresses the feedback, preserve
   unrelated work and re-run local checks including pull-request size.
5. Commit with the repository's ticket prefix and gerund subject, push, and
   reply concisely to each review comment.
6. If the description changed, update it before pushing. Re-audit
   documentation, tick testing boxes truthfully again, push and wait for the
   new full run to pass and the state-sync job to mark it ready; read back the
   state.
7. If feedback arrives after merge, do not reopen or rewrite merged history:
   create a follow-up ticket and branch from the updated default branch.

## 🧱 Stacked Pull Requests

1. When a ticket needs more than one pull request, plan the layers and use the
   repository's documented native stack mechanism before opening the pull
   requests. Do not create disconnected branch-to-branch pull requests without
   the required native stack. Keep each native stack vertical, targeting at
   most three pull requests and never exceeding four. If the work needs a
   fifth layer, stop and split the remaining scope into a new task and ticket
   before opening or promoting another layer; do not create horizontal
   client, backend or handler chains to stay under the line limit.
2. Create each layer from the branch below it and target the previous layer
   branch unless the documented stack process assigns targets. Keep title and
   body tied to the same ticket and task, with `Refs #<issue>` until the final
   layer uses `Closes #<issue>`.
3. Verify the native stack with its documented view or inspection command
   before marking any layer ready. If the required stack tooling is
   unavailable or a native stack cannot be created or linked, stop and report
   the blocker rather than falling back to ad hoc stacked pull requests.
4. Keep the bottom pull request targeting the default branch; upper layers
   target their previous layer branch until the stack view or merge process
   retargets them. After a layer merges, fetch and sync the next branch to its
   rebased parent, verify its base ref and confirm the diff contains only that
   layer.
5. Promote only the bottom ready layer at a time after its complete required
   checks pass; keep upper layers draft until they become the bottom layer.
   Pull-request CI runs only for the current bottom open layer; upper-layer runs
   cancel themselves until a lower layer merges and retargets them.
6. Update the owning tasks list and ticket definition of done only in the
   final pull request; record new leftover scope as a follow-up ticket.

## 🧹 After Merge

1. Verify the final pull request closed the ticket and that the project item
   moved to `Done` when the repository uses that board status.
2. Update the local default branch and clean up merged branches.
3. Leave durable evidence in the issue or pull request comments using ticket,
   commit, tag or release references; do not link workflow runs, jobs or
   expiring artefacts.
4. Start the next ticket from a fresh default branch and repeat this
   lifecycle.

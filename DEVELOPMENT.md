# 🛠️ Development Guide

## 🧰 Setup

Install Git, Make, and Go 1.27.4, as specified by `go.mod`. Build from
the repository root with `make build`. This writes `bin/harry-potter`, which is
ignored by Git.

For spelling checks, install Node.js 24 or later and pnpm 12.21.0, then run
`pnpm install --frozen-lockfile`. Dependency install scripts are disabled in
the repository configuration; do not override that protection.

Spec Kit's bundled scripts use Bash; Python 3 is needed for some template
composition and feature-name operations. The repository includes the Copilot
skills and Spec Kit assets. Node.js and pnpm are not required for the Go
build itself. The Specify CLI is useful for managing the integration and
running its workflow, but is not required for the checks.

## ✅ Checks

| Command | Purpose |
| --- | --- |
| `make check-spelling` | Check project-authored files for British English spelling. |
| `make check-fmt` | Check Go formatting without modifying files. |
| `make check-yaml-ext` | Reject project-authored YAML files that use `.yml`. |
| `make check-docs` | Check relative Markdown links in project-authored files. |
| `make check-docker-compat` | Verify the README Docker compatibility badge and licence badge match their sources. |
| `make check-file-length` | Enforce source, script and test file line limits with an existing-file baseline. |
| `make check-windows` | Cross-build the Go code and tests for Windows without a Windows runner. |
| `make vet` | Run `go vet ./...`. |
| `make test` | Run Go tests with the race detector. |
| `make coverage` | Run race-enabled tests and write `coverage.out`. |
| `make coverage-gate` | Run the tests and fail when any included package is below 100% statement coverage. |
| `make coverage-report` | Run the tests, print the function-level report and enforce the gate. |
| `make audit-tickets` | Audit issue and board hygiene; needs `gh` authentication and is not a CI gate. |
| `make build` | Build the binary for the current host. |

Project-owned shell programs live in standalone files, normally under
`scripts/`, and the Makefile and CI call them by path. Do not add multi-line
shell to Make recipes or workflow `run:` blocks. The current helpers are
`scripts/build.sh`, `scripts/install.sh`, `scripts/uninstall.sh`,
`scripts/check-fmt.sh`, `scripts/check-yaml-ext.sh`,
`scripts/check-docs.sh`, `scripts/check-docker-compat.sh`,
`scripts/check-file-length.sh`, `scripts/check-windows.sh` and
`scripts/coverage-gate.sh`. The isolated FreeBSD environment is managed by
`scripts/test-env.sh`, verified by `scripts/check-test-host.sh`, scripted on
bhyve by `scripts/bhyve-test-env.sh` and exercised end to end on the test host
by `scripts/phase-exit.sh`, described below.

`make check-file-length` keeps reviewable file sizes: functional Go files
and project-owned `scripts/*.sh` programs are limited to 400 lines, and
`*_test.go` files, including E2E tests, to 800 lines. Managed Spec Kit
assets, `node_modules`, generated files and fixtures are excluded. Existing
over-limit files are recorded in `scripts/file-length-baseline.txt`; they
may not grow, new over-limit files fail and stale entries must be removed.
Do not extend the baseline for new code; split by responsibility instead.

Use the smallest relevant checks during development and run the applicable
checks before submitting changes. Race-enabled checks require a supported Go
platform and C toolchain. GitHub CI runs spelling, formatting, YAML extension,
documentation link, Docker compatibility, file-length, Windows cross-build, vet
and coverage checks, FreeBSD
cross-builds on Ubuntu, and a FreeBSD 14.5 E2E job on every pull request; the
Forgejo workflow runs analogous jobs on its configured runner. The E2E job runs
the FreeBSD-only harness in `e2e/` through `scripts/e2e.sh`; the harness creates
the file-backed test pool and test anchor through `scripts/test-env.sh`,
exercises real ZFS and jail operations, and runs the documented Phase 1
quickstart through the built CLI. Test privileged or destructive behaviour only
in an isolated FreeBSD environment, and report any platform coverage not
performed.

### 🧑‍💻 Development Hosts

The runtime target is FreeBSD `14.5-RELEASE` on `amd64` or `arm64` only.
Development can happen on any OS with Go 1.27.4, Git and a POSIX shell:

- Linux, FreeBSD and other Unix-like hosts: run the checks directly.
- Windows: use WSL2 for `make`, `scripts/*.sh` and spelling; native Windows is
  for `go build` and `go test`. WSL2 is the prerequisite for the POSIX tooling.
- Run `go test ./...` locally on the host you use before opening a pull request.
  CI runs Linux and FreeBSD only; it is not a desktop test runner.
- FreeBSD-specific behaviour is verified only in the FreeBSD E2E environment.
- Unix-only tests for file modes, symlinks and POSIX shell execution skip on
  Windows; they run on Unix-like hosts.
- Describe the development host generically; never name an operating system as
  a supported runtime or test platform.

From Phase 1, CI runs `make coverage-gate` and fails when any package is below
100% statement coverage, including adapters; only `main.go`, generated code and
the `osExecRunner` wrapper are excluded. The exclusion list lives in
`scripts/coverage-gate.sh` and is reviewed with any change. Do not satisfy the
gate with a single repository-wide percentage.

The GitHub `test` job uploads `coverage.out` to Codecov with
`codecov/codecov-action` over GitHub OIDC, so no repository token is stored.
Codecov is reporting only: its project and patch statuses are informational and
an upload failure does not fail the Test job. The per-package script remains the
only binding check. `codecov.yaml` ignores `main.go` and generated code, but
path-based ignores cannot mirror the script's `osExecRunner` function exclusion,
so the Codecov percentage is not authoritative. If branch protection is enabled,
require the Test job, not Codecov. The Forgejo workflow runs the gate without
uploading. To confirm an upload, check the job log and the commit on codecov.io.

Run `make audit-tickets` before a phase review or release. It is read-only,
uses your authenticated `gh`, and checks board membership, milestone
membership, epic parity, closed-ticket checkbox hygiene and pull requests
created since 2026-12-11 that do not link an issue. Set `HP_AUDIT_SINCE` to move
that cutoff. Projects v2 is not readable with the default CI token, so the audit
is a maintainer tool rather than a CI gate.

Adapter tests replay golden fixtures under `testdata/`, captured from a real
FreeBSD host. `scripts/capture-fixtures.sh` records a set into
`testdata-capture/`; the `capture-fixtures` workflow job runs it on the
`vmactions` guest and uploads the output as an artefact. Download the artefact
and commit the reviewed files. To refresh them by hand:

1. Confirm the host runs the pinned release, `14.5-RELEASE` with its current
   patch level (`14.5-RELEASE-p5` on the reference host).
2. Run the recorded commands (`zfs -H -p`, `jls --libxo json`, `pfctl`) on the
   test host.
3. Replace the fixtures and update the version stamp in the same reviewed
   change.
4. Run `make test` and the E2E suite. E2E is the source of truth: a unit test
   that passes while E2E fails is a defect in the unit test.

## 📦 Dependency Updates

Dependabot version updates are configured in `.github/dependabot.yml` for Go
modules, pnpm dependencies and GitHub Actions. It is scheduled weekly on Monday
with a five-day cooldown and also runs when the configuration changes. It groups
minor and patch updates per ecosystem, opens at most five pull requests per
ecosystem and leaves major updates as individual pull requests. Pull requests
carry the `dependencies` label and are assigned to the maintainer.

### 🏷️ HPDU Prefix

Dependabot-authored commits and pull requests use the `HPDU: ` prefix instead of
an `HP-NNN` ticket number, for example
`HPDU: Bump github.com/spf13/cobra from 1.8.1 to 1.9.0`. The prefix is a context
marker for automated dependency maintenance, not a ticket. It is valid only for
Dependabot-authored pull requests: `make audit-tickets` accepts it only when the
author is Dependabot, and a human-authored pull request still needs a ticket.
Every other change keeps the `HP-NNN` prefix.

### 🛡️ Review and Merging

Dependabot alerts and automated security fixes are enabled at repository level;
they are not configured in `dependabot.yml`. Security updates take priority over
routine version updates, and all updates keep the same `HPDU` prefix and
`dependencies` label.

Review every dependency pull request like any other change:

- wait for the full CI run, including both FreeBSD builds and the E2E job;
- read the release notes for behaviour, configuration or platform changes;
- do not enable auto-merge; only the maintainer merges;
- if an update changes verified behaviour or documentation, update the
  documentation and open a follow-up ticket for any remaining scope.

Dependabot does not update the `go` directive in `go.mod`, the Node `engines`
range, the pinned `packageManager` version or the `.forgejo/workflows` action
references; treat those as manual maintenance. pnpm 12 writes a two-document
`pnpm-lock.yaml`, and GitHub's dependency graph can miss npm dependencies for
security alerts in that layout; version updates still work, but a clean alert
list is not proof that no npm vulnerability exists.

## 🧪 FreeBSD Test Environment

Privileged runs use an isolated FreeBSD guest with a dedicated file-backed pool
and test `pf` anchor, never production datasets or the live ruleset.
`scripts/test-env.sh` manages the reproducible part:

```sh
scripts/test-env.sh setup
scripts/test-env.sh verify
scripts/test-env.sh status
scripts/test-env.sh teardown
```

The script refuses to run outside FreeBSD, refuses a pool that does not start
with `hp-test`, refuses a dataset outside that pool and refuses an anchor that
does not start with `harry-potter/test`. The defaults are pool `hp-test`,
dataset `hp-test/azkaban`, image `/tmp/harry-potter-test.img`, size `2g` and
anchor `harry-potter/test`. Override them with `HP_TEST_POOL`,
`HP_TEST_DATASET`, `HP_TEST_IMAGE`, `HP_TEST_DISK_SIZE` and `HP_TEST_ANCHOR`.
It writes `/var/run/harry-potter-test.env` so `teardown` can detach the
`md(4)` device.

The script does not edit `/etc/pf.conf` and does not enable `pf` unless
`HP_TEST_MANAGE_PF=1`; with that flag it loads a harmless rule into the
dedicated test anchor and removes it on teardown. The anchor is not referenced
by `pf.conf`, so it cannot change production filtering.

The acceptance harness is a FreeBSD-only Go test. Run it as root inside the
isolated guest through the wrapper, which defaults to a 25-minute timeout,
cleans stale E2E pools, `md` devices, anchors and loopback interfaces left by a
timed-out attempt, and retries once:

```sh
HP_E2E=1 scripts/e2e.sh
```

Set `HP_E2E_TIMEOUT` to override the default:

```sh
HP_E2E_TIMEOUT=30m HP_E2E=1 scripts/e2e.sh
```

The harness creates a unique file-backed pool, dataset, state file and test
anchor per run, pulls the base image once into a seed dataset, reuses a clone
of that seed for the failure and crash-recovery subtests, exercises real ZFS
snapshot, clone and destroy operations plus jail start, exec and remove, runs
the documented Phase 1 quickstart through the built CLI, injects pull, clone,
start, exec, stop and destroy failures and asserts no orphaned dataset, jail,
address or rule, reports the FreeBSD version and always tears the environment
down, including after a failure. The E2E job runs the same script, uploads
`artefacts/e2e/` with the host version and per-attempt logs, and is a required
check for `main`. A failed attempt is retried once by default; each attempt
streams live to the job log while still being written to its artefact log.

On a host with bhyve, `scripts/bhyve-test-env.sh` provides the reproducible
guest lifecycle:

```sh
scripts/bhyve-test-env.sh create
scripts/bhyve-test-env.sh console
scripts/bhyve-test-env.sh e2e
scripts/bhyve-test-env.sh destroy
```

`create` prepares the ZFS-backed cloud-init `vm-bhyve` guest, the private NAT
switch and the `pf` NAT rules; `e2e` waits for SSH, installs the toolchain,
clones the repository and runs the suite; `stop`/`start` preserve the guest;
`destroy` waits for shutdown and removes the guest but keeps the switch and
dataset. See [the test-host runbook](./docs/test-host.md) for the guest network,
keys and troubleshooting.

The operator prepares the isolated host by following
[the test-host runbook](./docs/test-host.md): create and retain a rollback boot
environment, upgrade to `14.5-RELEASE`, create the bhyve guest, run
`hp host-setup` so it owns the managed `/etc/pf.conf` and `/etc/devfs.rules`
blocks, confirm SSH afterwards and console access, and point
`~/.harry-potter/test-host.yaml` at `hp-test`. The example configuration is
[docs/test-host-config.yaml](./docs/test-host-config.yaml). Run
`scripts/check-test-host.sh` on the host as root and record its output in the
ticket before using the environment. The script is not a substitute for the
host-specific steps.

## 🪝 Optional Git Hook

To opt in to the repository's pre-commit hook, run:

```sh
git config --local core.hooksPath .githooks
```

This replaces any existing local `core.hooksPath`. The hook checks spelling,
formatting, YAML extensions, Markdown links, file lengths, Windows
cross-builds, vet, and race-enabled tests against the working tree, not just
staged files. It can be bypassed with Git's `--no-verify`; CI remains a
separate check.

The spelling configuration checks Go, Markdown, JSON, text, YAML, and other
recognised text files. Managed Spec Kit scripts, templates, workflows, and
skills are excluded; add project-specific terminology to
`.cspell/project-terms.txt` and keep exceptions for external identifiers
narrowly scoped.

## 🗄️ Preserving Spike Evidence

Timeboxed spikes, investigations and other throwaway branches use three
surfaces:

- the **Discussion** is discovery and context;
- the **issue** is the brief timeboxed work wrapper;
- the protected **`spike/HP-NNN` tag** is the evidence of record.

A product release is never used for a spike.

### 🧭 Workflow

1. Open a Discussion titled `Spike HP-NNN: <title>` with only:
   - the question;
   - the context and why it matters;
   - the impact of guessing or delaying;
   - a proposed timebox.

   Do not run experiments, record a verdict or attach evidence yet. The
   Discussion is discovery, not work. The category form at
   `.github/DISCUSSION_TEMPLATE/spikes.yml` prompts for these fields.

2. Create a brief spike issue from the template, link the Discussion and the
   issue to each other, assign the issue and set it In Progress. The issue
   carries the timebox, base commit, a short definition of done and links; it
   does not duplicate the Discussion or the full probe plan.

3. Run the spike. Put commands, findings and evidence links in Discussion
   comments and keep a short record in the issue. The verdict also belongs in a
   comment; the migrated discussions that show it in the description are
   historical exceptions.

4. Before deleting the scratch branch, record the base and generate the delta:
   ```sh
   git diff --binary <base>..<spike> > changes.patch
   # or, for a commit series:
   git format-patch --stdout <base>..<spike> > changes.patch
   ```

5. Create an evidence commit under `spike/HP-NNN/` containing:
   - `README.md` with the question, environment, commands, verdict and
     follow-ups;
   - `changes.patch` and `base-commit.txt`;
   - sanitised logs or other small output.

6. Tag that commit with an annotated `spike/HP-NNN` tag, push it, and delete the
   scratch branch only after the tag and evidence are recorded.

7. Run `make check-spike-assets`, then attach convenience copies to the
   Discussion. The tagged commit is durable; Discussion attachments are not.
   Large binaries belong in a durable evidence repository or protected archive,
   not in a Discussion or Pages.

8. Add a Pages page titled `Spike HP-NNN: <title>` under `/spikes/hp-nnn/` with
   the base commit and reproduction commands. Pages is a readable index, never
   the record.

9. Record the verdict and follow-ups in the issue, close it when complete, and
   close and lock the Discussion.

### 🧪 Reproducing a Spike

The patch is the delta from the recorded base to the spike result. It is not
self-describing, so `base-commit.txt`, the README and the Pages page must record
the base.

```sh
git checkout <base-commit>
git apply --check spike-HP-NNN.patch
git apply spike-HP-NNN.patch
```

To inspect or clone the complete tagged history instead of applying the patch:

```sh
# After unzipping spike-HP-NNN.bundle.zip
git bundle verify spike-HP-NNN.bundle
git clone spike-HP-NNN.bundle hp-NNN
cd hp-NNN
git log --oneline --decorate -n 5
```

### 🛡️ Tag Protection

The `Protect spike evidence tags` ruleset restricts updates, blocks force pushes
and restricts deletion for `refs/tags/spike/**`, so archived evidence is
read-only while remaining browsable and cloneable. The ruleset is policy, not a
seal: repository administrators can change or remove it, so the conclusion and
the supporting output also belong in the issue and Discussion.

### 🔁 Migration Note

Product releases are reserved for versioned artefacts (`v*`). The four
historical spike releases are migrated to this model: their assets moved to the
Discussions and the Pages index, and the releases were deleted after the upload
was confirmed. Their protected `spike/HP-NNN` tags remain, and their Discussion
descriptions carry the verdict and evidence because they were reconstructed after
the spike; future spikes follow the question-only Discussion and comment-based
verdict above.

## 📬 Pull Request Lifecycle

Every human- or agent-authored pull request is opened as a draft. It becomes
ready for review only after a documentation audit, and a pull request that needs
changes returns to draft before anything is edited. Dependabot opens its own
updates ready for review; review them and merge only after CI. Keep each pull
request to one ticket, or the Dependabot `HPDU` exception, and within the size
guide in [CONTRIBUTING.md](./CONTRIBUTING.md); captured fixtures are their own
reviewed change.

### 🔍 Documentation Audit

Work through this fixed checklist and fix whatever the change made stale:

- Links: `make check-docs` resolves every relative Markdown file link; review
  anchors, external links, the Pages site and the public issue tracker manually
  without authentication; and do not link a workflow run, job or artefact.
- Commands: examples match the Makefile, `scripts/` and the CI workflows, and
  still work from a clean checkout.
- Versions: the Go version, FreeBSD release and tool versions match the
  repository files.
- Claims: statements describe verified behaviour in both directions: nothing is
  called implemented without evidence, and nothing still says a delivered
  capability is missing or planned.
- Compatibility: `docs/docker-compatibility.md` rows match verified behaviour,
  `Supported` entries have evidence, and the README percentage badge matches the
  table counts through `make check-docker-compat`.
- Scope: `README.md`, `ARCHITECTURE.md`, `BRD.md`, `docs/`, `SECURITY.md`,
  `CONTRIBUTING.md`, `DEVELOPMENT.md` and `AGENTS.md` agree with the
  implementation; `specs/*/tasks.md` checkboxes and the issue states they cite
  match.
- Process: Discussions, pinned posts and repository settings referenced by the
  documentation still match the written workflow.
- Hosts: no project-authored document, issue, pull request or review comment
  names a developer operating system as a supported runtime; scan the
  project-authored text for operating-system names and classify each hit.
- Style: British English, emoji headings, `.yaml` for project-authored YAML,
  and a passing `make check-spelling`.

Record the audit in the pull request body, and repeat it after any further
change. Run the same checklist after external changes such as a Dependabot
configuration, repository setting or pinned Discussion, and as a periodic
documentation consistency ticket at least once per phase.

Project-authored YAML files use the `.yaml` extension. `make check-yaml-ext`
enforces this; managed Spec Kit assets and archived evidence keep their upstream
filenames.

### 🔗 Durable Links

Link issues, pull requests, releases, tags and commit SHAs. Do not link workflow
runs, jobs or artefacts: their logs and contents expire. Product releases carry
versioned artefacts; spike evidence lives in its protected `spike/HP-NNN` tag,
with the conclusion recorded in the ticket and Discussion.

## 📝 Documentation Style

Project-authored prose uses British English. Every Markdown heading at levels 1
to 3 starts with a relevant emoji, for example `## 🗂️ Dataset Layout`; the emoji
is the first character of the heading text. Levels 4 to 6 may omit them, but
consistency within a document is preferred.

The rule covers every project-authored Markdown surface: `README.md`, the
repository documents, specifications under `specs/`, GitHub issue bodies, pull
request descriptions and release notes. It does not apply to code comments,
commands inside fenced blocks, generated files, or headings and filenames that
a managed tool requires verbatim; keep those unchanged and note the exemption
in review.

`make check-spelling` checks British English spelling. No automated check
enforces the emoji rule yet, so reviewers check it.

## 🧾 Templates

The files in `.github/` are authoritative:

- `pull_request_template.md` structures every pull request as Summary, Testing,
  and Impact and Documentation.
- `ISSUE_TEMPLATE/*.md` structures issues by kind: `task.md` for delivery
  tasks, `bug_report.md` for defects, `feature_request.md` for proposals,
  `documentation_issue.md` for documentation gaps, `spike.md` for timeboxed
  investigations, and `troubleshooting.md` for questions.
- `DISCUSSION_TEMPLATE/spikes.yml` is the category form for the **Spikes**
  category; its filename must match the category slug.

The web interface applies the matching template automatically. From the command
line, open the form with `gh pr create --web` or `gh issue create --web`, or
read the template file and keep its headings and checklist when supplying a
body non-interactively. Do not replace the template structure with a free-form
body.

## 🏷️ Commit and Pull Request Titles

Commit subjects and pull request titles start with the ticket number and a
gerund phrase, for example `HP-003: Adding the Phase 1 specification`.
Capitalise the first word after the colon, use British spelling, omit the
trailing full stop and keep the subject within 72 characters.

GitHub uses the pull request title as the squash-merge subject, so both forms
stay aligned. The convention applies to new work; earlier titles are left as
they are. Dependabot-authored dependency updates use `HPDU: ` with Dependabot's
generated `Bump ...` subject; the ticket and gerund rules do not apply to those
bot pull requests.

## 🧭 Spec-Driven Work

For substantial features, use `/speckit-specify`, review the spec, and proceed
through `/speckit-plan`, `/speckit-tasks`, and `/speckit-implement`. The
bundled workflow has review gates for the spec and plan. The constitution in
[.specify/memory/constitution.md](./.specify/memory/constitution.md) is ratified
and governs process; amend it only through `/speckit-constitution` with
maintainer review.

The phased requirements baseline is [BRD.md](./BRD.md). Each phase needs its
own specification under `specs/` before implementation; the BRD records intent
and acceptance criteria, not proof that a capability exists.

The managed task template and task and implementation skills call for focused
tests for changed executable behaviour and relevant failure cases; they do not
require tests for documentation-only changes or test-first development unless
the constitution or user requires it. Preserve this adaptation when updating
Spec Kit. Local feature selection in `.specify/feature.json` is ignored;
feature specifications normally live under `specs/`.

The managed integration was taken from the SDD template; its licence notice is
in [.specify/LICENSE.sdd-template](./.specify/LICENSE.sdd-template). The
integration manifests retain their original upstream hashes, so the three
locally adapted testing assets intentionally differ from their recorded hashes.

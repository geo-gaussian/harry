---
name: cli-command
description: Use when adding or changing harry-potter Cobra commands, shorthands, flags, argument validation, root privilege checks, output, tests or generated CLI documentation.
license: BSD-3-Clause
compatibility: Requires a harry-potter repository checkout with Go and the repository check tools; privileged runtime verification needs an isolated FreeBSD 14.5 guest or test host.
---

# 🧰 Harry Potter CLI Command Workflow

Use this skill when implementing or modifying a command or top-level shorthand.
Load the `pull-request-lifecycle` skill for ticket, branch, PR and CI rules;
read `AGENTS.md`, `CONTRIBUTING.md`, `DEVELOPMENT.md`, the relevant
specification and contract first.

## 📁 File Placement and Registration

1. Keep command handlers thin in `command/`; put domain logic in the owning
   `internal/` package and call it through a narrow interface.
2. Define a grouped command in the relevant `command/<area>.go` file
   (`command/jail.go`, `command/image.go`, `command/system.go`,
   `command/volume.go`, `command/network.go`) and register it with the
   parent `AddCommand`.
3. Add a top-level shorthand in `command/<area>_shorthands.go`, register it in
   `command/shorthands.go`, and give it the same handler (`RunE`) and shared
   flag helper as the grouped command.
4. Put command factory seams in package variables (for example
   `runFactory`, `stopFactory`, `createFactory`, `reconcileFactory`) and
   construct host adapters there from `config.Load(viper.GetViper())` and
   `runner.New()`. Tests must be able to stub the factory and never touch the
   host.
5. When a command changes host or durable state, add its name to
   `mutatingCommands` in `command/root.go` so `rootPreRun` requires root;
   read-only commands stay usable without root. Update `command/root_test.go`
   when adding a mutating command.
6. For commands accepting arbitrary trailing arguments after the image or
   jail (for example `run` or `exec`), set `Flags().SetInterspersed(false)`
   and test `ParseFlags` so options after the first positional argument stay
   in the command payload.

## ✅ Validation and Error Handling

1. Declare Cobra argument constraints (`ExactArgs`, `RangeArgs`,
   `MinimumNArgs`, `NoArgs`) and defend handlers called directly in tests by
   checking missing arguments before doing any work.
2. Reject unsupported flags before configuration, reconciliation, state or
   host mutation. Use `invoked.Flags().Visit`, `flag.Changed`, `globalFlag`
   and shared `addJail*`/`reject*Flags` helpers; an unsupported flag must name
   the flag and command in the error.
3. Validate flag combinations and values before mutation:
   - positive integer timeouts and ports;
   - supported runtime modes, signals and option forms;
   - `--tty` requires `stdinIsTerminal()` and interactive attachment requires
     the relevant flag;
   - global `--config` and `--verbose` flags remain accepted.
4. Return errors with command/target/flag context and wrapped causes using
   `%w`; preserve package sentinel errors so `errors.Is` checks work. Use
   `exitStatusError` only for a workload exit status that should propagate
   without printing an additional error line.
5. Do not print errors or usage directly; return them so `Execute()` handles
   redaction and exit codes. Write normal results to
   `invoked.OutOrStdout()` and diagnostics to `invoked.ErrOrStderr()`.
6. Never interpolate user input into shell commands; pass arguments separately
   through the runner/adapters, and never expose environment values or secrets
   in output, errors or events.

## 🧪 Command Tests

1. Follow the existing test style in `command/<area>_test.go`,
   `command/jail_test.go`, `command/shorthands_test.go` and
   `command/root_test.go`:
   - verify registration on both the grouped command and root shorthand;
   - verify every documented flag exists and resets in `t.Cleanup`;
   - verify handler success, validation failures, factory failures, service
     failures, partial multi-target results and exact output;
   - use stub services/factories instead of host commands.
2. Cover flag helpers including unsupported flags, changed-flag tracking,
   missing values and boundary values; reset Cobra/Viper state between tests.
3. Keep tests under `command/*_test.go` at or below 800 lines and functional
   Go files at or below 400 lines; split files rather than extending a
   baseline. Maintain 100% statement coverage for the package.
4. If adding or changing documented commands, check
   `command/documentation_examples_test.go` and the example files it scans
   (`README.md`, `docs/jailfile-reference.md`, Phase quickstarts). Add new
   example files there only when they are canonical docs.

## 📖 Documentation Generation and Checks

1. Command `Use`, `Short`, flags and descriptions drive
   `docs/cli-reference.md` and man pages. When command help, flags or usage
   change, run `make docs` and inspect the generated diff; do not hand-edit
   generated reference content.
2. Update `ARCHITECTURE.md`, `docs/cli-reference.md`, compatibility tables or
   user guides when command behaviour changes. Use British English, emoji
   headings at levels 1-3 and relative links.
3. Run focused checks before opening or promoting a PR:
   - `go test ./command -count=1`
   - `make vet check-fmt check-docs check-yaml-ext check-inline-programs`
   - `make check-file-length check-spelling check-docker-compat check-pr-size`
   - `make coverage-gate` when the package or shared code changed.
4. Record command behaviour and failure cases in the PR description and follow
   the `pull-request-lifecycle` skill for draft, ready, review feedback and
   stacked PR steps.

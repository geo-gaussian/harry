---
name: lifecycle-service
description: Use when implementing or changing jail lifecycle services, reconcile-under-lock flows, rollback, state and event persistence, or lifecycle command wiring and tests.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout with Go and the repository checks; privileged lifecycle verification requires an isolated FreeBSD 14.5 guest or dedicated test host.
---

# 🧭 Lifecycle Service Workflow

Use this skill for lifecycle domain work in `internal/lifecycle/` and its
command seams. Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md), the
[lifecycle contract](../../../specs/003-operational-parity/contracts/lifecycle.md)
and the
[state contract](../../../specs/003-operational-parity/contracts/state.md)
first; they remain canonical.

## 🧱 Service and Seam Boundaries

- Keep `command/` handlers thin: validate flags and arguments, call a narrow
  interface through a package factory seam, render to the command streams and
  return errors. Put domain behaviour in `internal/lifecycle/`.
- Use the existing seams: `jail.Manager`, `zfs.Manager`,
  `runner.CommandRunner`, network managers and `state.Store`. Construct host
  adapters only in command factories; never touch a host from a test.
- Follow the `cli-command` skill for command registration, flags, arguments,
  root checks and output behaviour. Pass host arguments separately; never
  interpolate user input into shell commands.
- Declare package sentinel errors and wrap causes with `%w` so callers and
  tests can use `errors.Is`. Keep failures explicit and name the target.

## 🔄 Reconcile, Lock and Persist

1. Validate options, names, paths, signals and conflicting flags before any
   reconciliation or mutation.
2. Reconcile host facts through the configured reconciler where the flow
   requires it, then acquire `state.Store.Lock` around state transitions.
   Preserve lock error context and always release the unlock function.
3. Apply changes in dependency order: persist state, create or update host
   resources, configure mounts or limits and clean up obsolete resources.
   Save versioned JSON atomically through the state store.
4. On failure roll back in reverse order: restore host values, restore prior
   state, release allocations and remove partial clones, configs or files.
   Join rollback errors with the original cause.
5. Append bounded, redacted events for success and failure outcomes using
   stable action names and subjects. Never record environment values,
   commands containing secrets or unbounded output in event detail or logs.
6. For multi-target operations, validate inputs first, attempt every target,
   preserve unrelated resources, continue past independent failures and
   return per-target errors joined together.

## 🧪 Testing and Verification

- Use fakes for state, jails, ZFS, network, manifests and command factories;
  existing lifecycle tests show the `fakeRunStore`, `fakeRunZFS` and
  `fakeRunJail` patterns.
- Cover success, preflight validation, missing and ambiguous targets, host
  errors, lock errors, save and event failures, rollback, partial multi-target
  results, idempotent operations and residue-free cleanup.
- Keep functional Go files at or below 400 lines and test files at or below
  800 lines; split by responsibility. Maintain 100% statement coverage for
  every changed package and run `make coverage-gate`.
- Follow the `pull-request-lifecycle` skill for ticket preparation, branch,
  checks, draft and ready pull requests and maintainer merge.

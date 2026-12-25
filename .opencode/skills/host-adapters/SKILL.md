---
name: host-adapters
description: Use when implementing or changing runner, jail, ZFS, network or host-probe adapters, fake seams, golden fixture tests, error classification, adapter coverage or host-safety boundaries.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout with Go and repository checks; privileged adapter or E2E verification requires an isolated FreeBSD 14.5 guest or dedicated test host.
---

# 🔌 Host Adapter Workflow

Use this skill when working on host-facing adapters in `internal/runner/`,
`internal/jail/`, `internal/zfs/`, `internal/network/` and `internal/host/`.
Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md) and the
[Phase 3 internals contract](../../../specs/003-operational-parity/contracts/internals.md)
first; they remain canonical.

## 🛡️ Boundary and Command Safety

- Domain services depend on narrow adapter interfaces; commands construct
  adapters only in package factory seams. Never call `os/exec`, host commands
  or host files directly from tests or command handlers.
- Execute host commands through `runner.CommandRunner` with the fixed binary
  and separate argument values. Never build shell command strings or
  interpolate untrusted input. Validate paths, names, signals and options
  before invoking an adapter.
- Restrict mutations to configured managed datasets, state files, log
  directories and documented host resources. Never change host bind-path
  ownership or permissions or recursively create host directories to satisfy
  mount requests.
- Run privileged host checks only in an isolated FreeBSD 14.5 guest or
  dedicated disposable test host using the `freebsd-e2e` skill; report any
  verification not performed.

## 🧩 Errors and Seams

- Keep adapter error classes typed and discoverable, including `ErrNotFound`,
  `ErrExists`, `ErrBusy`, `ErrPermission` and contract-specific invalid-input
  errors. Classify stderr failure context explicitly and wrap causes with
  `%w` so callers can retry, roll back or refuse cleanly.
- Surface missing capabilities, permission failures and unexpected output
  explicitly. Do not silently fall back to fabricated data or host queries
  outside the adapter boundary.
- Use `runner.NewFake` with scripted responses and recorded calls to test
  adapters without touching the host. Keep fakes faithful to stdout, stderr
  and exit-code shapes observed from the real FreeBSD tool.

## 🧾 Fixtures and Coverage

- Capture golden fixtures from an isolated FreeBSD 14.5 host or guest, store
  them under the owning package `testdata/` with provenance, and read only
  committed fixtures in tests. Never capture fixtures on a developer machine
  or inline multi-line fixture output in Go strings.
- Cover every command argument shape, success path and failure branch,
  including missing commands, non-zero exits, exit-code classification,
  malformed parse output, busy retries and permission errors. Maintain 100%
  statement coverage for every adapter package and run `make coverage-gate`.
- Keep functional Go files at or below 400 lines and test files at or below
  800 lines; split by responsibility rather than extending a baseline.
- Follow the `pull-request-lifecycle` skill for ticket, branch, checks, pull
  request and maintainer merge; keep fixture captures separate from
  behaviour changes.

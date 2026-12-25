---
name: build-jailfile
description: Use when changing Jailfile discovery, parsing or validation, build profiles, metadata composition, warnings, canonical layer hashing, cache decisions, build cleanup or fixed-vector tests.
license: BSD-3-Clause
compatibility: Requires a harry-potter checkout with Go and repository checks; privileged build and E2E verification requires an isolated FreeBSD 14.5 guest or dedicated test host.
---

# 🏗️ Jailfile Build Workflow

Use this skill for work across `internal/jailfile/` and `internal/build/`.
Read [AGENTS.md](../../../AGENTS.md),
[CONTRIBUTING.md](../../../CONTRIBUTING.md),
[DEVELOPMENT.md](../../../DEVELOPMENT.md), the
[Phase 2 specification](../../../specs/002-declarative-builds/spec.md), the
[Phase 2 Jailfile contract](../../../specs/002-declarative-builds/contracts/jailfile.md),
the
[Phase 2 build contract](../../../specs/002-declarative-builds/contracts/build.md)
and the
[Phase 3 Jailfile contract](../../../specs/003-operational-parity/contracts/jailfile.md)
first; they remain canonical.

## 📖 Parsing and Profiles

- Keep discovery deterministic and case-insensitive through the documented
  file names and classification rules. `-f/--file` wins; conflicting strict
  profile flags fail before reading context or mutating host state.
- Parse supported directives into typed records with line numbers. Reject
  malformed syntax, invalid quoting, invalid modifiers and unsupported
  structural syntax with the line and reason. Known deferred directives emit
  warnings and skip only while policy allows; never silently ignore input.
- Preserve metadata composition rules for `ENV`, `EXPOSE`, `WORKDIR`, `USER`,
  `SHELL`, `LABEL`, `MAINTAINER`, `ENTRYPOINT`, `CMD` and the Phase 3
  `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` directives, including cumulative
  versus last-value-wins semantics, canonical signal values and `NONE`.
- Keep `COPY` and `ADD` within their bounded local-source and archive rules.
  Reject remote sources, unsupported compression, traversal, escaping links
  and special files before extraction or layer publication.

## 🔐 Identity, Cache and Cleanup

- Canonical layer identity and cache keys must include normalised directives,
  metadata, build mode and source digests. Exclude secret values from hashes,
  history summaries, warnings and errors while still invalidating on changes.
- Keep cache decisions deterministic: an unchanged Jailfile reuses every
  eligible layer; a changed step invalidates only dependent layers and
  descendants. Use fixed test vectors for hash and cache identity changes.
- Prepare working datasets below the configured dataset root, write
  ephemeral build configs with `0600`, and clean up snapshots, working
  datasets, jails, configs and mounts on success, failure and interruption.
- Preserve existing image tags and state when a build fails. Publish through
  the existing image and state contracts rather than adding new state files.
- Stream warnings and progress through the output contract when wired;
  errors stay on stderr and `--quiet` only prints the final identity/digest.

## 🧪 Testing and Verification

- Add table-driven parser, validator and composition tests plus fake-runner
  and fake-ZFS engine tests; never execute host commands in unit tests.
- Keep fixtures under the owning package `testdata/` (or committed golden
  fixtures under `testdata/`); do not embed multi-line fixtures in Go strings.
- Cover malformed input, unsupported profiles, cache hit and miss, cleanup
  failures, archive attacks, secret redaction and interrupted builds. Keep
  functional Go files at or below 400 lines and test files at or below 800
  lines; maintain 100% statement coverage.
- Run the repository checks and follow the `pull-request-lifecycle` skill;
  use the `freebsd-e2e` skill for isolated guest or test-host verification.

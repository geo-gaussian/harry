# ⌨️ CLI Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: [../spec.md](../spec.md) | **Plan**: [../plan.md](../plan.md)

## 🎯 Scope
This contract fixes Phase 3 command names, flags, standard streams, output modes and exit behaviour; existing Phase 1/2 flags remain compatible. Mutating commands require root and the state lock unless noted; validation and reconciliation happen before partial mutation.

## 🌳 Command Surface
- `hp create [OPTIONS] IMAGE [COMMAND] [ARG...]` — create a stopped jail; accepts runtime, mount/volume, limit, name/hostname/label/port options; prints created jail ID/name; no start.
- `hp start [OPTIONS] JAIL...`, `hp restart [OPTIONS] JAIL...`, `hp rename JAIL NEW_NAME`, `hp pause JAIL...`, `hp unpause JAIL...`, `hp kill [-s|--signal SIGNAL] JAIL...`, `hp wait JAIL...`.
- `hp cp [OPTIONS] JAIL:SRC DEST|- | SRC|- JAIL:DEST` — safe host↔jail copy; supports `-a/--archive`, `-L/--follow-link`, `-q/--quiet`.
- `hp attach [OPTIONS] JAIL` — stdio attach with `--detach-keys`, `--no-stdin`, `--sig-proxy`.
- `hp top JAIL [ps OPTIONS]` — process list inside jail; options validated/forwarded safely.
- `hp logs [OPTIONS] JAIL` — `-f/--follow`, `--tail/-n`, `--timestamps/-t`, `--since`, `--until`, `--details`.
- `hp stats [OPTIONS] [JAIL...]` — `-a/--all`, `--format`, `--no-stream`, `--no-trunc`.
- `hp system events|df|info|prune` and `hp events` shorthand — `events` supports `-f/--filter`, `--format`, `--since`, `--until`; `df`/`info` support `--format`; `prune` supports `-a/--all`, `--filter`, `-f/--force`, `--volumes`.
- `hp volume create|inspect|ls|rm|prune` — create/inspect/list/remove/prune named volumes; `inspect`/`ls` support `--format`, `ls -q`, `prune -f/--force`.
- `hp update [OPTIONS] JAIL...` — updates running jail limits; accepts `--cpus`, `--cpuset-cpus`, `-m/--memory`, `--memory-swap`, `--pids-limit`, `--restart`.
- `hp commit [OPTIONS] JAIL [REPOSITORY[:TAG]]` — `-a/--author`, `-c/--change` repeatable metadata instructions, `-m/--message`, `-p/--pause`.
- `hp diff JAIL`; `hp export [-o|--output FILE] JAIL`; `hp import [OPTIONS] FILE|- [REPOSITORY[:TAG]]` — local tar/stdin only; remote URL is Phase 5 and rejected in Phase 3; `-c/--change`, `-m/--message`.
- `hp build` gains `-q/--quiet` and `--progress auto|plain|tty|rawjson`; all existing Phase 2 flags remain.
- Group commands (`hp jail ...`, `hp image ...`, `hp volume ...`, `hp system ...`) and top-level shorthands share the same handlers/flags.

## 📤 Streams and Exit Rules
- Normal build output and warnings go to stdout; build errors go stderr; `--quiet` suppresses normal output and prints only final image identity/digest to stdout on success; non-zero exit on any validation/build failure.
- Listing/inspection output defaults to the existing table; `--format json` emits valid documented JSON; `--format` with a Go template renders the shared data model; invalid template/format fails before mutation; output encoding/write errors fail non-zero.
- Progress modes: `auto` chooses terminal-oriented output on a terminal stdout and `plain` otherwise; `plain` is deterministic line-oriented; `tty` is terminal-oriented and falls back to plain when stdout is not a terminal; `rawjson` emits newline-delimited JSON records for progress, warnings and final result with no human text on stdout. Invalid mode fails before host mutation.
- Errors are explicit and name the target, invalid flag/path/value and phase/reason where applicable; host and state residue cleanup follows failure paths in the state contract.

## 🔐 Safety and Compatibility
- Unsupported bind propagation suffixes and automatic host-path ownership changes are rejected explicitly; host bind paths retain ownership/permissions; volume/mount conflicts fail before clone/start.
- Remote URL import, `--volumes-from` source rules, `--change` metadata subset, stale/in-use deletion and `--progress` semantics follow the specification and state contract; no command silently ignores an unsupported flag.
- Phase 3 capability claims in `docs/docker-compatibility.md`, README and CLI reference must match tests/E2E evidence; historical reviewed specs are unchanged.

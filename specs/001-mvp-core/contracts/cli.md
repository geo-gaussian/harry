# ⌨️ CLI Contract: Phase 1 — MVP Core

**Feature**: `001-mvp-core` |
**Spec**: [../spec.md](../spec.md) |
**Plan**: [../plan.md](../plan.md)

## 🎯 Scope

This contract fixes the command surface, flags, output and exit codes that
Phase 1 implements. Commands that stay out of scope keep returning the
existing not-implemented error.

## 🌳 Command Surface

| Command | Purpose | Phase 1 |
| :--- | :--- | :--- |
| `hp host-setup` | Prepare the host: datasets, loopback, anchor and version check | Yes |
| `hp pull IMAGE` | Pull an official FreeBSD base image | Yes |
| `hp run [OPTIONS] IMAGE [COMMAND] [ARG...]` | Create and start a jail | Yes |
| `hp ps [-a]` | List jails | Yes |
| `hp exec JAIL COMMAND [ARG...]` | Run a command in a running jail | Yes |
| `hp stop JAIL [JAIL...]` | Stop one or more jails | Yes |
| `hp rm JAIL [JAIL...]` | Remove one or more stopped jails | Yes |
| `hp images` | List registered images | Yes |
| `hp rmi IMAGE [IMAGE...]` | Remove image datasets and snapshots | Yes |
| `hp init` | Scaffold a Jailfile | No — Phase 2 |
| `hp potions` | Synonym for `hp images` | No — reserved |
| `hp rmp` | Synonym for `hp rmi` | No — reserved |
| `hp setup` | Former name of `host-setup` | Removed — no alias |

`hp potions` and `hp rmp` are documented for later phases and are not
registered in Phase 1, so they cannot collide with an implemented command
later. `hp setup` is not kept as an alias.

The management groups already in `command/` (`hp jail run`, `hp image pull`,
and the shorthands) resolve to the same service methods as the top-level
commands where they exist.

## ⚙️ Global Flags

| Flag | Meaning |
| :--- | :--- |
| `--config PATH` | Configuration file, default `$HOME/.harry-potter/config.yaml`. |
| `--verbose` | Extra diagnostic output on standard error. |

Settings resolve as flag, environment variable, configuration file, built-in
default (FR-001). Environment variables use the `HARRY_POTTER_` prefix.

## 🖥️ `hp host-setup`

```text
hp host-setup [--dry-run] [--force]
```

- `--dry-run` reports every intended change and modifies nothing (FR-007).
- `--force` permits a dataset root that is a pool root or has unrelated
  children, and prints a warning naming them (FR-009).

Behaviour: validate root, ZFS, data directory, `pf` anchor and FreeBSD
version before any mutation; create only missing datasets and interface state;
never edit `/etc/jail.conf`; exit 0 when nothing changed on a second run.
Phase 2 FR-098 and #177 supersede the `/etc/pf.conf` prohibition only for
`host-setup`'s delimited managed blocks in `/etc/pf.conf` and
`/etc/devfs.rules`, with backups, `pfctl -nf` validation, rollback and
confirmation/`-y`; every other command keeps the prohibition.

Output: a short report of each check and each change, one line per item.

## 🖼️ `hp pull`

```text
hp pull freebsd:<release>
```

Accepts only `freebsd:<release>` in Phase 1. Resolves the mirror and host
architecture, downloads with retry and resume, verifies the published checksum,
extracts, snapshots `@base` and registers the image. On any failure it removes
the partial dataset and registers nothing.

Output: `repository:tag@sha256:<short>` and the dataset name.

## 🚀 `hp run`

```text
hp run [OPTIONS] IMAGE [COMMAND] [ARG...]
```

| Flag | Default | Meaning |
| :--- | :--- | :--- |
| `-d`, `--detach` | false | Return once the jail runs; print the identifier. |
| `-i`, `--interactive` | false | Keep standard input open. |
| `-t`, `--tty` | false | Inherit a terminal; requires a terminal. |
| `--name NAME` | generated | Unique jail name. |
| `--ip ADDRESS` | allocated | Address inside the configured block. |
| `-p`, `--publish` | none | `[host_ip:]host_port:jail_port[/protocol]`, repeatable. |
| `--runtime MODE` | `entry-point` | `ep`, `entry-point`, `rc`, `run-control` or `run-commands`. |
| `--rm` | false | Remove the jail when it exits. |

Stored `runtime_mode` is always canonical: `entry-point` or `run-control`.

`run` refuses a missing image (names `pull`), a duplicate name, an address
outside the block, an allocated address or port, and an image whose userland
major version exceeds the host kernel.

Output: with `-d`, the 10-character identifier on standard output. Without
`-d`, the command's stdout and stderr and its exit code.

## 📋 `hp ps`

```text
hp ps [-a]
```

Columns: `ID`, `NAME`, `IMAGE`, `IP`, `PORTS`, `STATUS`. `ps` lists only
running and exited jails; `ps -a` adds stopped, partial and error records.
Status always comes from the host reconciled with state (FR-029).

## 🪄 `hp exec`

```text
hp exec [-i] [-t] JAIL COMMAND [ARG...]
```

Runs through `jexec(8)` and exits with the command's status. `-i` or `-t`
inherits the host's standard streams; `-t` requires a terminal. Without either
flag, stdout and stderr are captured and written, and the exit code is
propagated. A stopped, absent or ambiguous jail fails without starting anything
(FR-031).

## 🛑 `hp stop`

```text
hp stop JAIL [JAIL...]
```

Sends `SIGTERM` by default, waits 10 seconds by default, then kills. Updates
state to stopped only after the host confirms the jail is gone, and is
idempotent for an already stopped jail (FR-033). Timeout and signal are
configurable through the configuration file.

## 🧹 `hp rm`

```text
hp rm JAIL [JAIL...]
```

Refuses a running jail and names `stop` (FR-034), except for a partial or
failed record. Unmounts `devfs` and `nullfs`, destroys the clone with bounded
retries, releases the address and ports, removes the jail's `pf` sub-anchor and
purges the record.

A second `rm` of the same jail reports that it was not found, exits non-zero
and leaves state unchanged (US-4).

## 🖼️ `hp images` and `hp rmi`

```text
hp images
hp rmi IMAGE [IMAGE...]
```

`images` lists identity, short digest, size and age. `rmi` destroys an
unreferenced dataset and all its snapshots, refuses an image referenced by any
jail and names the jails, and reports an unknown image as an error.

## 🚦 Exit Codes

| Code | Meaning |
| :--- | :--- |
| `0` | Success. |
| `1` | General failure: validation, host command, state or reconciliation. |
| `2` | Usage error: unknown flag, wrong argument count, invalid value. |
| other | The status of the command run by `exec` or a foreground `run`. |

A command that targets several jails attempts each, reports every failure and
exits non-zero if any failed (FR-037).

## 📤 Output Rules

- Successful, human-readable output goes to standard output; diagnostics and
  errors go to standard error.
- Errors are actionable, name the failing check or resource, and never include
  environment values, image contents or secrets (FR-062).
- Phase 1 output is plain text. Structured output and `--format` are Phase 3.

## 🔒 Preconditions

- Every mutating command fails early with an actionable message when the
  process is not root (FR-061).
- `host-setup` and `pull` acquire the state lock only for the state write, not
  for the whole download or extraction.
- No command edits `/etc/pf.conf` or `/etc/jail.conf`, and no command runs
  `pfctl -f` or `pfctl -F` (FR-043).

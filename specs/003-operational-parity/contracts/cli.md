# ⌨️ CLI Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md` | **Related**: [format.md](./format.md), [progress.md](./progress.md)

## 🎯 Scope and Compatibility

This contract fixes the Phase 3 command surface, flags, arguments, validation,
standard streams and exit behaviour. All Phase 1 and Phase 2 commands, flags,
configuration precedence and output formats remain valid unless extended here.
Every grouped command (`harry jail ...`, `harry image ...`, `harry volume ...`,
`harry system ...`) and top-level shorthand shares one handler and validation path.

Mutating commands run as root on a FreeBSD host with the configured data
directory, dataset root and log directory. Read-only inspection may run without
root unless configuration loading or host access requires it. Argument and flag
validation completes before any state, clone, mount, jail, limit, rule or image
mutation. Host commands use argument arrays through the runner seam; no shell
interpolation of user input is permitted.

## 🧰 Global Options and Error Contract

- `--config PATH`, `--verbose` and configuration/environment precedence remain
  as Phase 1/2; invalid configuration refuses startup with a non-zero status.
- Structured-output commands accept `--format MODE`: `table` (default), `json`
  or a Go-template string; see [format.md](./format.md). A malformed flag
  combination or unsupported value fails before mutation.
- Errors go to stderr, are non-zero, name the failing target/flag/path and
  include the underlying cause; success goes to stdout unless the command
  streams data. A failed input target never causes partial mutation of another
  target in the same invocation.
- Existing unsupported flags remain rejected before mutation. Phase 3 accepts
  only flags listed here or in the Phase 1/2 contracts; unsupported motion or
  convenience options fail explicitly rather than being ignored.

## 🌳 Lifecycle Commands

### `harry create [OPTIONS] IMAGE [COMMAND] [ARG...]`

Creates a stopped jail and persists its filesystem clone, name, image reference,
runtime configuration, mounts, limits and labels; it does not start the jail.

- Accepted creation options: `--name`, `--hostname`, `--runtime`,
  `--entrypoint`, `-e/--env`, `--env-file`, `-u/--user`, `-w/--workdir`,
  `-l/--label`, `--label-file`, `--ip`, `-m/--memory`, `--memory-swap`,
  `--cpus`, `--cpuset-cpus`, `--pids-limit`, `-v/--volume`,
  `--volumes-from`, `-p/--publish`, `-P/--publish-all`, `--restart`, `--pull`
  and image command arguments. `--pull` validates `always`, `missing` or
  `never` and uses only the existing official FreeBSD base-image pull path;
  registry pulls remain Phase 5. `--restart` validates and persists the policy
  in jail state; automatic restart on process exit is not part of Phase 3.
  `-P/--publish-all` maps declared image `EXPOSE` ports to random host ports
  with the same validation and cleanup as `-p`.
- Attach/detach/stdio-only flags are rejected for `create`; invalid names,
  duplicate ports, unresolved images, conflicting mounts or invalid limits fail
  before clone creation. Docker convenience and out-of-scope flags (`--rm`,
  `--mount`, `--cidfile`, `--cap-add`, `--cap-drop`, `--privileged`,
  `--read-only`, `--sysctl`, `--ip6`, `--network`, `--network-alias` and
  `--quiet`) fail explicitly before mutation.
- Success prints the created jail ID and name; `ps -a` and `inspect` show the
  stopped/created state and persisted configuration.

### `harry run [OPTIONS] IMAGE [COMMAND] [ARG...]`

Creates and starts a jail in one invocation using the same creation options and
validation as `create`, plus the existing Phase 1 `-d/--detach`,
`-i/--interactive` and `-t/--tty` streaming controls; `--rm`, `--mount` and the
other unsupported creation flags fail before mutation.

Detached success prints the jail ID and returns once the jail starts; attached
mode forwards standard streams and exits with the workload status. Attached
mode remains limited to the entry-point runtime, malformed options fail before
clone/state creation and interrupted runs reconcile their created resources.

### `harry start [OPTIONS] JAIL...`

Starts one or more stopped/created jails, applying saved runtime configuration,
mounts, limits and port rules.

- Accepts `-a/--attach`, `--detach-keys` and `-i/--interactive` for supported
  attachment behaviour; unsupported combinations fail before starting.
- Missing, running, paused, exited or removed targets fail explicitly and are
  reported per target without silently skipping them.
- Failure rolls back newly created host state for the failed start and records
  an event; successful starts report the jail name/state.

### `harry restart [OPTIONS] JAIL...`

Stops each eligible jail with the effective stop signal/timeout, then starts it
again from persisted configuration.

- Accepts `-s/--signal` and `-t/--time` (seconds) to override defaults for this
  invocation; negative or malformed timeouts and unknown signals fail first.
- Each target is reported independently; a failed restart never leaves a stale
  stop/start state or loses original configuration.

### `harry rename JAIL NEW_NAME`

Renames a jail atomically. `NEW_NAME` uses the existing name pattern and must
not collide with another live or persisted jail. State, port/address references
and host jail name are updated together; failure leaves the old name and state
unchanged and records the error.

### `harry pause JAIL...` and `harry unpause JAIL...`

Suspend and resume all processes of running/paused jails respectively. Wrong
state targets fail explicitly; mounts, limits, ports and exit-code fields stay
intact. Partial target failure reports each result and leaves unaffected jails
untouched.

### `harry kill [-s|--signal SIGNAL] JAIL...`

Sends a validated POSIX signal name or number to running jails (default
`SIGKILL`). Invalid or unsupported signals fail before any signal is sent;
missing/stopped targets fail without affecting valid targets unless the whole
invocation fails preflight.

### `harry stop [OPTIONS] JAIL...`

- Signal precedence is explicit `-s/--signal`, then image `STOPSIGNAL`, then
  `SIGTERM`. `-t/--time` overrides the stop timeout; wait for exit, then
  force-kill only after timeout expiry.
- Missing or already stopped targets are reported explicitly; successful stop
  records state, exit status where known and an event; owned limits and port
  rules are reconciled on removal only.

### `harry rm [-f|--force] [-v|--volumes] JAIL...` and `harry jail prune [OPTIONS]`

- `rm` removes one or more jails; a running jail requires `-f/--force`. It
  releases ports, addresses, mounts, limits and owned clone resources, and
  `-v/--volumes` removes only anonymous volumes not referenced by another jail.
- `jail prune` removes stopped/created eligible jails; `-f/--force` skips
  confirmation, non-TTY without force refuses, and filters follow the shared
  filter validation. In-use resources are never removed; per-item failures are
  reported.

### `harry cp [OPTIONS] JAIL:SRC_PATH DEST_PATH|-` and `harry cp [OPTIONS] SRC_PATH|- JAIL:DEST_PATH`

Copies files and directories between host and a running or stopped jail,
supporting `-a/--archive`, `-L/--follow-link` and `-q/--quiet`. Malformed
`jail:path` syntax, traversal, escaping symlinks and special files fail before
partial copy where possible. Missing sources, permission failures and per-path
errors are explicit; copied modes/ownership follow the selected options and
profile safety rules.

### `harry attach [OPTIONS] JAIL`

Attaches local standard input/output/error to a running jail. Supports
`--detach-keys`, `--no-stdin` and `--sig-proxy` (enabled by default). A missing
or non-running jail fails before stream takeover; detach keys stop attachment
without killing the jail; closed stdin/signals propagate as documented.

### `harry top JAIL [ps OPTIONS]`

Runs process listing inside the jail through the adapter and forwards only
validated process-list options as a plain table. A stopped/missing jail fails;
host processes never appear; this command is not a structured-output surface.

### `harry wait JAIL...`

Blocks until each jail exits and prints recorded exit codes in argument order.
An already stopped/exited jail returns its recorded code immediately; a created
jail that never ran has no exit code and fails explicitly; missing jails fail
before waiting; interruption exits non-zero without dropping state.

## 👁️ Observability and Structured Commands

### `harry logs [OPTIONS] JAIL`

Reads captured jail output. Options: `-f/--follow`, `-n/--tail`, `--since`,
`--until`, `-t/--timestamps`, `--details`. Invalid time bounds/options fail
before streaming; a missing jail fails explicitly, an existing jail with no
captured output returns an empty success result, and follow terminates on jail
removal/stream end.

### `harry stats [OPTIONS] [JAIL...]`

Reports CPU, memory and process usage for running jails (or all with `-a`).
Supports `--no-stream`, `--no-trunc` and the shared format contract; no
argument selects running jails. Unavailable host statistics are explicit, not
zero-filled or invented.

### `harry system events` / `harry events [OPTIONS]`

Reads the append-only event log with `-f/--filter`, `--since`, `--until` and
shared formatting. Matching events are ordered by append order; malformed or
truncated log data stops/errs explicitly naming the source.

### `harry system df [OPTIONS]` and `harry system info [OPTIONS]`

`df` reports disk usage by images, jails and volumes; `info` reports
host/runtime version and available capabilities. Both support shared formatting
and explicit unavailable sections when optional host facts cannot be queried.

### `harry system prune [OPTIONS]`

Removes eligible unused images, stopped jails and with `--volumes` unused
anonymous volumes; `-a/--all`, `--filter`, `-f/--force` follow confirmation
and selection rules. Running jails, in-use resources and unreferenced named
volumes are protected; reclaimed and failed items are reported per item.

### `harry volume create|inspect|ls|rm|prune`

- `create [OPTIONS] [VOLUME]` creates a named volume; duplicate/invalid names
  fail before mutation.
- `inspect` and `ls` use the shared format contract and expose usage/reference
  state where available; `rm` rejects in-use volumes; `prune` removes unused
  anonymous volumes by default and unused named volumes with `-a/--all`, with
  confirmation/force rules and in-use protection.

### `harry inspect [OPTIONS] NAME|ID [NAME|ID...]`

Resolves jail, image or volume targets in argument order and reports the shared
structured record: `-f/--format` selects table, JSON or Go template and
`-s/--size` adds jail filesystem sizes. `harry jail inspect` and
`harry image inspect` are grouped equivalents with the same validation, ordering
and redaction rules; missing or ambiguous targets fail explicitly.

### `harry port [OPTIONS] JAIL [PRIVATE_PORT[/PROTO]]`

Lists persisted port mappings for a jail (optionally filtered by private port
and protocol) through the shared formatter, including host address/port,
private port and protocol. A missing jail or unknown private port fails
explicitly; the command is read-only and never changes `pf(4)` state.

### `harry image prune [OPTIONS]`

Removes unused local images; `-a/--all` includes unused images that are not
just dangling, `--filter` and `-f/--force` follow shared filter/confirmation
rules. Images referenced by a jail or dependent layer are protected; reclaimed
capacity and per-item failures are reported.

## 🖼️ Jail-to-Image and Limit Commands

### `harry commit [OPTIONS] JAIL [REPOSITORY[:TAG]]`

Creates a new immutable image layer from a jail's filesystem state, inheriting
the Phase 2 identity/history model. Supports `-a/--author`, repeatable
`-c/--change` (metadata directives only), `-m/--message` and `-p/--pause`.
Invalid/file-mutating change instructions fail before publication; failure
leaves the source jail and existing tags unchanged.

### `harry diff [OPTIONS] JAIL`

Reports added, changed and deleted paths relative to the jail's image snapshot
without mutating the jail; `--format` selects table, JSON or Go template and
unavailable parent/layer snapshots are reported explicitly.

### `harry export [-o|--output FILE] JAIL`

Exports the jail root filesystem as a normalized safe tar stream/file. Mounted
volumes and runtime virtual filesystems are excluded; read errors or write
failures fail non-zero; `-o` does not leave a partial claimed-success artefact.

### `harry import [OPTIONS] FILE|- [REPOSITORY[:TAG]]`

Imports only a local tar file or stdin (remote URL is Phase 5 and rejected in
Phase 3). Supports `-c/--change` (metadata subset) and `-m/--message`; unsafe
paths, escaping links, special files, malformed/unsupported/oversized archives
fail before image/tag publication.

### `harry update [OPTIONS] JAIL...`

Updates limits and stored configuration on running jails with `--cpus`,
`--cpuset-cpus`, `-m/--memory`, `--memory-swap`, `--pids-limit`, `--restart`.
All supplied values validate before any mutation; failure preserves prior
applied values and records the failure; removed/changed limits are reconciled
on removal. `--restart` updates the persisted validated restart policy; it does
not create an automatic restart process in Phase 3.

### `harry build` additions

Keeps every Phase 2 flag and adds `-q/--quiet` plus
`--progress auto|plain|tty|rawjson`. Stream, mode and output semantics are fixed
in [progress.md](./progress.md).

## 🔐 Safety Rules

- Invalid mount paths, unsupported bind propagation modes, automatic host
  ownership requests, unknown volume references and duplicate/conflicting
  destination mounts fail before jail mutation.
- Structured output and progress output failures never mask a successful
  mutation; mutation failures always exit non-zero and leave recoverable state
  and events.
- `--volumes-from` resolves existing source jails; explicit target mounts
  override inherited mounts, duplicate inherited targets fail unless identical,
  and shared volumes remain protected while any jail references them.

# 🚦 Lifecycle Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md`

## 🎯 State Model

```text
(no record) --create--> created --start--> running --stop--> stopped/exited
                              |                |
                              |                +--pause--> paused --unpause--> running
                              |                +--kill(signal)--> stopping/failed
                              +--rename--> created (same resources)
stopped/created --rm|prune--> removed
```

- `created`: root clone and persisted configuration exist; jail is not running.
- `running`: host jail is running with limits, mounts, ports and address applied.
- `paused`: all jail processes suspended; resources/mounts remain intact.
- `stopped`/`exited`: host jail not running; recorded exit code where known.
- `error`/`partial`: interrupted/failed operation needing reconciliation.
- All transitions run under the state lock after reconciling `jls`/ZFS host
  facts; every transition records an event. A command never reports success
  when host cleanup or state persistence failed.

## 🛠️ Command Semantics

| Command | Allowed input state | Result and guarantees |
| :--- | :--- | :--- |
| `create IMAGE [COMMAND...]` | no conflicting name | Creates stopped jail, clone, config, mounts, limits and port rules; validates image/runtime/mount/limit inputs before clone; prints ID/name. |
| `start JAIL...` | created/stopped, not running | Applies saved config, mounts, limits and rules, starts jail, reports per-target result; failure rolls back partial start. |
| `restart JAIL...` | running/stopped/created | Stops using effective signal/timeout (if running), starts with persisted configuration; reports per-target state. |
| `rename JAIL NEW_NAME` | any persisted jail | Atomic unique-name update across state and host jail name; failure preserves old name; no stale alias. |
| `pause JAIL...` | running | Suspends processes; rejects stopped/paused/missing; mounts/limits untouched. |
| `unpause JAIL...` | paused | Resumes processes; rejects other states; mounts/limits untouched. |
| `kill [-s SIGNAL] JAIL...` | running | Validates signal; sends to active jail; reports per-target failures; no partial signal on invalid input. |
| `stop [-s SIGNAL] [-t SECONDS] JAIL...` | running | Signal precedence explicit flag > image `STOPSIGNAL` > `SIGTERM`; waits timeout then force-kills; records state/event. |
| `wait JAIL...` | any existing | Prints recorded exit codes in argument order; already stopped returns immediately; missing target fails before waiting. |
| `attach JAIL` | running | Attaches stdin/stdout/stderr; supports detach keys/no-stdin/sig-proxy; non-attachable target fails before stream takeover. |
| `cp SRC DST` | running or stopped | Validates `jail:path` form, path normalization/escape, special files and symlink policy; copies files/dirs with archive/follow-link/quiet options; reports per-path errors. |
| `top JAIL [ps options]` | running | Runs process listing inside jail through adapter; validates forwarded options; never includes host processes. |
| `rm [-f] [-v] JAIL...` | any existing | Running requires force; removes jail, clone, mounts, rules/address and limits; `-v` removes only unreferenced anonymous volumes; records events. |
| `jail prune [--filter] [-f]` | stopped/created | Removes selected eligible jails; confirmation in TTY unless force; in-use/running protected; reports per-item result. |

Missing, duplicate, invalid-name, wrong-state and unsupported-option targets
fail explicitly. Multi-target commands report each target and do not silently
skip invalid ones; preflight validation prevents signal/mount/limit mutation for
malformed input.

## 🔔 Signal and Stop Rules

1. Resolve the effective stop signal: command `--signal`, then image metadata
   `STOPSIGNAL`, then `SIGTERM`; values must be supported POSIX names/numbers.
2. Resolve timeout: command `--timeout`/`-t`, then configured default; value is
   a non-negative integer in seconds.
3. Send the signal to the running jail, wait up to the timeout for exit, then
   force-kill if still running and record the final state/event.
4. A missing/already-stopped target is not force-started; report it per target.
   Interruption or wait failure leaves reconcilable state, never silently
   claims stopped.

`kill` does not stop state tracking unless the signal causes exit; if the jail
exits, reconciliation records the exit state. `restart` applies the same signal
and timeout rules before starting again.

## 📁 Copy, Attach and Top Safety

- **cp**: parses exactly one host/jail endpoint per path (`JAIL:PATH` vs host
  path), rejects relative/empty/traversal escapes and special files before
  copying; symlinks follow only with `-L` and never escape the selected root.
  Archive mode preserves mode/ownership where permitted; quiet suppresses
  progress only; failures leave no partial file claimed as complete. Stopped
  jails copy through their dataset mountpoint without starting the jail.
- **attach**: requires a running jail and an interactive stream; `--detach-keys`
  detaches without stopping; `--sig-proxy` forwards signals only when enabled;
  closed stdin/EOF exits attachment cleanly without corrupting jail state.
- **top**: validates `ps` arguments as allowed option/value tokens, runs the
  jailed process list through the adapter, formats table output and never
  executes through a host shell string.

## 🧹 Prune and Cleanup Rules

- `rm` and `jail prune` remove jails only from allowed states; running jails
  need explicit force and eligible stopped jails are selected by filters
  (`until=<time>`, name/state/label where documented).
- Cleanup order: release/mount unmount -> destroy clone -> release address/port
  rules -> clear limit records -> remove log/config/state -> append event.
  Failures are joined and reported; partial resources stay recoverable by the
  next reconcile/preflight.
- Volumes referenced by any remaining jail (including `--volumes-from`) are
  protected; only `rm -v` removes unreferenced anonymous volumes; named volume
  removal belongs to the volume contract's explicit `rm`/`prune`.

## 🧪 Test Obligations

Unit/fake tests cover every state/command row, signal precedence, timeout
force-kill, duplicate/invalid names, path escape/symlink/special copy cases,
attach/stdin failure, top option validation, prune filters/confirmation,
multi-target partial failures and clean rollback. E2E covers create/start/
pause/unpause/rename/kill/stop/wait/top/cp/attach/prune/removal with real
FreeBSD jails and asserts zero residue and event/state accuracy.

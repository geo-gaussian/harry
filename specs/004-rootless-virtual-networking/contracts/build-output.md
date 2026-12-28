# 📣 Contract: Live Build RUN Output

**Feature**: `004-rootless-virtual-networking` |
**Spec**: [spec.md](../spec.md) |
**Plan**: [plan.md](../plan.md)

## 🔌 Helper Stream Boundary

`build.run` streams the build-jail command's stdout and stderr through the
existing typed `StreamFrame` protocol using `stdout` and `stderr` channels.
Chunks decode to at most 32768 bytes, sequence numbers are ordered per channel
and each channel ends with an explicit EOF; the final response carries the exit
status after both channels finish. The helper forwards raw stream chunks only
to the owning client, never writes payload to `audit.jsonl`, journals, state,
events or logs, and cancels the command/jail/cleanup on cancellation or client
disconnect. Existing FR-177 build cleanup and journal semantics apply.

The CLI owns line assembly, redaction, sanitisation, bounding and rendering. A
line can span multiple stream frames; ordering is preserved within each
channel, and arrival order between stdout and stderr is preserved by the
client. Cache hits and skipped steps start no build jail and emit no `RUN`
output records.

## 🎛️ CLI and Progress Modes

`harry build` accepts boolean `--keep-run-output` (default false) with its
existing `--progress auto|plain|tty|rawjson` and `--quiet`/`-q` flags. The flag
is validated before build mutation; `--quiet` takes precedence over both
`--progress` and `--keep-run-output`.

| Mode | Live `RUN` output behaviour |
| :--- | :--- |
| `auto` on terminal / `tty` | Dynamic active-step view with a bounded rolling tail of at most 8 lines; successful `RUN` output is cleared/collapsed when the step completes; failed `RUN` output is always retained as a bounded tail regardless of flags. `--keep-run-output` commits streamed lines to terminal scrollback permanently instead of clearing successful output. |
| `plain` and non-terminal `auto` | Redacted, sanitised output lines stream progressively on the progress stream between step records in arrival order; no ANSI escapes; `--keep-run-output` has no additional effect because lines are already retained. |
| `rawjson` | Newline-delimited JSON `log` records stream alongside existing progress records; no human text on stdout; `--keep-run-output` has no additional effect. |
| `--quiet` / `-q` | No live `RUN` output, progress or warnings; only final image identity/digest on success; errors stay on stderr with bounded redacted failure detail; takes precedence over `--keep-run-output` and `--progress`. |

`--keep-run-output` is terminal scrollback retention only. It never creates a
file, state field, event, image history/metadata/cache entry or helper audit
record.

## 📜 Raw JSON Log Records

Each output line is emitted as a valid NDJSON record with these fields:

```json
{"type":"log","step":4,"total":5,"stream":"stdout","data":"installing packages","truncated":false}
```

- `type` is `log`; `step` is 1-based; `total` is the planned step count.
- `stream` is `stdout` or `stderr`.
- `data` is redacted, sanitised line text without the line terminator, bounded
  to 4096 bytes on a UTF-8 boundary; `truncated` is present as `true` when the
  line was bounded and may be omitted or false otherwise.
- Existing plan/cache/step/warning/result record formats remain compatible;
  log records are emitted before the step completion record for that step.
- Invalid UTF-8 bytes are replaced; trailing CR in CRLF is removed; remaining
  ANSI/VT escape sequences and unsafe C0/DEL control characters are replaced
  with spaces (tabs may be expanded); line breaks are normalised to `\n` and an
  unterminated final line is flushed at EOF. Raw terminal escape sequences from
  build output are never written to the terminal.

## 🔒 Redaction, Bounds and Failure Handling

- Every non-empty image `ENV` value is replaced with `***` before sanitisation,
  truncation, terminal writing or raw JSON emission, including values split
  across stream chunks or line boundaries. No partial secret prefix or suffix
  may be emitted.
- Per-line output is bounded to 4096 bytes; the TTY tail is bounded to 8
  lines; in-memory buffers are bounded independently of total command output.
  The final error retains existing bounded redacted failure detail (including
  bounded stderr) without duplicating unbounded output.
- Failed `RUN` output is always retained on the active stream/progress view:
  at least the bounded tail in dynamic TTY mode and all emitted line records
  in `plain`/`rawjson`; `--keep-run-output` additionally commits all emitted
  lines to TTY scrollback. Success clears only the ephemeral dynamic tail.
- Closed stdout, write errors, helper disconnect, cancellation or command
  failure must not mask build state: report the error, cancel the helper
  run, restore the resolver and clean the build jail, address lease and working
  dataset as required by existing build lifecycle and FR-177.
- Output is transient only: it is never written to `jails.json`, `builds.json`,
  `events.jsonl`, image metadata/history/cache, helper state/audit/journals or
  any build log file.

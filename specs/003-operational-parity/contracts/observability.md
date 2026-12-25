# 👁️ Observability Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md`

## 🎯 No-Daemon Model

All observability is synchronous CLI work: logs are captured into per-jail
files during jail execution, events are appended to `events.jsonl`, and
`stats`/`system df`/`system info` query host facts through the runner adapter.
No daemon, timer, background goroutine or hidden service is required or
created. Query failures degrade explicitly; missing data is never fabricated.

## 📜 Log Contract

### Capture

- Every jail captures workload standard output and standard error to
  `<log_dir>/logs/<jail-id>.log` in arrival order with stream/timestamp metadata
  where available, while preserving attached terminal streams. Capture starts
  when the jail starts and stops on exit. Logs survive `stop`/exited states
  until jail removal.
- Log metadata (path, byte size, truncation/rotation marker, timestamps) is
  recorded in jail/state and exposed by inspection; capture never exposes
  secrets beyond workload output and obeys existing redaction rules for CLI
  errors/events.
- Missing log directory creation failures fail jail start before declaring
  running; write failures are recorded/reported without silently losing status.

### `harry logs [OPTIONS] JAIL`

- Default prints all available captured output from the beginning; `-f/--follow`
  streams new lines until the stream ends or the jail is removed, with
  cancellation exiting cleanly.
- `-n/--tail N` selects the last N lines (default `all`, accepting a
  non-negative integer or `all`); `--since`/`--until` accept RFC3339 or relative
  durations and select by log-record timestamp; `-t/--timestamps` prefixes
  timestamps; `--details` includes allowed metadata. Invalid values fail before
  reading; a missing jail fails explicitly, while an existing jail with no
  captured output prints an empty result successfully; a truncated or rotated
  file is reported explicitly.
- Output is newline-oriented text on stdout; read/follow/write failures exit
  non-zero. Follow mode must not busy-loop or retain a process after exit.

## 📊 Statistics Contract

### `harry stats [OPTIONS] [JAIL...]`

- No arguments selects running jails; `-a/--all` includes stopped/created/paused
  jails where data is available; named targets preserve argument order and
  missing targets fail explicitly.
- Output records include jail ID, name/state, CPU usage/limit, memory usage/limit,
  process count/limit where the host exposes them; `--no-stream` prints one
  collection then exits; default is a live periodic stream until interrupted.
- `--format` follows the shared structured-output contract; `--no-trunc` keeps
  full values. Unsupported/unavailable host fields show explicit unavailable
  markers (not zero) and do not crash other records. Host-query failures report
  an explicit error and exit non-zero when no primary data can be produced.

## 🗓️ Event Stream Contract

### `harry system events` / `harry events [OPTIONS]`

- Reads `events.jsonl` append-only in order; supports `-f/--filter`, `--since`,
  `--until` and the shared format contract. Malformed or truncated trailing
  records produce an explicit source error on stderr and a non-zero exit after
  valid prior records are reported; valid prior records are not invented or
  silently skipped.
- Event records keep schema v1 (`schema_version`, `timestamp`, `action`,
  `subject`, `outcome`, bounded redacted `detail`). New Phase 3 actions are
  additive; no ENV/secrets/unbounded command output is stored.

## 💾 Host Inspection Contract

### `harry system df [OPTIONS]`

Reports disk usage sections for images, jails, layers/snapshots and volumes
where determinable, using host ZFS/disk queries. Sections include totals and
breakdowns; unavailable host data is marked explicitly. It is read-only and
supports shared formatting. No partial section is reported as a successful full
answer; exit non-zero when the primary query cannot be fulfilled.

### `harry system info [OPTIONS]`

Reports version, FreeBSD release/architecture, runtime mode/capabilities, CPU/
memory capacity and available ZFS/jail/pf/resource-controller facilities.
Reports explicit unavailable markers for missing optional controls, omits
sensitive host details/secrets and supports shared formatting.

### `harry system prune [OPTIONS]`

- Removes eligible stopped jails, unused images and, with `--volumes`, unused
  anonymous volumes; `--all`, `--filter` and `-f/--force` follow confirmation
  rules. Running jails, in-use volumes, referenced images and unreferenced named
  volumes are protected; named volumes require `harry volume prune -a` or
  `harry volume rm`.
- Each resource removal is reported individually with reclaimed totals and
  errors; partial failures leave unrelated resources intact and record events.

## 🧪 Test Obligations

Unit tests use fake runner/log/state seams for formatting options, tail/since/
until bounds, follow cancellation, missing/truncated logs, stats streaming/
no-stream/partial failures, event ordering/malformed lines, df/info unavailable
sections, prune selection/protection and output write failures. E2E exercises
logs after stop/removal, live stats interruption, event stream filters, system
df/info on the guest and prune safety with running jails/in-use volumes.

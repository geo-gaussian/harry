# 📣 Build Progress Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Related**: [cli.md](./cli.md), [format.md](./format.md)

## 🎯 Streams and Ordering

- Normal build progress and warnings go to **stdout**; errors go to **stderr**.
  The final `built <identity>` result remains on stdout in normal mode.
- Progress is emitted live while planning and executing: plan/step start,
  cache decision, warning, completion or failure, then final result. Each event
  precedes execution of the step it describes; cache hit/miss/rebuild decisions
  and skipped/deferred directive warnings are never deferred to the final
  summary only.
- Summaries use existing redacted `SafeSummary`/bounded output rules; `ENV`
  values, secrets and unbounded `RUN` output never appear. Progress emission
  failure is reported explicitly and must not mask build state cleanup.

## 🧾 Record Model

A progress record has:

- `type`: `plan`, `step`, `cache`, `warning` or `result`;
- optional plan `mode` and `source`;
- optional `step` and `total` integers;
- optional `instruction` safe summary;
- optional `cache`: `hit`, `miss` or `rebuild`;
- optional `outcome`: `success`, `failure` or `skipped`;
- optional `line`, `directive` and `phase` for warnings;
- optional bounded `detail` and `message`;
- the final result carries built image `identity` and `digest`.

## 🎛️ Modes and Controls

- `--progress auto` (default): terminal-oriented presentation when stdout is a
  terminal, otherwise line-oriented `plain` output.
- `--progress plain`: deterministic line-oriented plain text such as
  `[2/4] COPY app.conf (cache miss)` and live warnings; suitable for logs and
  non-terminal pipes.
- `--progress tty`: terminal-oriented presentation while stdout is a terminal;
  when stdout is not a terminal it falls back to the same plain line output
  without ANSI control sequences.
- `--progress rawjson`: emits one JSON object per line (newline-delimited JSON)
  for every progress, warning, step and result record; stdout contains no human
  preamble or trailing prose and each line is independently parseable JSON.
- `--quiet`/`-q` suppresses progress, selection and warning output; on success
  stdout contains only the final image identity/digest result line; errors
  remain on stderr. `--quiet` takes precedence if combined with `--progress`.
- Any `--progress` value outside `auto|plain|tty|rawjson` fails non-zero before
  any host/state mutation. Closed stdout or write failure is reported
  explicitly; build cleanup and reconciliation still run.

## 🧪 Raw JSON Sequence Example

```json
{"type":"plan","mode":"docker","source":"Jailfile"}
{"type":"cache","step":1,"total":3,"instruction":"ENV <redacted>","cache":"hit"}
{"type":"step","step":2,"total":3,"instruction":"COPY app.conf","cache":"miss","outcome":"success"}
{"type":"result","identity":"demo:latest@sha256:...","digest":"sha256:..."}
```

Warning records use the same shape with `type: "warning"` and optional `line`,
`directive`, `phase` and `message`. After Phase 3 supports the formerly deferred
`VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` directives, no recognized standalone
directive emits a skip warning; existing modifier warnings and any future
deferred directive use this record. Errors remain diagnostic text on stderr and
make the process exit non-zero; raw JSON on stdout is never mixed with human
progress prose.

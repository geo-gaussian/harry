# 🖥️ Structured Output Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Related**: [cli.md](./cli.md)

## 🎯 Scope and Stream Rules

Every Phase 3 object listing, inspection and diff surface (`ps`, `images`,
`image inspect`/`history`, `inspect`/`jail inspect`/`volume inspect`,
`volume ls`, `port`, `stats`, `system events`/`df`/`info` and `diff`)
uses one shared formatter and supports `--format table` (default), `--format
json` and `--format '<Go template>'`. Plain stream/transfer products such as
`logs`, `top`, `cp`, `attach` and `export` are not structured-output surfaces.
Formatting is read-only: invalid formats, unknown fields or output write
failures return non-zero before any mutation or report the output failure
explicitly; they never corrupt state. Listing commands that document
`-q/--quiet` return only the identity/name column.

## 📐 Shared Data Model

- **Jail record**: `id`, `name`, `image`, `state`, `runtime_mode`, `hostname`,
  `address`, `command`, `entrypoint`, `user`, `workdir`, `env` (redacted),
  `labels`, `mounts`, `volumes`, `ports`, `resources` (requested limits),
  `applied_resources` (host-confirmed limits), `restart_policy`, `exit_code`,
  `created_at`, `started_at`, `finished_at`.
- **Image record**: `id`, `identity`, `repository`, `tag`, `digest`, `kind`,
  `base_image`, `layers`, `size_bytes`, `architecture`, `release`, `source_url`,
  `checksum`, `created_at`, `config` including `env` display, `expose`,
  `workdir`, `user`, `shell`, `entrypoint`, `cmd`, `labels`, `maintainer`,
  `stop_signal`, `healthcheck`, `healthcheck_cleared` and `volumes`.
- **Volume record**: `name`, `id`, `driver`, `dataset`, `mountpoint`,
  `options`, `size_bytes`, `anonymous`, `labels`, `scope`, `created_at`, and
  derived `in_use`/reference jail IDs where the command exposes references.
- **History/diff/event/stats records**: image history entries expose layer
  identity, parent, created time, instruction summary and metadata flags; diff
  entries expose `path` and `kind` (`added`, `changed`, `deleted`); events
  expose `schema_version`, `timestamp`, `action`, `subject`, `outcome` and
  bounded redacted `detail`; stats expose jail ID/name, CPU, memory, processes
  and explicit unavailable markers; system df/info expose typed sections with
  availability markers.

## 📤 Format Rules

- **Table**: stable human-readable columns per command; existing Phase 1/2
  table output stays compatible and new columns are additive; no JSON or
  escaped markup; missing values render empty or explicitly unavailable.
- **JSON**: one valid JSON document per invocation. Listings emit an array of
  record objects (empty array when none); inspection commands emit an array in
  argument order (or a single object only where an existing Phase 1/2 contract
  specifies it). Fields use the lowercase JSON names above and explicit
  unavailable markers where applicable.
- **Go template**: templates receive the same record values and field names as
  JSON; `{{.Field}}` and nested fields resolve identically; unknown fields,
  invalid templates or execution errors fail non-zero before mutation or output
  completion; table defaults apply when no `--format` is supplied.
- **Redaction**: `env` values, secrets and command output secrets are masked
  consistently in all modes; JSON and template fields never expose secret
  values in error text.
- **Ordering**: multi-target inspections preserve argument order; listings use
  deterministic sorted order unless the command contract specifies otherwise;
  missing/failing targets are represented as explicit errors or per-target
  error objects according to the command contract.

## 🧪 Examples

JSON listing shape:

```json
[
  {
    "id": "a1b2c3d4e5",
    "name": "web",
    "state": "running",
    "image": "demo:latest",
    "resources": {
      "cpus": "1",
      "memory": "256m"
    },
    "applied_resources": {
      "cpus": "1",
      "memory": "256m"
    }
  }
]
```

Template example for the same record: `{{.name}} {{.state}} {{.resources.memory}}`.
Invalid input example: `--format '{{.missing}}'` fails non-zero before any
listed command mutates state.

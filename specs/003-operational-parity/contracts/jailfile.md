# 🧾 Jailfile Runtime-Directive Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: [../spec.md](../spec.md) | **Plan**: [../plan.md](../plan.md) | **Data model**: [../data-model.md](../data-model.md) | **Related**: [cli.md](./cli.md), [state.md](./state.md), [progress.md](./progress.md)

## 🎯 Scope and Relationship to Phase 2

The Phase 2 Jailfile contract (`specs/002-declarative-builds/contracts/jailfile.md`)
remains the historical base for discovery, profiles, grammar, validation,
rendering and deferred-syntax rules. Phase 3 adds the supported standalone
runtime directives **`VOLUME`**, **`STOPSIGNAL`** and **`HEALTHCHECK`** in both
Docker and BSD profiles. Phase 2's warning-and-skip policy for those three
directives is replaced by validation, metadata recording, inheritance and cache
identity in this contract; structural Phase 6 syntax still fails naming its
owning phase.

## 📐 Grammar

### `VOLUME`

Accepted forms:

```dockerfile
VOLUME /data
VOLUME /data /var/lib/app
VOLUME ["/data", "/var/lib/app"]
```

- Paths are absolute, normalized slash-separated jail paths; relative paths,
  empty paths, the root `/` target, escape expressions and traversals are
  rejected with line, directive and reason.
- Multiple paths and JSON array forms are equivalent; normalized paths are
  de-duplicated while preserving first-declaration order.
- `VOLUME` adds to inherited image volume metadata (cumulative); it does not
  remove earlier declarations.

### `STOPSIGNAL`

```dockerfile
STOPSIGNAL SIGTERM
STOPSIGNAL 15
```

- Accepts a valid POSIX signal name, case-insensitive with optional `SIG`
  prefix, or a supported positive signal number.
- Canonical output stores names as uppercase `SIG`-prefixed names and numbers
  as canonical decimal strings; unknown names, zero/negative/out-of-range
  numbers, shell fragments and extra tokens fail before host mutation.
- Last definition wins for the image and child images; an invalid later
  instruction fails the whole build/parse rather than retaining an earlier
  value.

### `HEALTHCHECK`

```dockerfile
HEALTHCHECK --interval=30s --timeout=5s --start-period=0s --retries=3 CMD /usr/local/bin/check
HEALTHCHECK CMD ["/usr/local/bin/check", "--quiet"]
HEALTHCHECK NONE
```

- Options use `--name=value` or `--name value`: `--interval` (default `30s`),
  `--timeout` (default `30s`), `--start-period` (default `0s`) and `--retries`
  (default `3`). Durations use Go duration syntax (`ns`, `us`, `ms`, `s`, `m`,
  `h`), must parse without overflow, and are bounded by parser limits:
  `--interval` and `--timeout` must be positive, `--start-period` non-negative
  and `--retries` a non-negative integer. Unknown options, duplicate conflicting
  options and missing values fail with line/directive/reason.
- `CMD` accepts shell form (command string executed through image shell rules)
  or a non-empty JSON argv array (exec form); both normalize into stored
  command form/arguments. Empty commands or malformed JSON fail.
- `NONE` takes no options or command, clears inherited healthcheck metadata and
  records `healthcheck_cleared: true`; a later valid `HEALTHCHECK` replaces the
  cleared/previous definition with `healthcheck_cleared: false`.

## 🔁 Metadata, Inheritance and Inspection

- A successful parse produces validated metadata values without executing the
  healthcheck command or creating any background process.
- `VOLUME` metadata is cumulative across base/child images; `STOPSIGNAL` and
  `HEALTHCHECK` use last-definition-wins inheritance, with `HEALTHCHECK NONE`
  clearing inherited metadata. Child image inspection and `history` expose the
  normalized values; secrets/ENV values remain redacted.
- Image state persists these fields in `ImageConfig` (`volumes`, `stop_signal`,
  `healthcheck`, `healthcheck_cleared`) per [state.md](./state.md); `harry inspect`,
  `harry volume`, jail creation and `harry stop`/`restart` consume the normalized
  values as defined in the volumes/lifecycle contracts. Inspection exposes the
  active healthcheck or its explicit cleared state.
- `VOLUME` application to jails follows explicit mount > `--volumes-from` >
  image-volume precedence; declared paths without explicit mounts receive
  anonymous managed volumes. No host bind path or host ownership change is
  implied by `VOLUME`.

## 🧮 Validation, Errors and Cache Identity

- Parsing/validation finishes before any build host mutation or state write;
  malformed directives fail with original source line, directive name and
  specific reason. Unknown directives remain errors; unsupported Phase 6
  structural syntax fails naming Phase 6 rather than being treated as a
  Phase 3 warning.
- Normalized directive values (`VOLUME` ordered list, canonical `STOPSIGNAL`,
  normalized healthcheck command/form/options/cleared state) participate in
  the canonical layer hash/cache identity alongside existing instruction,
  modifier, profile and skipped-directive inputs. Changing a directive or
  clearing a healthcheck invalidates dependent layers.
- Layers built under Phase 2 where these directives were skipped MUST NOT be
  silently reused as supported directive layers; hashing/classification must
  distinguish supported metadata from the historical skipped state.
- `history`/build output uses safe, redacted directive summaries; no literal
  secret or raw ENV value is exposed. Build progress warnings for these three
  Phase 3 directives are removed once supported; after Phase 3 no recognized
  standalone directive remains skipped, so the warning channel is retained for
  future deferred syntax and existing build/modifier warnings.

## 🔒 Profile Compatibility

- Docker and BSD profiles accept the same directive grammar and inheritance.
  No BSD-only extension is introduced by Phase 3 for these directives; future
  extensions remain phase-gated.
- Compatibility documentation rows for `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK`
  move from `Planned` only when parser, metadata, cache and E2E evidence exist;
  the README badge and `make check-docker-compat` stay consistent.
- Deferred Phase 6 syntax (remote/Git `ADD`, `xz`/`zstd`, `ARG`, heredocs,
  `RUN --mount`/`--network`, multi-stage forms and other documented forms)
  continues to fail structurally before host mutation.

## 🧪 Test Obligations

- Table-driven parser/validator tests for all accepted/rejected forms, option
  values/defaults/bounds, JSON quoting/escaping, line-number errors and both
  profiles.
- Metadata inheritance tests including cumulative `VOLUME`, last-wins
  `STOPSIGNAL`, `HEALTHCHECK` replacement and `NONE` clearing; inspection and
  history redaction tests.
- Cache/hash vectors proving directive changes invalidate layers and Phase 2
  skipped-directive layers are not reused as supported metadata.
- Failure/no-mutation tests plus E2E build/inspect/run/stop coverage on FreeBSD
  14.5 `amd64`/`arm64`, including `VOLUME` mount integration, `STOPSIGNAL`
  stop observation and report-only `HEALTHCHECK` inspection.

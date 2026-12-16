# 📄 Jailfile Contract: Phase 2 — Discovery, Grammar and Profiles

**Feature**: `002-declarative-builds` |
**Spec**: [../spec.md](../spec.md) |
**Plan**: [../plan.md](../plan.md) |
**Data model**: [../data-model.md](../data-model.md)

## 🎯 Scope

This contract fixes build-file selection, case-insensitive deterministic
ordering, Docker/BSD profile classification, supported instruction grammar,
modifier semantics, deferred warning/failure classification, archive handling,
profile differences and runtime command composition. Parser and profile logic
are pure packages; no host command runs during discovery or parsing.

## 🧭 Build-File Discovery and Mode Selection

**Precedence**: explicit `-f/--file` > auto-discovery in fixed logical order
`Jailfile` > `Potfile` > `Potionfile` > `Dockerfile`.

- `-f` resolves relative to the process working directory (or as an absolute
  path), must name a readable regular file, and never falls back if missing.
- Without `-f`, scan the build-context directory once; collect regular files
  matching each logical name case-insensitively. Matching uses ASCII case
  folding over raw filename bytes and never locale data.
- Within a logical-name group, exact canonical spelling wins; remaining
  candidates are sorted byte-wise lexicographically. Filesystem enumeration
  order is never used. Multiple case variants produce a warning naming every
  match and the chosen file.
- If no candidate exists, fail listing the search order. The selected path and
  resolved mode are reported for every build (`using <path> (<mode> mode)`).
- `hp init` treats any case-insensitive `Jailfile` variant as an existing file.

**Mode classification** (ASCII-folded basename):

| Basename / suffix | Mode |
| :--- | :--- |
| exact `dockerfile` | strict Docker |
| suffix `.docker`, `.dockerfiles`, `.dockerfile` | strict Docker |
| exact `jailfile`, `potfile`, `potionfile` | BSD |
| suffix `.jail`, `.pot`, `.potion`, `.jailfile`, `.potfile`, `.potionfile` | BSD |
| any other name or extension | BSD |
| `--strict-docker-mode` / `--strict-bsd-mode` | Explicit override; mutually exclusive; rejected together before file read or mutation |

The selected mode/profile is carried through validation, copy/archive handling,
layer hashing, cache lookup, warnings and events.

## 📖 Grammar and Supported Instructions

- UTF-8 input, line-oriented, blank lines and `#` comments ignored; supported
  parser directives `# syntax=` and `# check=` are comments. Instruction names
  are handled case-insensitively. Default backslash continuation is supported;
  unsupported `# escape=` syntax fails as Phase 6. Each parsed instruction keeps
  its original source line and normalised form.
- Supported instructions: `FROM`, `RUN`, `COPY`, `ADD`, `ENV`, `EXPOSE`,
  `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`, `ENTRYPOINT`, `CMD`.
- `FROM` must be the single first executable instruction and name an existing
  local image by `repository:tag`. Multiple `FROM`s, `AS` stages and multi-stage
  builds fail naming Phase 6.
- `RUN` accepts shell form (executed through image `SHELL` or `/bin/sh -c` by
  default inside the build jail) and JSON array exec form (arguments passed
  separately). Empty commands fail. Heredocs, `--mount`/`--network` fail Phase 6.
- `COPY` accepts one or more relative sources and one destination (absolute or
  relative to current `WORKDIR`); sources resolve within the context.
  `ADD` accepts local context sources with content-detected auto-extraction of
  uncompressed tar, gzip tar or bzip2 tar archives; plain/unrecognised files copy
  like `COPY`; detected xz/zstd tar, remote/Git sources and `--unpack` fail
  Phase 6. JSON source forms and wildcard source patterns are Phase 6 deferred.
- `ENV` accepts `KEY=value` and `KEY value` with valid variable names; later
  assignments override earlier; cumulative env applies to later `RUN` and is
  stored in metadata. Builder-side `$VAR`/`${VAR}` substitution in instructions
  where Docker performs it fails Phase 6; shell-form `RUN`/`CMD`/`ENTRYPOINT`
  retain `$` for the jail shell.
- `EXPOSE` accepts one or more `port[/tcp|udp]` (default tcp) with valid port;
  metadata only, never publishes ports.
- `SHELL` accepts a non-empty JSON array of executable/arguments; overrides
  `/bin/sh -c` for subsequent shell-form `RUN`/`ENTRYPOINT`/`CMD`; exec forms
  unaffected; missing executable fails the step.
- `WORKDIR` accepts an absolute path or relative to current workdir (default
  `/`), creates the directory in the step when missing, sets cwd for later
  `RUN` and relative `COPY`/`ADD` destinations, and stores runtime cwd.
- `USER` accepts `user[:group]` names or numeric IDs; names resolve against the
  image `/etc/passwd` and `/etc/group`, numeric IDs follow Docker omitted-group
  rules; applies to later `RUN` and runtime and stores resolved IDs in metadata.
- `LABEL` accepts Docker-style key/value pairs with quoting/escaping, multiple
  pairs and last-value-wins; stores labels in metadata without runtime effect.
  `MAINTAINER` accepts the deprecated author string and stores metadata.
- `ENTRYPOINT`/`CMD` accept JSON array and shell-string forms and follow the
  composition matrix below; only the last of each in a file takes effect.
- Unknown instructions, wrong argument counts, malformed JSON arrays, malformed
  `LABEL`/`MAINTAINER` values and unknown modifiers always fail with line and
  reason before any state/host mutation.

## 🧩 Runtime Command Composition

Where the matrix writes `/bin/sh -c`, use the image `SHELL` when configured.

| `ENTRYPOINT` | `CMD` | Effective command with no runtime arguments |
| :--- | :--- | :--- |
| none | none | error: no command to run |
| none | exec `["exec_cmd", "p1_cmd"]` | `exec_cmd p1_cmd` |
| none | shell `exec_cmd p1_cmd` | `SHELL -c "exec_cmd p1_cmd"` |
| exec `["exec_entry", "p1_entry"]` | none | `exec_entry p1_entry` |
| exec `["exec_entry", "p1_entry"]` | exec `["exec_cmd", "p1_cmd"]` | `exec_entry p1_entry exec_cmd p1_cmd` |
| exec `["exec_entry", "p1_entry"]` | shell `exec_cmd p1_cmd` | `exec_entry p1_entry` followed by the `SHELL -c` argument as Docker specifies |
| shell `exec_entry p1_entry` | none or any form | `SHELL -c "exec_entry p1_entry"`; `CMD` and runtime arguments are ignored |

- Exec-form `ENTRYPOINT`: runtime arguments replace `CMD` and are appended to
  `ENTRYPOINT`.
- No `ENTRYPOINT`: runtime arguments replace `CMD` and execute as an exec-form
  command without an implicit shell.
- Shell-form `ENTRYPOINT`: ignores `CMD` and runtime arguments.
- Child `ENTRYPOINT` resets inherited `CMD`; both must be defined in the child
  to coexist.
- `SHELL` affects all shell-form instructions and never executes exec forms.
- An image with no `ENTRYPOINT`, `CMD` or runtime command fails `hp run` with a
  clear no-command error before creating a jail.

## 🏷️ Modifiers (`COPY`/`ADD` only)

| Modifier | Phase 2 semantics |
| :--- | :--- |
| `--chown=user[:group]` | Resolves names/numeric IDs per Docker rules against image databases; defaults omitted group by Docker rules; invalid/unresolved user/group fails the step with cleanup. |
| `--chmod=<octal|symbolic>` | Accepts Docker octal and symbolic forms in both profiles; applies to selected output files/directories; invalid mode fails validation; symlink targets not followed. |
| `--exclude=pattern` | Repeatable `filepath.Match` patterns; matching selected context paths are omitted even if matched by a source; excluded paths never affect the layer hash; invalid pattern fails validation. |

Unknown/unsupported modifiers (`--link`, `--unpack`, any other) fail before host
mutation naming Phase 6 where applicable. Default ownership of copied/extracted
content is `root:root`; local ordinary permission bits are preserved; profile
special-bit rules apply below.

## 🛡️ Docker and BSD Profiles

The grammar, matching, runtime composition, warning policy and supported
feature set are shared. The profile changes only the following documented
behaviours:

| Behaviour | Strict Docker mode | BSD mode |
| :--- | :--- | :--- |
| `COPY`/`ADD` absolute or `..` source paths | Docker normalisation (leading `/`/`..` stripped within context) | Reject with line, source and reason |
| Destination/`WORKDIR` escaping above image root | Docker path-cleaning behaviour | Reject instead of silently normalising |
| Ownership of copied/extracted content | Match Docker documented/verified defaults and `--chown` semantics | Default `root:root`; ignore implicit tar UID/GID; `--chown` is the only ownership override |
| Permissions and special bits | Match Docker permission preservation and `--chmod` semantics | Preserve ordinary rwx/executable bits; strip implicit setuid/setgid with warning; explicit `--chmod` special bits are honoured with warning |
| Archive validation | Baseline reject escaping/absolute entries, special files, corrupt archives | Stricter validation plus decompression size/file-count/path-depth bounds |
| Extension surface | Reject non-Docker syntax | Only mode where future FreeBSD-specific extensions may be added; Phase 2 defines none beyond these rules |

The **superiority rule** is binding on BSD mode: any divergence must be strictly
better in safety, determinism, transparency, capability or FreeBSD integration;
simplicity alone is never a reason to differ. `--chmod` accepts both octal and
symbolic syntax in both modes; it is not a profile difference.

## 🚦 Deferred Standalone Directives vs Structural Phase 6 Syntax

| Construct | Behaviour |
| :--- | :--- |
| Unknown instruction, malformed argument/JSON/modifier, invalid values, missing/duplicate `FROM` | Hard error with line and reason; no host mutation in both profiles |
| Known deferred standalone `VOLUME`, `STOPSIGNAL`, `HEALTHCHECK` | Warning naming line, directive and owning phase; directive skipped; build continues; final summary warning states the image may differ; skipped classification participates in cache/layer identity |
| Structural/modifier Phase 6 syntax: `ARG`, `ONBUILD`, heredocs, multiple `FROM`/multi-stage/`AS`, `COPY --from`, `RUN --mount`/`--network`, `COPY --link`, remote/Git `ADD`, `xz`/`zstd`, `ADD --unpack`, wildcard/JSON source forms, instruction builder substitution, unsupported modifiers, `# escape=` | Hard error before host mutation naming the owning phase in both profiles; compatibility reference keeps it `Planned` |

Skipped standalone directives never change filesystem content or command output
silently: their warning and summary are always printed and recorded in build
result/events with no ENV/secret values. Structural failures produce no image,
tag, working clone, snapshot or build-jail residue. `LABEL` and `MAINTAINER` are
implemented Phase 2 directives and do not warn as deferred.

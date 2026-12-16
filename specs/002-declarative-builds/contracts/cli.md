# ⌨️ CLI Contract: Phase 2 — Declarative Builds and Layer Caching

**Feature**: `002-declarative-builds` |
**Spec**: [../spec.md](../spec.md) |
**Plan**: [../plan.md](../plan.md) |
**Grammar**: [jailfile.md](./jailfile.md)

## 🎯 Scope

This contract fixes the Phase 2 command surface, flags, output and exit
behaviour. Implemented Phase 1 commands keep their Phase 1 contracts except
where Phase 2 extends them below. Commands not listed remain not-implemented
stubs.

## 🌳 Command Surface

| Command | Purpose | Phase 2 change |
| :--- | :--- | :--- |
| `hp host-setup [OPTIONS]` | Prepare host datasets, loopback, data dir, pf/devfs managed blocks | Adds confirmation, `-y/--yes`, managed block writes |
| `hp init [OPTIONS]` | Scaffold a commented `Jailfile` in the current directory | New command |
| `hp build [OPTIONS] [PATH]` | Build a local image from a Jailfile/Dockerfile | Implemented |
| `hp image build [OPTIONS] [PATH]` | Management-group alias of `hp build` | Implemented, same `RunE`/flags |
| `hp tag SOURCE TARGET` | Create or move a tag alias to an existing image digest | Implemented |
| `hp history IMAGE` | Show ordered base-to-top layer history | Implemented, read-only |
| `hp run [OPTIONS] IMAGE [COMMAND] [ARG...]` | Run a jail from a pulled or built image | Applies built metadata/command composition |
| `hp images` | List pulled and built images | Includes built image rows |
| `hp rmi IMAGE [IMAGE...]` | Remove image tags/unreachable layers | Shared tag/layer rules |

`hp init` has no root requirement (`history` likewise); `host-setup`, `build`,
`tag`, `run`, `rm`, `rmi` retain the Phase 1 root checks.

## ⚙️ Global Flags

Unchanged from Phase 1 (`--config`, `--verbose`); configuration precedence stays
flag > environment > file > default.

## 🛠️ `hp host-setup`

```text
hp host-setup [--dry-run] [--force] [-y|--yes]
```

- `--dry-run` reports checks and exact planned changes, writes nothing, and
  still asks for confirmation on a terminal unless `-y`/`--yes` is given.
- By default, after displaying checks, exact planned changes and warnings, ask
  for explicit interactive confirmation. Declining exits non-zero and changes
  nothing.
- Without a terminal, refuse with no changes unless `-y`/`--yes`; `-y`/`--yes`
  skips every prompt (including dry-run).
- `--force` preserves the Phase 1 dataset-root override; everything else follows
  FR-099–FR-104. The report lists checks, warnings, `change:`/`would change:`
  lines and rollback/backup path where a file changed.
- Writes only delimited managed blocks in `/etc/pf.conf` and `/etc/devfs.rules`
  after the #177 constitution amendment; never rewrites unrelated lines or
  runs arbitrary firewall rules. Backups use one retained
  `<path>.pre-harry-potter` backup before the first change; rollback restores
  it (or removes a file created from absence) on validation/reload failure.

## 🧰 `hp init`

```text
hp init [--force]
```

- Writes the embedded commented starter `Jailfile` in the current working
  directory and explains the next step (`hp build -t <repository>:<tag> .`).
- Refuses to overwrite an existing `Jailfile` or any case-insensitive
  `Jailfile` filename variant unless `--force`; with `--force` replaces it.
- Takes no positional arguments; an argument or missing/unwritable directory
  fails without writing a file. Phase 2 ships only the built-in template.
- Does not require root.

## 🏗️ `hp build` and `hp image build`

```text
hp build [OPTIONS] [PATH] [--] ...
```

`PATH` is the local build-context directory; default `.`. URL and stdin
contexts are rejected before any state/host mutation.

| Flag | Meaning |
| :--- | :--- |
| `-f`, `--file PATH` | Explicit build file, resolved relative to the process working directory; no fallback if missing. |
| `-t`, `--tag REPOSITORY[:TAG]` | Required exactly once; omitted tag normalises to `latest`; untagged or multiple `-t` fails. |
| `--no-cache` | Execute every instruction; see cache semantics in [build.md](./build.md). |
| `--strict-docker-mode` | Force strict Docker profile; mutually exclusive with `--strict-bsd-mode`; overrides filename classification. |
| `--strict-bsd-mode` | Force BSD profile; mutually exclusive with `--strict-docker-mode`; overrides filename classification. |
| `-h`, `--help` | Cobra help. |

Without `-h`, any other registered Docker-compatible flag is rejected when
changed (including `--build-arg`, `--target`, `--platform`, `--secret`,
`--ssh`, `--add-host`, `--cache-from`, `--label`, `--pull`, `--quiet`) before
reading/mutating state. Unknown flags fail via Cobra. Both mode flags together
fail before reading the file or acquiring lock/resources.

Discovery, path/mode reporting and warning policy are in
[jailfile.md](./jailfile.md). Stable output is:

```text
using <selected-path> (<docker|bsd> mode)
warning: line N: <DIRECTIVE> is deferred to Phase <phase> and was skipped
warning: <N> deferred directive(s) were skipped; the resulting image may differ from a Docker build
built <repository:tag@sha256:<64hex>>
```

Only the selection line, relevant warnings and final `built` line are emitted on
standard output; errors go to standard error with line/reason/phase. A build
with no skipped deferred directives omits the summary warning. Errors exit 1.

## 🏷️ `hp tag`

```text
hp tag SOURCE TARGET
```

- `SOURCE` may be a tag or digest reference (built-image references normalise an
  omitted tag to `latest`); it must resolve to one local image.
- `TARGET` is `repository[:tag]`, normalised to `:latest`, validated with the
  Phase 2 image identity rules; creates or moves only the target tag to the
  source digest/layer chain without copying layers.
- Missing/invalid source or target fails clearly with no state change.
  Repeating an identical target tag is idempotent and exits 0.
- Successful output prints the canonical target identity; requires root and
  the state lock.

## 📜 `hp history`

```text
hp history [OPTIONS] IMAGE
```

- Read-only, usable without root, accepts built references (omitted tag →
  `latest`) and pulled image refs; a missing image exits non-zero without state
  change.
- Prints the ordered base-to-top chain with a stable table whose rows include
  the layer identity (`LAYER`) and safe instruction summary (`INSTRUCTION`);
  base image is identified first, then built layers. No `ENV` values, secrets or
  build-context content are printed.

## 🚀 `hp run` changes

Existing Phase 1 flags/output remain. The image argument resolves pulled or
built references (built omitted tag → `latest`). Built image runtime metadata is
applied using the full Docker `ENTRYPOINT`/`CMD` matrix and runtime-argument
rules in [jailfile.md](./jailfile.md): explicit arguments replace `CMD`, append
to exec-form `ENTRYPOINT`, and are ignored by shell-form `ENTRYPOINT`; no
`ENTRYPOINT`, `CMD` or runtime command fails clearly before creating a jail.
`ENV`, `WORKDIR`, `USER`, `SHELL` and `LABEL`/`MAINTAINER` metadata are applied
to the jail as specified; `EXPOSE` never auto-publishes ports.

## 🖼️ `hp images` and `hp rmi`

- `images` keeps its `IDENTITY`, `DIGEST`, `SIZE`, `AGE` table and lists pulled
  and built tag records ordered by identity. Built tag rows show the shared
  digest/size; no layers are copied per tag.
- `rmi` accepts pulled and built references. Removing one tag of a multi-tag
  image removes only that tag record; another tag, jail or dependent built image
  keeps the digest/layers. Removing the last reference refuses with the
  referencing names while a jail or dependent image uses the digest; otherwise
  unreachable layers are removed in dependency order. Output lists removed
  identities as in Phase 1; missing references fail non-zero and change nothing.
- Both retain existing Phase 1 flags rejection; mutating `rmi` requires root and
  the state lock, `images` is read-only.

## 🚪 Exit Codes and Errors

- `0`: success (including idempotent re-run, cache-hit build, no-op host-setup
  second run and `-y` dry-run).
- `1`: validation/runtime/host failure; unknown/malformed build syntax; deferred
  structural Phase 6 syntax; missing file/tag/image; lock contention; declined
  confirmation; non-TTY without `-y`; failed cleanup/validation rollback.
- Errors are explicit, bounded, contain no ENV values or secrets, and occur
  before mutation wherever the specification requires pre-validation. Warnings
  for skipped Phase 3 standalone directives do not change exit code 0 when the
  build otherwise succeeds.

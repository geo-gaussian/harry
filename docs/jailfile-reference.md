# 📄 Jailfile Reference

A `Jailfile` describes the steps used by `harry build` to create a jail image. It
uses Dockerfile syntax for the supported Phase 2 and Phase 3 instruction set
described here, with an optional stricter BSD profile. The [Docker compatibility
reference](docker-compatibility.md) records which Docker features are
`Supported`, `Partial`, `Planned` or `Out of scope`; this page explains how to
write build files using the implemented surface.

## 🔍 Selecting a Build File and Mode

`harry build` selects the build file in this order:

1. the path passed with `-f`/`--file`, resolved relative to the current working
   directory and never falling back if missing;
2. deterministic, case-insensitive discovery in the build context.

Discovery checks logical names in the fixed order `Jailfile`, `Potfile` and
`Dockerfile`. Within a logical-name group, the exact
canonical spelling wins and remaining case variants are ordered byte-wise.
Filesystem directory order is never used. When several case variants match, a
warning names every match and the chosen file. The selected path and mode are
printed for every build:

```text
using Jailfile (bsd mode)
built demo:latest@sha256:...
```

The filename selects the profile:

| Basename or suffix (ASCII case-insensitive) | Profile |
| :--- | :--- |
| `Dockerfile`, `*.docker`, `*.dockerfiles`, `*.dockerfile` | Strict Docker mode |
| `Jailfile`, `Potfile`, `*.jail`, `*.pot`, `*.jailfile`, `*.potfile` | BSD mode |
| Any other name or extension | BSD mode |

`--strict-docker-mode` and `--strict-bsd-mode` override the filename
classification. Passing both flags fails before the build file is read or any
state or host mutation occurs. `harry init` writes the commented starter `Jailfile`
and refuses to overwrite an existing `Jailfile` or case variant unless
`--force` is given.

## 🧱 Syntax Basics

Build files are UTF-8 text processed line by line:

- Blank lines and lines whose first non-whitespace character is `#` are ignored.
- Instruction names are case-insensitive; the canonical spellings below are
  recommended.
- A trailing backslash continues an instruction onto the next line.
- `# syntax=` and `# check=` lines are treated as comments. `# escape=` is
  rejected as Phase 6 syntax.
- `FROM` must be the first executable instruction and appear exactly once.
- Every error reports the line number and reason before any state or host
  mutation. Unknown instructions, malformed arguments, invalid JSON arrays and
  invalid modifier values fail the build.

## 🛠️ Supported Instructions

Phase 2 supports `FROM`, `RUN`, `COPY`, `ADD`, `ENV`, `EXPOSE`, `WORKDIR`,
`USER`, `SHELL`, `LABEL`, `MAINTAINER`, `ENTRYPOINT` and `CMD`. Phase 3 adds
the standalone runtime directives `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` in
both profiles.

### 📥 FROM

`FROM` names one existing local image by `repository:tag`. Pull the base image
first with `harry pull`, for example `harry pull freebsd:14.5-RELEASE`. The reference
is validated as `repository:tag`. Multi-stage builds, multiple `FROM`
instructions and `AS` stages are Phase 6 syntax and fail naming that phase.

```dockerfile
FROM freebsd:14.5-RELEASE
```

### ⚙️ RUN

`RUN` accepts shell form or a JSON array exec form:

```dockerfile
RUN pkg install -y nginx
RUN ["/bin/sh", "-c", "pkg install -y nginx"]
```

Shell-form `RUN` uses the image `SHELL` when one has been set, otherwise
`/bin/sh -c`. Exec-form arguments are passed separately without an implicit
shell. An empty command fails. During a cache-miss step the command runs inside
an ephemeral build jail with temporary resolver and network handling; cache-hit
steps do not start a build jail. Heredocs and `RUN --mount`/`--network` are
Phase 6 syntax.

Each `RUN` step receives a transient build-jail environment beginning with a
copy of the image environment. When `ASSUME_ALWAYS_YES` is not explicitly set,
the build adds `ASSUME_ALWAYS_YES=yes` only to that step's runtime copy so
non-interactive package bootstrap and `RUN pkg install -y ...` work on a
pristine base image in both shell and exec forms. An image
`ENV ASSUME_ALWAYS_YES=...` or a command-level override such as
`RUN env ASSUME_ALWAYS_YES=no pkg ...` is preserved and wins. The transient
`BuildBootstrapContext` records `image_env`, `runtime_env`, `default_applied`,
the explicit override source and step outcome only in memory; the injected
default is never written to image metadata, history, layer cache identity,
state or logs, and cache hits start no build jail.

### 📋 COPY

`COPY` copies one or more sources from the build context to a destination:

```dockerfile
COPY nginx.conf /usr/local/etc/nginx/nginx.conf
COPY --chown=www:www --chmod=640 --exclude=*.tmp app.conf assets/ ./app/
```

- Sources are relative to the build context. The destination is absolute or
  relative to the current `WORKDIR` (default `/`).
- Escaping symlinks, special files and unsafe paths are rejected.
- In BSD mode, absolute and `..` source paths and destinations that escape the
  image root are rejected with the line and reason. Strict Docker mode applies
  Docker path normalisation.
- `--chown`, `--chmod` and repeatable `--exclude` are described below.

### 📦 ADD

`ADD` adds local context files and extracts supported local tar archives. Plain
and unrecognised files are copied like `COPY`. Archives are detected from their
content rather than their filename: uncompressed, gzip and bzip2 tar archives
are extracted into the destination.

```dockerfile
ADD sites.tar.gz /usr/local/www/sites/
ADD --chown=root:wheel --chmod=755 app.tar.bz2 /opt/app/
```

Archive entries are validated before extraction; traversal paths, absolute
entries, escaping links, special files, corrupt archives and over-limit
archives fail with line and reason. Remote and Git sources, `xz` and `zstd`
archives, `--unpack`, wildcard sources and JSON source forms are Phase 6 syntax.

### 🌿 ENV

`ENV` sets environment variables using either the `KEY=value` or `KEY value`
form. Variable names must be valid, later assignments override earlier ones,
and the accumulated environment applies to later shell-form `RUN` steps and is
stored in image metadata. Values are redacted from `harry history` output.

```dockerfile
ENV APP_ENV=production APP_HOME=/app
ENV LOG_LEVEL=info
```

Builder-side `$VAR`/`${VAR}` substitution in instructions is Phase 6 syntax;
shell-form `RUN`, `ENTRYPOINT` and `CMD` keep `$` for the jail shell.

### 🌐 EXPOSE

`EXPOSE` records network ports in image metadata:

```dockerfile
EXPOSE 80/tcp 8080 53/udp
```

Each entry is `port` or `port/tcp`/`port/udp` (default `tcp`) in the range
1–65535. `EXPOSE` is metadata only and never publishes ports; publish a jail
port at runtime with `harry run -p`.

### 📁 WORKDIR

`WORKDIR` sets the working directory for later instructions and for the runtime:

```dockerfile
WORKDIR /app
WORKDIR subdir
```

It accepts an absolute path or a path relative to the current workdir (initial
default `/`), creates the directory in the step when missing, and resolves
relative `COPY`/`ADD` destinations against it. In BSD mode a relative workdir
path may not escape above the image root.

### 👤 USER

`USER` sets the user and optional group for later `RUN` steps and the runtime:

```dockerfile
USER www:www
USER 1000:1000
USER 1000
```

Names are resolved against the image's `/etc/passwd` and `/etc/group`; numeric
IDs follow Docker's omitted-group rules. An unresolved user or group fails the
step with cleanup. Resolved IDs are stored in image metadata. `USER` is not
validated by the parser alone because image databases are only available inside
the image.

### 🐚 SHELL

`SHELL` overrides the default `/bin/sh -c` used by shell-form `RUN`,
`ENTRYPOINT` and `CMD` instructions that follow it:

```dockerfile
SHELL ["/bin/sh", "-c"]
```

The value must be a non-empty JSON array of strings. Exec-form instructions are
unaffected. A missing or unusable executable fails the build step.

### 🏷️ LABEL and MAINTAINER

`LABEL` records metadata as key/value pairs. Both `key=value` pairs and
quoted/escaped values are accepted; multiple pairs on one line are allowed and
the last assignment for a key wins:

```dockerfile
LABEL org.opencontainers.image.title="demo-web"
LABEL maintainer.team=platform role=web
```

`MAINTAINER` is the deprecated author string and is also stored as image
metadata:

```dockerfile
MAINTAINER Example Maintainer <maintainer@example.invalid>
```

Neither directive changes the filesystem or runtime behaviour. Unknown label
keys and malformed values fail with line and reason.

### 🚀 ENTRYPOINT and CMD

`ENTRYPOINT` and `CMD` accept JSON array exec form or shell-string form; only
the last of each in a build file takes effect:

```dockerfile
ENTRYPOINT ["/usr/local/sbin/nginx"]
CMD ["-g", "daemon off;"]
```

```dockerfile
ENTRYPOINT ["/bin/sh", "-c"]
CMD "exec nginx"
```

Exec forms pass arguments separately without a shell. Shell forms use the image
`SHELL` when configured, otherwise `/bin/sh -c`. The composition rules used by
`harry run` are below.

### 💾 VOLUME

`VOLUME` records persistent-volume mount points as absolute, normalised,
slash-separated jail paths. Shell and JSON array forms are equivalent;
duplicates are removed while preserving first-declaration order, and relative
paths, the root `/`, control characters, traversals and builder substitution
fail with line and reason:

```dockerfile
VOLUME /data /var/lib/app
VOLUME ["/logs"]
```

`VOLUME` metadata is cumulative across parent and child images. Declared
directories are created during the build step, and creating or running a jail
from the image applies an anonymous managed volume at each declared path unless
an explicit mount or `--volumes-from` entry overrides that destination.

### 🛑 STOPSIGNAL

`STOPSIGNAL` sets the signal used by `harry stop` and `harry restart` when no
explicit flag overrides it:

```dockerfile
STOPSIGNAL SIGTERM
STOPSIGNAL 15
```

Signal names are case-insensitive with an optional `SIG` prefix and are stored
canonically as uppercase names or decimal numbers. Unknown names, out-of-range
numbers and extra tokens fail with line and reason. The last definition wins
and is inherited by child images.

### 🩺 HEALTHCHECK

`HEALTHCHECK` records the command and timing metadata that inspection reports.
Phase 3 never schedules probes or starts a background health process:

```dockerfile
HEALTHCHECK --interval=30s --timeout=5s --start-period=0s --retries=3 CMD /usr/local/bin/check
HEALTHCHECK CMD ["/usr/local/bin/check", "--quiet"]
HEALTHCHECK NONE
```

`--interval` and `--timeout` default to `30s` and must be positive;
`--start-period` defaults to `0s` and must be non-negative; `--retries`
defaults to `3` and must be a non-negative integer. Durations use Go duration
syntax without overflow. `CMD` accepts shell form or a non-empty JSON argv
array. `HEALTHCHECK NONE` clears inherited healthcheck metadata and records an
explicit cleared state; a later valid `HEALTHCHECK` replaces it. Image
inspection reports active values and explicit clearing in table, JSON and
template output, listing records carry the full metadata in JSON and templates,
and history exposes safe directive summaries without exposing `ENV` values.

## 📦 COPY and ADD Modifiers

Modifiers apply only to `COPY` and `ADD`. Unknown modifiers fail before host
mutation, naming Phase 6 where they are deferred Docker/BuildKit modifiers.

| Modifier | Behaviour |
| :--- | :--- |
| `--chown=user[:group]` | Resolves names or numeric IDs against the image databases; an omitted group follows Docker rules; an unresolved user or group fails the step with cleanup. |
| `--chmod=<octal\|symbolic>` | Applies Docker octal or symbolic mode syntax to selected output files and directories; symlink targets are not followed. |
| `--exclude=<pattern>` | Repeatable `filepath.Match` patterns. Matching context paths are omitted even if selected by a source and never affect the layer hash. |

```dockerfile
COPY --chown=1000:1000 --chmod=u=rwX,go=rX --exclude=*.tmp --exclude=.git . /app
ADD --chown=root:wheel --chmod=755 assets.tar.gz /opt/assets/
```

Ordinary copies default to `root:root` ownership; archive extraction follows the
profile rules below, with BSD mode ignoring implicit tar UID/GID. Local ordinary
permission bits are preserved, subject to the same profile rules. Invalid
patterns, modes or ownership specifications fail validation before mutation.

## 🐳 Docker and BSD Profiles

The grammar, runtime composition, warning policy and supported feature set are
shared. The profile changes only these documented behaviours:

| Behaviour | Strict Docker mode | BSD mode |
| :--- | :--- | :--- |
| `COPY`/`ADD` absolute or `..` source paths | Docker normalisation (leading `/` and `..` stripped within the context) | Reject with line, source and reason |
| Destination or `WORKDIR` escaping above the image root | Docker path-cleaning behaviour | Reject instead of silently normalising |
| Ownership of copied and extracted content | Docker default and `--chown` semantics | Default `root:root`, ignore implicit tar UID/GID; `--chown` is the only ownership override |
| Permissions and special bits | Docker permission preservation and `--chmod` semantics | Preserve ordinary permissions; strip implicit setuid/setgid with a warning; honour explicit `--chmod` special bits with a warning |
| Archive validation | Reject escaping or absolute entries, special files and corrupt archives | Stricter validation plus decompressed size, file-count and path-depth bounds |
| Extension surface | Reject non-Docker syntax | Only mode where future FreeBSD-specific extensions may be added; Phase 2 defines none beyond these rules |

BSD mode is the only extension surface and must remain at least as safe as strict
Docker mode wherever the two differ. `--chmod` accepts both octal and symbolic
syntax in both modes; that is not a profile difference.

## 🧭 Deferred and Unsupported Syntax

The three Phase 3 runtime directives (`VOLUME`, `STOPSIGNAL`, `HEALTHCHECK`)
are validated, inherited and reported by inspection and history rather than
skipped; no recognised standalone directive remains deferred. The following
rules continue to govern all other unsupported syntax:

- **Structural Phase 6 syntax:** `ARG`, `ONBUILD`, heredocs, multiple `FROM` or
  multi-stage builds, `COPY --from`, `RUN --mount`/`--network`, `COPY --link`,
  remote or Git `ADD` sources, `xz`/`zstd` tar archives, `ADD --unpack`,
  wildcard or JSON source forms, builder instruction environment substitution,
  unsupported modifiers and `# escape=` are rejected before host mutation,
  naming their owning phase.
- **Unknown or malformed input:** unknown instructions, wrong argument counts,
  malformed JSON arrays, invalid values and missing `FROM` always fail with line
  and reason.

## 🚀 Runtime Command Composition

Where the table writes `/bin/sh -c`, the image `SHELL` is used when configured.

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
- A child image `ENTRYPOINT` resets the inherited `CMD`; define both in the
  child image to use both.
- An image with no `ENTRYPOINT`, `CMD` or runtime command fails `harry run` with a
  clear no-command error before creating a jail.

## 💾 Layer Identity and Caching

A build step computes a canonical SHA256 layer identity from the parent layer
identity, the resolved profile, the normalised instruction and arguments,
sorted modifiers, the skipped-directive classification, normalised runtime
directive values (including an explicit cleared healthcheck state) and the
content digest of copied or added context paths. Excluded paths are omitted
from that digest, so changing an excluded file does not invalidate the cache;
changing a copied file, a modifier, a runtime directive, the profile or the
instruction invalidates the affected layer and its descendants. Layers built
under Phase 2 where runtime directives were skipped use a distinct identity and
are not reused as supported directive layers. A matching immutable layer
snapshot is reused without a working clone or build jail; `--no-cache` executes
every step and reuses an immutable snapshot only when the rebuilt tree is
identical.

## ✅ Complete Example

The following context assumes `app.conf` is a file, `sites.tar.gz` is a local
gzip tar archive and the base image has been pulled with
`harry pull freebsd:14.5-RELEASE`. The example uses only tools present in the base
image so it can be built on an isolated host:

```dockerfile
FROM freebsd:14.5-RELEASE

ENV APP_HOME=/app
WORKDIR /app
RUN printf 'ready\n' > index.html
COPY --chown=daemon:daemon --chmod=640 --exclude=*.tmp app.conf ./app.conf
ADD --chown=root:wheel --chmod=644 sites.tar.gz ./sites/
LABEL org.example.role=web
MAINTAINER Example Maintainer <maintainer@example.invalid>
EXPOSE 8080/tcp
SHELL ["/bin/sh", "-c"]
ENTRYPOINT ["/bin/sh", "-c"]
CMD ["echo ready"]
VOLUME /data
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=5s CMD /bin/true
```

Build and inspect it with:

```sh
harry build -t demo:latest .
harry history demo:latest
harry tag demo:latest demo:v1
```

To try the strict Docker profile with a Docker-named file, or to force BSD
safety rules on a `Dockerfile`, use:

```sh
harry build -f custom.docker -t demo:docker .
harry build --strict-bsd-mode -t demo:bsd .
```

## 📚 Related Documentation

- [README](../README.md) for installation, configuration and quick start.
- [Docker compatibility reference](docker-compatibility.md) for feature status
  by domain.
- [Phase 2 Jailfile contract](../specs/002-declarative-builds/contracts/jailfile.md)
  for the frozen validation contract.
- [Architecture](../ARCHITECTURE.md) for dataset layout, host managed blocks
  and state storage.
- [Phase 2 quickstart](../specs/002-declarative-builds/quickstart.md) for the
  runnable end-to-end validation flow.

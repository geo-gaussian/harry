# 📋 Feature Specification: Phase 2 — Declarative Builds and Layer Caching

**Feature Branch:** `hp-089/phase-2-spec`

**Created:** 15 December 2026

**Status:** Draft for review

**Input:** HP-089 (#180); amended Phase 2 scope (#182); Phase 2 of
[BRD.md](../../BRD.md); #177 and #178

## 🎯 Overview

Phase 2 turns pulled base images into custom, reproducible jail images built
from a `Jailfile`. An operator scaffolds a starter file with `hp init`, parses
and validates it before any host work begins, builds layer by layer with ZFS
snapshots and a content-addressed cache, and inspects or adds another tag to
the result. The Phase 2 Jailfile includes Docker-compatible `WORKDIR`, bounded
`ADD`, `USER`, `SHELL` and `COPY`/`ADD` modifiers (`--chown`, `--chmod`,
`--exclude`) alongside the core instructions, and a progressive
Docker-compatibility reference with a README percentage badge records
verified features by domain.
Phase 2 also completes the clean-host workflow: `host-setup` becomes the single
command that owns the managed `harry-potter` blocks in `/etc/pf.conf` and
`/etc/devfs.rules`, so a clean FreeBSD host is usable immediately after the
operator installs harry-potter.

Phase 1 defined the host, image, jail, state and adapter foundation. This
specification defines the required Phase 2 behaviour and acceptance criteria.
Layer layout, state schema extensions and exact command-to-package structure are
settled in the plan that follows this review. Decisions that are not yet safe
to fix are listed under **❓ Decisions** rather than assumed.

### 📐 Scope Boundary

**In scope — BRD FR-11 to FR-13 and the Phase 2 carried items:**

- `hp init` Jailfile scaffolding with a commented starter and overwrite
  protection;
- `Jailfile` parsing and validation for `FROM`, `ENV`, `RUN`, `COPY`, `ADD`,
  `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT` and `CMD`, including the
  `COPY`/`ADD` `--chown`, `--chmod` and `--exclude` modifiers;
- declarative `hp build` with ZFS layer snapshots, deterministic layer hashes,
  cache reuse and `COPY`/`ADD`-driven invalidation;
- running built images through the Phase 1 jail lifecycle with `WORKDIR`,
  `USER` and `SHELL` runtime defaults;
- `hp tag`, `hp history`, and the `images`/`rmi` interactions for built images
  and shared layers;
- the Docker-compatibility reference, its percentage calculation and the
  README compatibility and BSD-3-Clause licence badges;
- #177: the reviewed constitution amendment and `host-setup` ownership of
  managed `/etc/pf.conf` and `/etc/devfs.rules` blocks, with interactive
  confirmation and `-y`/`--yes`;
- #178: arm64 runtime verification at the Phase 2 exit, on an emulated or
  native FreeBSD 14.5 arm64 environment;
- Phase 2 verification, failure handling, coverage and exit evidence.

**Out of scope for Phase 2** — deferred by [BRD.md](../../BRD.md):

- `LABEL`, `MAINTAINER`, `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` — Phase 3;
- BuildKit heredocs, `RUN --mount`, `RUN --network` and similar BuildKit
  modifiers, `COPY --link`, `COPY --from`, remote `ADD` URL sources,
  `ARG`/`--build-arg`, `ONBUILD`, multi-stage builds, named stages, `--target`
  and stage caching and cleanup — Phase 6;
- remote URL or stdin build contexts, build secrets and cache import/export;
- registry operations (`push`, `login`, `logout`, `search`, `save`, `load`,
  remote `pull`) — Phase 5;
- `commit`, `diff`, `export` and `import` — Phase 3;
- volumes, resource limits, logs, statistics, structured output, `start`,
  `restart`, `rename`, `pause`, `kill`, `prune` — Phase 3;
- VNET jails and virtual networks — Phase 4;
- automatic publishing of `EXPOSE` ports; `-p` remains an explicit `hp run`
  choice;
- Docker daemon compatibility, OCI images, Linuxulator, a daemon or a GUI.

### 📖 Terminology

- **Jailfile** — the declarative build file in the build context, analogous to
  a Dockerfile, containing the supported instructions.
- **Instruction** — one parsed Jailfile directive (`FROM`, `ENV`, `RUN`,
  `COPY`, `ADD`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT`, `CMD`)
  with a source line number.
- **Build context** — the local directory whose files are available to
  `COPY` and local `ADD`; it is not a remote or stdin stream.
- **Bounded `ADD`** — Phase 2 `ADD` supports local context files and automatic
  extraction of supported local tar archives; remote URL sources are rejected
  until Phase 6.
- **Modifier** — a validated `COPY`/`ADD` flag (`--chown`, `--chmod` or
  `--exclude`) that changes ownership, mode or selected context paths and
  participates in the layer hash.
- **Layer** — one immutable ZFS snapshot produced by applying an instruction
  to a working clone of the parent layer.
- **Layer hash** — the deterministic SHA256 cache key derived from the parent
  layer hash, the instruction, its modifiers and the selected copied or added
  content where applicable.
- **Working clone** — the temporary writable clone created for one build step
  and destroyed after the layer snapshot is taken or the step fails.
- **Built image** — an image registered by a successful build with a layer
  chain, image configuration metadata and one or more tags.
- **Tag** — a `repository:tag` reference pointing at a built image digest;
  adding or moving a tag does not copy layers.
- **Clean host** — a FreeBSD `14.5-RELEASE` installation with no harry-potter
  dataset, configuration, `pf` anchor or `devfs` ruleset for the operator yet.
- **Managed block** — the delimited section of `/etc/pf.conf` or
  `/etc/devfs.rules` that `host-setup` owns; unrelated lines are preserved.
- **Docker compatibility reference** — the domain tables in
  `docs/docker-compatibility.md` with `Supported`, `Partial`, `Planned` and
  `Out of scope` states, counts and evidence notes.

## 🎭 User Scenarios and Testing

### 👤 User Story 1 — Scaffold and validate a Jailfile (Priority: P1)

An operator starts a new image project in an empty directory, runs `hp init`
to get a commented starter `Jailfile`, edits it, and asks `hp build` to use it.
Malformed or unsupported syntax is rejected with the exact line and reason
before any dataset, jail or image is created.

**Why this priority**: every build starts from a valid Jailfile; a safe parser
is the foundation for deterministic builds.

**Independent Test**: in an empty directory run `hp init`, confirm the starter
file contains the supported instructions and next-step guidance, then introduce
a syntax error at a known line and confirm `hp build` fails with that line and
reason without changing host state.

**Acceptance Scenarios**:

1. **Given** an empty directory, **When** the operator runs `hp init`,
   **Then** a commented starter `Jailfile` is written in the current directory
   with valid examples or commented snippets for the supported instructions,
   its modifiers and the next-step command.
2. **Given** an existing `Jailfile`, **When** the operator runs `hp init`
   without `--force`, **Then** the file is unchanged, the command exits non-zero
   and names `--force`.
3. **Given** an existing `Jailfile`, **When** the operator runs
   `hp init --force`, **Then** the starter is replaced and the next step is
   explained.
4. **Given** a Jailfile with a syntax or instruction error at line N, **When**
   the operator runs `hp build`, **Then** the build fails before execution,
   exits non-zero and reports line N and the reason.
5. **Given** a valid Jailfile with every supported instruction and modifier,
   **When** the operator runs `hp build -t <repository>:<tag> <context>`,
   **Then** parsing and validation complete before the first layer is executed.

---

### 👤 User Story 2 — Build and run a cached custom image (Priority: P1)

An operator writes a Jailfile that starts from a pulled FreeBSD image, runs
commands, copies configuration files and declares runtime metadata. `hp build`
creates layers from ZFS snapshots, reuses unchanged cached layers, invalidates
only the changed `COPY` step and its descendants, registers the image, and lets
the operator run it like any Phase 1 image.

**Why this priority**: this is the Phase 2 product goal: unchanged rebuilds
reuse every layer and changed `COPY` content invalidates only affected layers.

**Independent Test**: build a tagged image from a Jailfile, repeat the build
unchanged and confirm every layer is reported as cached with no command
re-executed, change one copied file and rebuild, confirming only that step and
its descendants are rebuilt; then `hp run` the image and remove it.

**Acceptance Scenarios**:

1. **Given** a valid Jailfile and an existing base image, **When** the operator
   runs `hp build -t demo:latest .`, **Then** each instruction produces a
   deterministic layer snapshot from a working clone, a tagged built image is
   registered with its layer chain and metadata, and the working clones are
   gone.
2. **Given** a previously built image and unchanged Jailfile and context,
   **When** the operator runs the same build again, **Then** every layer is a
   cache hit, no build command executes and the resulting layer hashes and
   image digest are unchanged.
3. **Given** a built image and a changed file used by a `COPY` step, **When**
   the operator rebuilds, **Then** the layers before that step are reused and
   that `COPY` step and all following layers are rebuilt with new hashes.
4. **Given** a built image, **When** the operator runs `hp run -d --name app
   demo:latest` (or supplies a command), `hp ps`, `hp exec app ...`,
   `hp stop app` and `hp rm app`, **Then** the jail starts from the built
   image's top layer, respects image runtime metadata and leaves no residue.
5. **Given** a step that fails during the build, **When** `hp build` exits
   non-zero, **Then** the working clone, its partial snapshot, any ephemeral
   build jail and its resources are removed, no image or tag is registered and
   the error names the instruction and reason.
6. **Given** `--no-cache`, **When** the operator rebuilds, **Then** every step
   executes again instead of reusing cached layers, with the same deterministic
   layer hashes and the same cleanup rules on failure.

---

### 👤 User Story 3 — Inspect, add tags and remove built images (Priority: P2)

An operator wants to inspect how an image was built, give the same image a
second tag, and remove an unreferenced tag or image without destroying layers
shared with other images or running jails.

**Why this priority**: provenance and safe sharing make cache reuse and image
hygiene trustworthy; the build itself is usable before this story completes.

**Independent Test**: build and tag an image, add a second tag, inspect
`hp history`, list images, remove one tag and confirm the other tag, layers and
running jails remain usable, then remove the last reference and verify layers
and datasets are cleaned.

**Acceptance Scenarios**:

1. **Given** an existing built image, **When** the operator runs
   `hp tag demo:latest demo:v1`, **Then** both tags resolve to the same digest
   and layer chain, no layers are copied, and repeating the command changes
   nothing.
2. **Given** a built image, **When** the operator runs `hp history demo:latest`,
   **Then** the layer chain is displayed in order with each layer's hash and
   instruction summary, without exposing `ENV` values or secrets.
3. **Given** an image with two tags, **When** the operator removes one tag,
   **Then** the other tag, layers and any jail referencing the image still
   work; removing the last reference refuses while a jail or dependent image
   still uses it and otherwise removes the unreachable layers.
4. **Given** a missing image reference, **When** the operator runs `hp tag`,
   `hp history` or `hp rmi`, **Then** the command fails clearly, exits non-zero
   and changes nothing.

---

### 👤 User Story 4 — Prepare a clean host with one command (Priority: P2)

An operator installs harry-potter on a clean FreeBSD 14.5 host with no
`/etc/pf.conf` or `/etc/devfs.rules` managed entries. They run `hp host-setup`
and confirm the displayed plan interactively, or pass `-y`/`--yes` for
automatic application. Afterwards `hp pull`, `hp build`, `hp run`, `hp ps`,
`hp exec`, `hp stop` and `hp rm` work without any manual dataset, interface,
`pf` or `devfs` edit.

**Why this priority**: clean-host usability and Phase 2+ exit cycles depend on
`host-setup` owning its managed host configuration; #177 carries this work.

**Independent Test**: from a clean host snapshot with no harry-potter anchor or
devfs ruleset, run `hp host-setup -y`, confirm the anchors and devfs ruleset
are created with backups, run the pull/build/run flow and repeat
`hp host-setup` to confirm it changes nothing.

**Acceptance Scenarios**:

1. **Given** a clean host without `/etc/devfs.rules` or the `harry-potter`
   ruleset, **When** the operator confirms `hp host-setup` or runs
   `hp host-setup -y`, **Then** a managed `[harry-potter=N]` ruleset is written
   with an unused number, the file is backed up as required, `devfs` is
   reloaded and the change is reported.
2. **Given** a clean host without the `harry-potter` anchors in `/etc/pf.conf`,
   **When** `host-setup` applies its plan, **Then** the managed `rdr-anchor`
   and `anchor` lines are inserted with unrelated lines preserved, the file is
   backed up once, `pfctl -nf` validates it before replacement, `pfctl -f`
   reloads it, and a failure restores the backup.
3. **Given** a non-interactive input without `-y`/`--yes`, **When** the operator
   runs `hp host-setup` (including with `--dry-run`), **Then** the command
   refuses and changes nothing; with `-y`/`--yes` it runs without prompting;
   with `--dry-run` it never writes files.
4. **Given** a host already prepared by `host-setup`, **When** the operator
   runs `hp host-setup` again, **Then** no managed file changes and the command
   exits 0.
5. **Given** a clean host prepared only by `hp host-setup`, **When** the
   operator runs `hp pull`, `hp build`, `hp run -d`, `hp ps`, `hp exec`,
   `hp stop` and `hp rm`, **Then** the full flow succeeds with no manual
   dataset, interface, `pf` or `devfs` command.

---

### 👤 User Story 5 — Verify the Phase 2 exit on amd64 and arm64 (Priority: P2)

Before Phase 2 is declared complete, the operator runs the clean-host build
flow on the pinned amd64 test host and a FreeBSD 14.5 arm64 environment
(emulated or native), records the evidence and cleans both environments.

**Why this priority**: Phase 1 deferred arm64 runtime verification to this
exit (#178); Phase 2 must prove the new build features and clean-host
`host-setup` on every supported architecture before Phase 3 starts.

**Independent Test**: on each architecture, start from a clean host, run
`host-setup -y`, `pull`, `init`, a small `build -t`, `run`, `ps`, `exec`, `stop`
and `rm`, verify no residue and record the output in the Phase 2 exit report.

**Acceptance Scenarios**:

1. **Given** a clean pinned FreeBSD 14.5 amd64 host, **When** the Phase 2 exit
   flow runs, **Then** clean-host `host-setup`, `pull`, `build`, cache reuse,
   `tag`/`history`, `run`, lifecycle and teardown succeed with no manual
   `pf`/`devfs`/dataset/interface edits, and no residue remains.
2. **Given** a FreeBSD 14.5 arm64 environment (native or emulated), **When** the
   arm64 exit smoke runs, **Then** `host-setup`, `pull`, `init`, a minimal
   `build -t`, `run -d`, `ps`, `exec`, `stop` and `rm` succeed and leave no
   residue.
3. **Given** both exit runs, **When** the phase is reviewed, **Then** the
   environments, commands, results and clean-state verification are recorded in
   the Phase 2 exit report and the specification's verification environments
   and OD-4 reflect the verified arm64 coverage.

---

### 👤 User Story 6 — Use familiar Docker build directives and modifiers (Priority: P2)

An operator brings a familiar Dockerfile-style build file that uses `WORKDIR`,
a local `ADD` archive, `USER`, `SHELL` and `COPY`/`ADD` modifiers, and expects
the build and runtime to honour those declarations while unsupported
later-phase syntax fails clearly before changing the host.

**Why this priority**: these directives remove common adoption friction while
remaining bounded enough for deterministic Phase 2 layers.

**Independent Test**: build a tagged image from a Jailfile using the new
directives and modifiers, verify the resulting filesystem, ownership, modes,
working directory, user, shell and metadata in a running jail, rebuild after
changing an excluded file and confirm a cache hit, then pass unsupported Phase
6 syntax and confirm a clean pre-execution rejection.

**Acceptance Scenarios**:

1. **Given** a valid Jailfile using `WORKDIR`, `ADD` with a local archive,
   `USER`, `SHELL`, `COPY --chown`, `COPY --chmod` and `COPY --exclude`, **When**
   the operator builds and runs the image, **Then** the working directory,
   extracted files, ownership, modes, excluded paths, default user and shell
   metadata apply to later instructions and the jail, and excluded-file changes
   do not invalidate the cache.
2. **Given** a Jailfile using a remote `ADD` URL, `COPY --link`, a heredoc,
   `RUN --mount`, `RUN --network`, `ARG`, `ONBUILD`, `COPY --from` or multiple
   `FROM` lines, **When** the operator runs `hp build`, **Then** the build fails
   before any host mutation with the line, reason and owning later phase, and
   the compatibility reference lists it as `Planned`.
3. **Given** an `ADD` archive containing an absolute path, `..`, an escaping
   symlink or hard link, a device node or a corrupted or unsupported
   compression format, **When** the operator builds, **Then** the build fails
   without writing those entries, removes the working clone and registers no
   image.
4. **Given** an unknown user or group, invalid `WORKDIR`, malformed `SHELL`,
   non-octal `--chmod`, invalid `--exclude` pattern or unavailable shell
   executable, **When** the operator builds, **Then** the error names the
   instruction, line and reason and no partial snapshot, image or tag remains.

---

### 👤 User Story 7 — Track Docker compatibility honestly (Priority: P3)

An operator wants a compact, current view of which Docker-compatible features
work and how much of the tracked surface is implemented, without unverified
claims.

**Why this priority**: adoption depends on predictable expectations; the
reference is progressively updated as features become verified.

**Independent Test**: update a compatibility row and confirm the README badge
counts, the percentage formula and `make check-docker-compat` agree; inspect the
README licence badge and `LICENSE`.

**Acceptance Scenarios**:

1. **Given** a verified feature change, **When** the documentation is updated,
   **Then** its domain row records the status, phase and evidence, the README
   badge shows the matching `Supported / Total (Percent)` count, and no
   unverified feature is marked `Supported`.
2. **Given** the README, **When** the operator inspects the badges, **Then** the
   Docker-compatible features badge links the reference and the BSD-3-Clause
   licence badge links `LICENSE`.
3. **Given** a badge that disagrees with the documented table counts, **When**
   the documentation check runs, **Then** it fails and names the expected
   counts and percentage.

---

### ⚠️ Edge Cases

- `Jailfile` is missing, unreadable, empty or contains only comments.
- `FROM` is missing, repeated, not the first instruction, names a missing image
  or names an image with no runnable layer snapshot.
- An unknown instruction, wrong argument count, malformed JSON array, invalid
  `ENV` key, empty `RUN`, invalid `EXPOSE` port or protocol, or malformed
  `ENTRYPOINT`/`CMD` is present.
- `WORKDIR` is relative, escapes the image root, is unwritable or cannot be
  created; `USER` names a missing user or group or has malformed `user:group`
  syntax; `SHELL` is not a non-empty JSON array or names a missing executable.
- `COPY` or `ADD` uses an absolute source, `..`, a symlink escaping the build
  context, a missing source, overlapping sources or a destination outside the
  image root; a copied directory is large or contains special files.
- An `ADD` archive is corrupt, uses unsupported compression, or contains an
  absolute path, `..`, an escaping symlink or hard link, or a device node.
- A `COPY`/`ADD` modifier is malformed or unknown: non-octal `--chmod`, an
  unresolved `--chown` user or group, an empty or invalid `--exclude` pattern,
  or a Phase 6 modifier such as `--link`.
- A file matched by `--exclude` changes or disappears while selected files are
  unchanged; an excluded path is requested explicitly as a source.
- Unsupported Phase 6 syntax is present: `ARG`, `ONBUILD`, heredocs,
  `RUN --mount`/`--network`, `COPY --link`/`--from`, remote `ADD` URLs,
  `--target` or multiple `FROM` instructions.
- The build context changes or a copied file is unreadable during the build;
  the build context contains a socket or device node.
- A base image is removed after validation but before cloning; disk space is
  exhausted; ZFS is busy; a `RUN` command fails, hangs or is interrupted.
- Two builds run concurrently; two tags point at the same digest; a tag is moved
  while jails or other images reference the old digest; the last tag of an
  image is removed while a jail still references it.
- A `RUN` command depends on network access or package mirror content that
  changes while the instruction text is unchanged; `--no-cache` must be able to
  force execution.
- `/etc/pf.conf` has unrelated active rules, comments, existing anchor lines or
  no file at all; `/etc/devfs.rules` is missing, has an existing
  `[harry-potter=N]` set or already uses the chosen number for another set.
- `host-setup` is declined at the prompt, run without a terminal without `-y`,
  interrupted mid-write, or `pfctl -nf`/`pfctl -f` fails.
- The arm64 environment is unavailable or an emulated guest is very slow.

## 📋 Requirements

### ⚙️ Functional Requirements

#### 🧾 Jailfile Scaffolder and Parser

- **FR-067**: `hp init` MUST write a commented starter `Jailfile` in the current
  directory containing valid examples or commented snippets for `FROM`, `ENV`,
  `RUN`, `COPY`, `ADD`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT`,
  `CMD` and the `COPY`/`ADD` modifiers, and explain the next step (`hp build`).
- **FR-068**: `hp init` MUST refuse to overwrite an existing `Jailfile` unless
  `--force` is given; with `--force` it MUST replace the file and exit 0.
- **FR-069**: `hp init` MUST take no positional arguments and MUST fail without
  writing a file when given one; Phase 2 ships only the built-in starter
  template.
- **FR-070**: The parser MUST read the Jailfile as UTF-8, ignore blank lines
  and comments, and accept only `FROM`, `ENV`, `RUN`, `COPY`, `ADD`, `EXPOSE`,
  `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT` and `CMD` with their documented
  argument forms and modifiers; an unknown instruction, unknown modifier or
  malformed argument MUST fail.
- **FR-071**: `FROM` MUST appear exactly once as the first executable
  instruction and MUST name an existing local image by `repository:tag`;
  multiple `FROM` lines, named stages and multi-stage builds MUST fail
  validation before execution and be identified as Phase 6 scope.
- **FR-072**: `RUN` MUST accept shell form (executed through the image `SHELL`
  or `/bin/sh -c` by default inside the build jail) and JSON array exec form
  (arguments passed separately inside the jail); an empty command, heredoc
  form or BuildKit `--mount`/`--network` modifier MUST fail validation as
  unsupported in Phase 2.
- **FR-073**: `COPY` MUST accept one or more relative sources and one
  destination (absolute or relative to the current `WORKDIR`), resolve sources
  relative to the build context, reject absolute sources, `..` traversal and
  symlinks escaping the context, preserve file contents, directory structure,
  executable bits and symlinks inside the context, apply validated `--chown`,
  `--chmod` and `--exclude` modifiers, and fail validation for missing sources
  before execution.
- **FR-074**: `ENV` MUST accept `KEY=value` and `KEY value` forms with a valid
  environment variable name; later assignments override earlier ones, the
  cumulative environment MUST apply to subsequent `RUN` instructions and the
  final environment MUST be stored in image metadata.
- **FR-075**: `EXPOSE` MUST accept one or more `port[/tcp|udp]` entries with a
  valid port number and a default protocol of `tcp`; it records metadata only
  and MUST NOT publish ports.
- **FR-076**: `ENTRYPOINT` and `CMD` MUST accept JSON array and shell-string
  forms; the recorded defaults MUST be used when a jail is run without an
  explicit command. Explicit `hp run` arguments replace `CMD` and are appended
  to a declared `ENTRYPOINT`; JSON array forms execute directly without shell
  reinterpretation and shell-string forms execute through the image `SHELL`
  (default `/bin/sh -c`) inside the jail.
- **FR-077**: Parsing and validation of syntax, directives, modifiers,
  supported `ADD` sources and archive entry safety MUST complete before any
  dataset, jail, snapshot, image or state mutation where the input is
  available; every parse or validation error MUST name the Jailfile line
  number and the reason and MUST leave the host unchanged. Image-dependent
  resolution failures such as an unknown `USER` MUST fail the step with full
  cleanup and no registered image.
- **FR-078**: `hp build` MUST accept a local directory build context (default
  `.`), `-f`/`--file` for an alternate Jailfile, exactly one `-t`/`--tag` and
  `--no-cache`; it MUST reject URL/stdin contexts, multiple tags and unsupported
  Docker-compatible flags (including `--build-arg`, `--target`, `--platform`,
  `--secret` and `--ssh`) before making changes, naming their owning later
  phase where applicable. An untagged build is rejected in Phase 2 because
  built images require a `repository:tag` identity; `hp tag` adds further tags
  after the build.

#### 🏗️ Build Engine, Layers and Caching

- **FR-079**: `hp build` MUST require root privilege, MUST hold the state lock
  for the build and MUST fail cleanly without changes when the lock is held by
  another invocation.
- **FR-080**: Every step MUST derive a deterministic layer hash as SHA256 over
  the parent layer hash, the instruction type, normalised arguments and
  modifiers, and for `COPY`/`ADD` the canonical digest of selected paths,
  types, permissions, ownership modifiers, symlink targets and file or archive
  contents; timestamps, host paths, excluded paths and build environment
  values outside `ENV` MUST NOT affect the hash.
- **FR-081**: On a cache hit, the engine MUST reuse the existing immutable
  layer snapshot without executing the instruction and without creating a
  working clone or build jail; the build MUST report the layer as reused.
- **FR-082**: On a cache miss, the engine MUST create a working clone from the
  parent layer snapshot, apply the instruction, snapshot the successful result
  as an immutable layer and destroy the working clone; a failed step MUST
  destroy its working clone, any partial snapshot and its ephemeral build jail
  without leaving residue.
- **FR-083**: `RUN` MUST execute inside a jail cloned from the parent layer,
  using the Phase 1 isolation and network model, the image `SHELL` for shell
  form, and arguments passed separately with no host shell interpolation; a
  non-zero exit MUST fail the build at that instruction and report the
  instruction and stderr; ephemeral build jails MUST NOT appear as user jails
  in `ps` or outlive their step.
- **FR-084**: `COPY` MUST copy the validated selected build-context files into
  the working clone without following links outside the context or writing
  outside the image root, applying validated ownership, mode and exclusion
  modifiers; a copy failure MUST fail the build and clean the working clone.
- **FR-085**: `ENV`, `EXPOSE`, `ENTRYPOINT`, `CMD`, `WORKDIR`, `USER` and
  `SHELL` MUST be recorded in the built image metadata; `hp run` MUST apply the
  image's `ENV`, runtime defaults (`WORKDIR`, `USER`, `SHELL`),
  `ENTRYPOINT`/`CMD` to the jail, `ENV` values MUST NOT appear in history, logs,
  event details or errors, and `EXPOSE` MUST remain informational.
- **FR-086**: `--no-cache` MUST execute every step even when a matching cached
  layer exists; layer hashes MUST remain deterministic and failure cleanup MUST
  be unchanged.
- **FR-087**: Cache invalidation MUST be positional: a changed instruction,
  changed modifier or `WORKDIR`/`USER`/`SHELL` value, changed selected
  `COPY`/`ADD` contents or inserted or removed step at position N MUST
  invalidate layer N and every descendant, while layers before N remain cache
  hits and changes to excluded paths MUST NOT invalidate the cache.
- **FR-088**: A successful build MUST register a tagged image with
  `repository:tag`, a deterministic digest derived from its layer chain, the
  ordered base-to-top layer list, image metadata and size; identical inputs
  MUST produce identical layer hashes and digest across repeated builds.
- **FR-089**: `hp run` MUST accept a built image reference and clone its top
  layer snapshot as the jail dataset, applying image `WORKDIR`, `USER`,
  `SHELL`, `ENV` and `ENTRYPOINT`/`CMD` defaults; the existing `ps`, `exec`,
  `stop`, `rm`, `run -p` and `rmi` behaviour MUST continue to work with built
  images and pulled images MUST remain runnable.
- **FR-090**: A failed build MUST register no image or tag, MUST record the
  failure in the event log and MUST leave no orphaned working clone, partial
  extracted file, snapshot, ephemeral jail, address, `pf` rule or state record;
  completed cached layers MUST remain reusable by later builds.
- **FR-091**: An interrupted build and the next reconciling command MUST clean
  or report orphaned build working clones, snapshots and ephemeral jails;
  completed cached layers MUST remain intact.
- **FR-092**: The engine MUST treat Jailfile content, build-context files and
  `ADD` archives as untrusted input: no host shell interpolation, no access
  outside the context or image root, validated archive entries, bounded error
  output and no secret values in logs or state.

#### 🏷️ Image Tags, History and Lifecycle

- **FR-093**: `hp tag SOURCE TARGET` MUST resolve an existing local image by
  tag or digest and create or move the target `repository:tag` to the same
  digest without copying layers; a missing source MUST fail and repeating an
  identical tag MUST be idempotent.
- **FR-094**: `hp history IMAGE` MUST display the ordered layer chain for a
  built image, or the single base layer for a pulled image, with each layer's
  hash and instruction summary; it MUST be read-only and MUST NOT print `ENV`
  values or image secrets.
- **FR-095**: `hp images` MUST list built images with identity, digest, size and
  age alongside pulled base images; missing or dangling image records MUST
  fail cleanly with an actionable error.
- **FR-096**: `hp rmi repository:tag` MUST remove only that tag when another
  tag, jail or dependent built image still references the digest; removing the
  last reference to an image MUST refuse with the referencing names while a
  jail or dependent built image still uses it, and MUST remove unreachable layers
  when the last reference is gone.
- **FR-097**: `hp tag` and state-mutating image operations MUST require root
  and hold the state lock; `hp history` MUST remain usable without root;
  `hp init` writes only the local Jailfile and does not require root.

#### 🛡️ Host Setup Ownership and Confirmation (#177)

- **FR-098**: Before implementation, the constitution and research decision
  R-11 MUST be amended through the reviewed amendment process so that
  `host-setup`, and only `host-setup`, may manage delimited blocks in
  `/etc/pf.conf` and `/etc/devfs.rules` with backups, validation, rollback and
  confirmation; the Phase 1 specification, plan and tasks MUST record that this
  supersedes FR-006 for those managed blocks. Every other command MUST still
  never edit those files, and all `pf` rules MUST still live only inside the
  `harry-potter` anchor.
- **FR-099**: `host-setup` MUST own `/etc/devfs.rules`: it MUST reuse an
  existing `[harry-potter=N]` ruleset or choose an unused number, back up the
  file once before its first change, write the managed block, reload `devfs`,
  report the change under `--dry-run`, and be idempotent on a second run.
- **FR-100**: `host-setup` MUST own `/etc/pf.conf`: it MUST insert the managed
  `rdr-anchor "harry-potter/*"` before filter rules and the managed
  `anchor "harry-potter/*"` filter entry, preserve unrelated lines, back up
  the file once, validate with `pfctl -nf` before replacing it, reload with
  `pfctl -f`, restore the backup on validation or reload failure, and write no
  other rules.
- **FR-101**: By default `host-setup` MUST show the planned checks and exact
  changes and ask for interactive confirmation, including when `--dry-run` is
  used; it MUST refuse without changing anything when stdin is not a terminal
  unless `-y`/`--yes` is given; `-y`/`--yes` MUST skip every prompt;
  `--dry-run` MUST never write files; declining confirmation MUST change
  nothing and exit non-zero.
- **FR-102**: On a clean FreeBSD 14.5 host with no `/etc/pf.conf` or
  `/etc/devfs.rules` harry-potter entries, installing harry-potter and running
  `host-setup` (interactively or with `-y`) MUST make `pull`, `build`, `run -d`,
  `ps`, `exec`, `stop` and `rm` work with no manual dataset, interface, `pf` or
  `devfs` command; unrelated `pf.conf` lines MUST be preserved.
- **FR-103**: An interrupted or failed `host-setup` configuration write MUST
  leave either the old or new valid configuration and never lock out SSH; the
  next run MUST report or complete the missing state, and rollback instructions
  MUST be documented.
- **FR-104**: Tests MUST cover managed-block insertion, existing anchors and
  ruleset numbers, conflicts, idempotence, backups, `pfctl -nf` failure,
  `devfs` reload, prompt/`-y`/non-TTY and rollback; E2E and phase-exit tooling
  MUST cover the clean-host flow and teardown through `host-setup` without a
  separate `prepare` edit of `pf.conf` or `devfs.rules`.

#### 🔁 Verification, Safety and Phase Exit

- **FR-105**: Phase 2 E2E MUST exercise `init`, parser validation, `build`,
  cache hits, `COPY`/`ADD` invalidation, `WORKDIR`, bounded `ADD` local files
  and supported archives, `USER`, `SHELL`, all three `COPY`/`ADD` modifiers,
  failed-step cleanup, rejection of Phase 6 syntax, `tag`, `history`, running
  a built image through the Phase 1 lifecycle, shared-layer removal and
  clean-host `host-setup` on a real FreeBSD 14.5 environment.
- **FR-106**: At the Phase 2 exit, the clean-host flow MUST run on the pinned
  FreeBSD 14.5 amd64 host with no manual `pf`/`devfs` preparation, and a
  FreeBSD 14.5 arm64 environment (native or emulated) MUST exercise
  `host-setup`, `pull`, `init`, a minimal `build -t`, `run -d`, `ps`, `exec`,
  `stop` and `rm` with no residue; the evidence MUST be recorded in the Phase 2
  exit report and the Phase 1 OD-4 and the Phase 2 verification environments
  updated.
- **FR-107**: Existing Phase 1 behaviour and criteria MUST remain met, and every
  new or changed package MUST reach 100% statement coverage under the per-package
  gate; adapter changes MUST replay stamped fixtures and E2E remains the source
  of truth. New or changed source, script and test files MUST stay within the
  documented file-length limits enforced by CI.
- **FR-108**: The binary MUST remain a single static release without a daemon,
  cgo, Python or Perl, MUST cross-compile for `freebsd/amd64` and
  `freebsd/arm64`, MUST keep secrets and host-specific data out of outputs,
  state, fixtures and docs, and MUST preserve the Phase 1 redaction boundary.
- **FR-109**: Host-side commands MUST continue through the `CommandRunner` and
  adapter seams and MUST keep `host-setup`'s managed-block file logic and
  build-context/archive file handling behind testable seams; Jailfile
  instructions, modifiers, build context and image content MUST never be
  interpolated into a host shell; all privileged or destructive tests MUST run
  in an isolated FreeBSD environment.
- **FR-110**: Documentation for the Jailfile syntax, `init`, `build`, `tag`,
  `history`, Docker compatibility, host-setup ownership/confirmation/rollback
  and the Phase 2 ticket/exit workflow MUST be updated with the implementation,
  including removing manual `pf.conf` and `devfs.rules` instructions from the
  quickstart and test-host runbook; no capability may be claimed without
  evidence.

#### 🧰 Extended Build Directives, Modifiers and Compatibility

- **FR-111**: `WORKDIR` MUST accept an absolute path or a path relative to the
  current working directory (default `/`), resolve it inside the image root and
  reject attempts to escape it; it MUST create the directory in the working
  clone when missing, set the working directory for subsequent `RUN`
  instructions and relative `COPY`/`ADD` destinations, record the runtime
  working directory in image metadata, and fail the step cleanly when creation
  fails.
- **FR-112**: `USER` MUST accept `user` or `user:group` syntax with numeric IDs
  or names resolved against the image's `/etc/passwd` and `/etc/group`; it MUST
  apply to subsequent `RUN` instructions and the jail runtime, leave earlier
  files unchanged, store the default user and group in image metadata, and fail
  with the instruction, line and reason when the user or group is malformed or
  absent.
- **FR-113**: `SHELL` MUST accept a non-empty JSON array of executable and
  arguments, override the default `/bin/sh -c` for subsequent shell-form `RUN`,
  `ENTRYPOINT` and `CMD` instructions, leave JSON exec forms and the host shell
  unaffected, store the shell in image metadata, and fail validation or the step
  when the form is invalid or the executable is unavailable.
- **FR-114**: Bounded Phase 2 `ADD` MUST accept local context sources with the
  same source validation and preservation rules as `COPY`, and MUST extract
  supported local tar archives (uncompressed tar, gzip and bzip2) into the
  destination; it MUST reject remote URL and stdin sources with a clear message
  naming Phase 6, reject absolute paths, `..`, escaping links, special files and
  corrupt or unsupported archives before writing them, apply validated
  modifiers, and clean up on failure without registering an image or tag.
- **FR-115**: `COPY` and `ADD` MUST support `--chown=user[:group]`,
  `--chmod=octal` and `--exclude=pattern` modifiers; `--chown` MUST resolve
  users and groups like `USER`, `--chmod` MUST apply only a valid octal mode to
  selected output paths, and `--exclude` MUST use documented glob semantics so
  excluded context paths are absent from the layer and do not affect its hash.
  Unknown modifiers, including Phase 6 `--link`, and invalid modifier values
  MUST fail validation before any host mutation.
- **FR-116**: The project MUST maintain `docs/docker-compatibility.md` grouped
  by domain with `Supported`, `Partial`, `Planned` and `Out of scope` states,
  evidence notes and phase references; the percentage MUST be
  `Supported / (Supported + Partial + Planned)` rounded to the nearest whole
  percent; the README MUST show the matching `N/M (P%)` badge linking the
  reference; and the documentation and badge MUST be updated with every
  verified feature so no unverified capability is marked `Supported`.
- **FR-117**: The README MUST display a BSD-3-Clause licence badge linked to
  `LICENSE`, and the documentation check MUST fail when the Docker-compatibility
  badge disagrees with the documented table counts or the licence badge is
  missing.

### 🗂️ Key Entities

| Entity | Represents | Key attributes | Identity |
| :--- | :--- | :--- | :--- |
| **Jailfile** | Declarative build description | source path, context directory, ordered instructions, line numbers | Path plus content digest |
| **Instruction** | One parsed Jailfile directive | kind, arguments, source line, normalised form | Position in the Jailfile |
| **Layer** | One immutable ZFS snapshot in the build chain | layer hash, parent hash, instruction summary, snapshot, size, created time | Layer hash |
| **Built image** | Image produced by a successful build | `repository:tag`, digest, layer list, metadata (`ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT`, `CMD`), size, age | `repository:tag` plus digest |
| **Tag** | Named reference to an image digest | repository, tag, target digest | `repository:tag` |
| **Build context** | Local files available to `COPY` and local `ADD` | directory path, validated manifest, exclusion patterns | Resolved path plus content |
| **Build working clone** | Temporary writable clone for one step | parent layer, working dataset, ephemeral jail, state | Build attempt plus step |
| **Managed host block** | Delimited configuration owned by `host-setup` | target file, content, backup path, validation result | Target file plus section |
| **Event** | Append-only record of a state change | timestamp, action, subject, outcome, detail | Monotonic position in `events.jsonl` |
| **Compatibility entry** | One tracked Docker-compatible feature in the reference | domain, feature, status, phase, evidence or note | Domain plus feature |

### 🧱 Design Constraints

- **Foundation reuse** — Phase 2 extends the Phase 1 `Image`, `Jail`, state
  store, ZFS and jail adapters and the `CommandRunner` seam; existing pulled
  images, jails and state remain readable and usable.
- **Layer semantics** — layers are ZFS snapshots keyed by deterministic hashes;
  a build clones the parent layer, applies one instruction, snapshots the result
  and destroys the working clone. Cache hits never execute the instruction.
  Snapshots and clones shared with existing images or jails MUST survive layer
  and tag removal while referenced.
- **Image identity** — built images use the same canonical
  `repository:tag@sha256:<digest>` identity model as Phase 1; tags resolve to a
  digest and layer chain; dataset names remain derived, encoded and versioned
  according to the Phase 1 encoding contract.
- **Metadata model** — `ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`,
  `ENTRYPOINT` and `CMD` become image configuration metadata consumed by build
  steps and `hp run`; `EXPOSE` is informational and never edits `pf` rules
  automatically. Existing `jail.Image` records without the new fields remain
  valid with empty defaults.
- **Build environment** — Phase 2 builds run directly on the host as root with
  the Phase 1 shared-network-stack limitation; build jails are ephemeral and
  not user-visible jails. VNET and remote builders are out of scope.
- **Caching** — local content-addressed cache only; no remote cache import or
  export. `RUN` cache keys depend on instruction text and parent layer, not on
  external package mirror contents; `COPY`/`ADD` keys include modifiers and
  selected content but exclude `--exclude` matches; `--no-cache` is the explicit
  escape hatch.
- **Docker compatibility** — Phase 2 implements the bounded directive and
  modifier subset defined here; later-phase syntax is rejected with a clear
  owning phase rather than ignored. The compatibility reference and README
  badge are updated in the same change as each verified feature.
- **Host configuration ownership** — `host-setup` becomes the only owner of the
  managed `pf.conf` and `devfs.rules` blocks; it edits only validated managed
  content, leaves backups and atomic rollback, and never writes arbitrary
  firewall rules. Other commands keep the Phase 1 prohibition.
- **Privilege and safety** — `build`, `tag` and state-mutating image operations
  require root and the state lock; `history` is read-only; `init` writes only
  the local Jailfile. All host commands pass through `CommandRunner` with
  separate arguments.
- **State compatibility** — new image/layer/tag state is versioned and
  reconciled with ZFS; an unknown newer schema refuses without overwriting;
  orphaned build working clones/jails are reported or cleaned on the next
  command.

## 🎯 Success Criteria

### 📊 Measurable Outcomes

- **SC-011**: `hp init` in an empty directory writes a commented, valid starter
  `Jailfile` and explains the next step; an existing file is refused unless
  `--force` is given, which overwrites it and exits 0.
- **SC-012**: Every malformed or unsupported Jailfile is rejected before any
  dataset, jail, snapshot, image or state change, with the line number and
  reason reported; a valid Jailfile with every Phase 2 instruction and modifier
  parses and validates successfully.
- **SC-013**: A tagged image built from a valid Jailfile has an ordered layer
  chain, deterministic digest and recorded metadata; it can be started, inspected,
  entered, stopped and removed through the Phase 1 lifecycle.
- **SC-014**: Rebuilding an unchanged Jailfile executes zero build instructions,
  reuses every layer and produces identical layer hashes and image digest.
- **SC-015**: Changing the contents, paths or modifiers of one `COPY`/`ADD`
  step reuses every earlier layer and rebuilds only that step and its
  descendants; changing only an excluded path preserves the cache hit.
- **SC-016**: A failed build step leaves no working clone, partial snapshot,
  ephemeral jail, allocation, image or tag, and a later build can reuse the
  completed cached layers.
- **SC-017**: `hp tag` creates or moves a tag to the same digest and layer chain
  without copying layers; `hp history` shows the ordered chain without exposing
  `ENV` values; shared layers survive until their last reference is removed.
- **SC-018**: On a clean FreeBSD 14.5 host, `host-setup` (interactive or `-y`)
  prepares datasets, data directory, loopback, `pf` anchors and `devfs`
  ruleset so `pull`/`build`/`run`/`ps`/`exec`/`stop`/`rm` work with no manual
  command; a second run makes no changes, `--dry-run` writes nothing, and
  non-TTY input without `-y` refuses.
- **SC-019**: The Phase 2 E2E suite and the 100% per-package coverage gate are
  green, both `freebsd/amd64` and `freebsd/arm64` cross-builds pass, and existing
  Phase 1 criteria remain met.
- **SC-020**: The Phase 2 exit is recorded on the pinned amd64 host and a
  FreeBSD 14.5 arm64 environment, including build/cache checks, clean-host
  `host-setup`, lifecycle and zero-residue teardown.
- **SC-021**: A Jailfile using `WORKDIR`, bounded `ADD` (local file and
  supported archive), `USER`, `SHELL` and `COPY`/`ADD` modifiers builds
  deterministically; metadata, working directory, user, shell, ownership,
  modes and exclusions apply in later instructions and `hp run`; invalid input
  and unsafe archives fail cleanly with no residue.
- **SC-022**: `docs/docker-compatibility.md` lists supported, partial and
  planned features by domain; `make check-docker-compat` confirms the README
  percentage badge matches the documented counts and the BSD-3-Clause licence
  badge links `LICENSE`; verified changes update the reference and badge in the
  same change.
- **SC-023**: Unsupported Phase 6 syntax (remote `ADD`, `COPY --link`/`--from`,
  heredocs, `RUN --mount`/`--network`, `ARG`, `ONBUILD`, `--target` and
  multi-stage `FROM`) is rejected before host mutation with line, reason and
  owning phase, and is listed as `Planned` for Phase 6 in the compatibility
  reference.

## 🧯 Failure Modes and Required Handling

| Scenario | Required behaviour |
| :--- | :--- |
| Existing `Jailfile` with no `--force` | `init` exits non-zero, names `--force`, leaves the file untouched. |
| `hp init` positional argument | `init` fails without writing a file. |
| Missing, empty or comment-only Jailfile | Build fails before validation completes, names the path/reason, changes nothing. |
| Unknown instruction, bad arguments or malformed JSON | Build fails before any execution, naming the file line and reason. |
| `FROM` missing, repeated, not first or referencing a missing image | Build fails before creating working resources and names the image/instruction. |
| `COPY` path escapes context, is absolute or missing | Validation fails before execution and names the source and reason. |
| `COPY` contains a special file or becomes unreadable | Build fails at the step, cleans the working clone and leaves no snapshot. |
| `WORKDIR` escapes the image root or cannot be created | Validation or the step fails, names the instruction, line and reason, cleans the working clone and leaves no snapshot. |
| `USER` is malformed or names a missing user or group | The step fails with instruction, line and reason, cleans the working clone and leaves no snapshot or image. |
| `SHELL` is malformed or its executable is missing | Validation or the step fails with line and reason, cleans the working clone and leaves no snapshot. |
| `ADD` source is a remote URL | Validation fails before host mutation and names Phase 6 as the owning phase. |
| `ADD` archive is unsafe, corrupt or uses unsupported compression | Build fails without writing unsafe entries, cleans the working clone and registers no image or tag. |
| `COPY`/`ADD` modifier is invalid, unknown or `--link` | Validation fails before host mutation with line and reason; no working clone, snapshot or image remains. |
| An excluded context path changes | The existing layer remains a cache hit because excluded paths do not affect the hash. |
| Unsupported Phase 6 syntax is used in a Phase 2 build | Validation fails before host mutation with line, reason and Phase 6 owner; the compatibility reference keeps it `Planned`. |
| `RUN` exits non-zero or is interrupted | Build fails at the instruction, reports the instruction/stderr, cleans working clone, jail, snapshot and resources. |
| `RUN` needs changing external package content with unchanged text | Cache reuse follows the instruction key; `--no-cache` forces execution. |
| Disk full, ZFS busy or clone/snapshot failure | Build fails cleanly, removes partial working resources, leaves completed layers reusable. |
| Concurrent build or state mutation | Second invocation fails on the state lock with a clear message and changes nothing. |
| Crash during a build | Next reconciling command reports or cleans orphaned working clone/jail/snapshot; completed layers remain reusable. |
| Image removed while building or running | Depended-on build/run fails before creating resources; `rmi` refuses referenced images. |
| Shared layer referenced by another tag/image/jail | Removal refuses naming references; removing the last reference cleans unreachable layers. |
| `history` of missing image or with secrets in `ENV` | Fails clearly on missing image; never prints `ENV` values or secrets. |
| Clean host has no `/etc/pf.conf` or `/etc/devfs.rules` | `host-setup` creates the managed entries with backups after confirmation; unrelated lines are preserved if present. |
| Existing conflicting or malformed `pf.conf` / `devfs.rules` | `host-setup` refuses or reports the conflict without partial edits and preserves the original file. |
| `pfctl -nf` or `pfctl -f` fails after editing | `host-setup` restores the backup, reports the failure and leaves the previous ruleset active. |
| `host-setup` prompt declined or non-TTY without `-y` | No file changes; clear refusal naming `-y`/`--yes`. |
| Arm64 environment unavailable or emulation too slow | Do not claim arm64 verified; record blocker in the Phase 2 exit report and resolve before phase closure. |
| Compatibility badge disagrees with documented counts | `make check-docker-compat` fails and names the expected counts and percentage; CI blocks merge. |
| A feature is marked `Supported` without verification | Documentation review and the evidence rule reject the claim; tests or phase-exit evidence must accompany the update. |

## 📌 Assumptions

- **Pinned baseline:** the supported host is FreeBSD `14.5-RELEASE` with any
  `-pN` patch level on `amd64` or `arm64`, with ZFS and `pf` enabled; the
  reference amd64 host runs `14.5-RELEASE-p5`.
- **Phase 1 foundation:** pulled base images, state store, ZFS/jail/pf adapters,
  encoding contract and command tree are already available; Phase 2 extends
  them rather than replacing them.
- **Root operator:** builds and state-mutating image commands run as root on the
  dedicated FreeBSD host; `hp init` and read-only inspection do not require
  root. The existing `host-setup --force` override for reusing a populated
  dataset root is preserved alongside the new confirmation flags.
- **Local build context:** `hp build` reads a local directory and Jailfile only;
  registry access remains a separate `hp pull` step, `FROM` requires an
  existing local image and Phase 2 `ADD` accepts only local context sources.
- **Supported Jailfile subset:** Phase 2 supports `FROM`, `RUN`, `COPY`, `ADD`,
  `ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT` and `CMD`, with
  `--chown`, `--chmod` and `--exclude` on `COPY`/`ADD`. `ADD` is bounded to
  local files and uncompressed, gzip or bzip2 local tar archives. Phase 3 adds
  `LABEL`, `MAINTAINER`, `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK`; Phase 6 adds
  remaining directives, BuildKit modifiers and multi-stage builds. URL/stdin
  build contexts, remote caches and secrets remain deferred.
- **Tag defaults and references:** built images use `repository:tag` identity;
  missing tags normalise to `latest` for built-image commands (the plan fixes
  the exact parser rules); pulled base image references retain Phase 1 rules.
- **Build network:** build jails use the Phase 1 shared network stack and
  configured external network access; VNET isolation arrives in Phase 4.
- **Cache locality:** build layers are local ZFS snapshots; cache hits depend on
  local state and immutable layer hashes; no remote cache is assumed.
- **No daemon:** builds and history are synchronous CLI operations; one mutating
  build runs at a time under the state lock.
- **Arm64 exit environment:** a FreeBSD 14.5 arm64 environment (native arm
  hardware, Graviton, or an emulated aarch64 guest) is available by the Phase 2
  exit; emulation is acceptable for functional smoke, not performance.
- **Documentation and fixtures:** Phase 2 updates the existing CLI/quickstart
  docs, maintains `docs/docker-compatibility.md` and the README compatibility
  and licence badges, and captures golden fixtures only as separate reviewed
  changes.

### 🧪 Verification Environments

- **amd64 CI** — `vmactions/freebsd-vm@v1` boots a FreeBSD 14.5 guest with QEMU
  on an `ubuntu-latest` runner and runs the E2E suite on every pull request,
  extended for Phase 2 build, cache, extended directives/modifiers, tag/history
  and host-setup coverage; lint jobs also run the Docker compatibility check.
- **arm64 build** — CI cross-compiles for `freebsd/arm64` and runs unit tests
  on the host architecture; Phase 2 adds arm64 runtime smoke at the phase exit.
- **arm64 runtime** — a FreeBSD 14.5 arm64 environment (native arm hardware or
  an emulated aarch64 guest) runs the smoke flow at the Phase 2 exit and records
  evidence; performance is not measured under emulation.
- **amd64 hardware** — the pinned 14.5 home server provides the clean-host
  Phase 2 exit run with real ZFS, jails and the real NIC/LAN path after
  `host-setup` owns the managed `pf.conf` and `devfs.rules` blocks.
- **No nested jails** — privileged E2E and builds run in the CI VM, a bhyve
  guest or the dedicated host, never a jail; the Phase 1 host-safety and
  clean-host teardown protocol applies to Phase 2 exits.
- **Runner proof** — every new build/cache E2E path must demonstrate real
  snapshots, clones, builds and teardown before it satisfies the Phase 2 exit.

## ❓ Decisions

| ID | Decision | Status | Value or proposal | Why it matters |
| :--- | :--- | :--- | :--- | :--- |
| **OD-11** | Jailfile instruction subset and syntax | **Proposed** | Support `FROM`, `ENV`, `RUN`, `COPY`, `ADD`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT` and `CMD`, plus `--chown`, `--chmod`, `--exclude` on `COPY`/`ADD`; single local existing `FROM` only; JSON and shell forms for `RUN`/`ENTRYPOINT`/`CMD`; bounded local `ADD` with tar extraction; unknown or later-phase syntax fails before execution | Matches amended BRD FR-11 while keeping advanced BuildKit features in Phase 6 |
| **OD-12** | Build CLI surface | **Proposed** | Local directory context (default `.`), `-f/--file`, required `-t/--tag`, `--no-cache`; reject URL/stdin and the other Docker-compatible flags in Phase 2 | Keeps identity and deterministic-tag guarantee unambiguous |
| **OD-13** | Tag and digest model | **Proposed** | Built image digest derived deterministically from its top layer chain; tags are aliases to a digest; missing tags normalise to `latest` for built-image commands; moving a tag changes only the target tag | Makes `tag`, `history`, `images` and shared layer removal consistent |
| **OD-14** | Layer hash canonicalisation | **Proposed** | SHA256 over parent layer hash, instruction type, normalised arguments and modifiers, and canonical `COPY`/`ADD` tree digest of selected paths, types, modes, ownership modifiers, symlink targets and contents or archive contents; exclude timestamps, host paths, excluded paths and secrets | Guarantees identical inputs produce identical hashes and cache keys |
| **OD-15** | Cache and failure semantics | **Proposed** | Cache hits require an existing layer snapshot and never execute; `--no-cache` executes all steps; changes to excluded paths do not invalidate; a failed step removes its working clone/partial snapshot/extracted files/ephemeral jail; completed earlier layers remain reusable | Prevents orphan residue while keeping cache progress |
| **OD-16** | Image metadata and run defaults | **Proposed** | Store `ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `ENTRYPOINT` and `CMD`; `EXPOSE` is informational only; `hp run` applies working directory, user, shell and image defaults with explicit command overriding `CMD`; `history` masks `ENV` values | Satisfies FR-11/FR-13 without implicit firewall changes or secret leaks |
| **OD-17** | Host setup ownership and confirmation | **Proposed** | Amend Principle I/R-11 to let only `host-setup` own delimited managed `pf.conf`/`devfs.rules` blocks; interactive confirmation by default (including `--dry-run`), `-y`/`--yes` skips prompts, non-TTY without `-y` refuses, backups/validation/rollback required | Implements #177 clean-host usability and maintainer’s interactive/automatic requirement |
| **OD-18** | Arm64 runtime verification | **Proposed** | Phase 2 exit smoke on a FreeBSD 14.5 arm64 environment covers `host-setup`, `pull`, `init`, minimal `build -t`, `run -d`, `ps`, `exec`, `stop` and `rm` with clean teardown; record in exit report and update OD-4 | Delivers the #178 deferral and verifies Phase 2 build features on the second supported architecture |
| **OD-19** | Build jail network and visibility | **Proposed** | Build jails share the Phase 1 host network stack, are ephemeral, are not listed in `ps` and are removed after each step or failure; VNET remains Phase 4 | Keeps Phase 2 within the Phase 1 isolation model while allowing package installation in `RUN` |
| **OD-20** | Extended directives, bounded `ADD` and modifiers | **Proposed** | Phase 2 supports `WORKDIR`, `USER`, `SHELL`, local `ADD` including uncompressed, gzip and bzip2 tar extraction, and `COPY`/`ADD` `--chown`, `--chmod` and `--exclude`; remote `ADD`, `--link`, heredocs, `RUN --mount`/`--network`, `ARG`, `ONBUILD` and multi-stage builds are rejected before mutation and owned by Phase 6 | Adds Docker adoption value while keeping archive security, cache determinism and phase boundaries explicit |
| **OD-21** | Docker compatibility reference and badge | **Proposed** | Maintain `docs/docker-compatibility.md` with domain tables, four statuses and `Supported / (Supported + Partial + Planned)` counts rounded to the nearest whole percent; README shows matching compatibility and BSD-3-Clause licence badges; `make check-docker-compat` runs in CI and updates happen with verified features | Keeps compatibility claims honest and the percentage reproducible |
| **OD-22** | Deferred Docker directives and modifiers roadmap | **Proposed** | Phase 3 adds `LABEL`, `MAINTAINER`, `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK`; Phase 4 remains VNET runtime networking; Phase 5 remains distribution; Phase 6 adds `ARG`, `ONBUILD`, heredocs, `RUN --mount`/`--network`, `COPY --link`/`--from`, remote `ADD`, multi-stage stages, `--target` and stage cache/cleanup | Keeps runtime, distribution and advanced-build work in coherent phases without pulling scope forward |

## 🔗 Traceability

| BRD requirement | Specification coverage |
| :--- | :--- |
| FR-11 Jailfile scaffolder and parser | US-1, US-6; FR-067 to FR-078, FR-111 to FR-115; SC-011, SC-012, SC-021, SC-023 |
| FR-12 Layer caching | US-2, US-6; FR-079 to FR-092, FR-111 to FR-115; SC-013 to SC-016, SC-021 |
| FR-13 Image tagging and history | US-2, US-3; FR-088, FR-089, FR-093 to FR-097; SC-013, SC-017 |
| BRD Documentation NFR (Docker compatibility and badges) | US-7; FR-116, FR-117; SC-022 |
| Phase 1 host setup extension | US-4; FR-098 to FR-104; SC-018 |
| Phase 2 verification and arm64 | US-5; FR-105 to FR-110; SC-019, SC-020, SC-023 |
| BRD FR-22 Phase 6 advanced builds (deferred) | Out of scope; OD-20, OD-22; SC-023 |
| BRD BO-2 immutable cached builds, BO-6 host safety | FR-080 to FR-092, FR-098 to FR-104 |

## 📚 References

- [BRD.md](../../BRD.md) — Phase 2 FR-11 to FR-13, business objectives and
  architecture overview.
- [Phase 1 specification](../001-mvp-core/spec.md) — image identity, state,
  adapter, safety and verification foundations.
- [Phase 1 research](../001-mvp-core/research.md) — R-11 devfs ruleset decision
  to be amended by #177.
- [ARCHITECTURE.md](../../ARCHITECTURE.md) — layer lifecycle and dataset layout.
- [GLOSSARY.md](../../GLOSSARY.md) — shared FreeBSD, ZFS, firewall and Go terms.
- #177 — host-setup ownership and constitution amendment.
- #178 — arm64 runtime verification at the Phase 2 exit.
- #179 — Phase 2 delivery epic.
- #180 — HP-089 Phase 2 specification ticket.
- #182 — BRD scope amendment for the expanded Phase 2 directives and roadmap.
- #184 — Docker compatibility reference and README badges implementation.

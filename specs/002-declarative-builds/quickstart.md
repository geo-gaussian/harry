# 🚀 Quickstart: Phase 2 — Declarative Builds, Profiles and Clean Host

**Feature**: `002-declarative-builds` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md) |
**Contracts**: [contracts/](./contracts/)

## 🎯 Purpose

This guide records the runnable Phase 2 validation scenarios that prove the
build engine, profiles, tags/history, clean-host setup and both supported
architectures end to end. It is a validation guide, not implementation
documentation; exact flags/outputs are fixed in the contracts. Commands are
executed as root on the isolated FreeBSD 14.5 environment unless noted.

## 🧰 Prerequisites

- An isolated FreeBSD `14.5-RELEASE` host/guest (`amd64` or `arm64`, any `-pN`)
  with ZFS and `pf` enabled, root access, console/rollback access and a clean
  state: no existing harry-potter datasets, state, anchors, devfs ruleset,
  loopback alias or test jails. The arm64 exit environment may be native or an
  emulated aarch64 guest; HP-081 (#143) evaluates QEMU virtualization managed
  through the Vagrant CLI with a reusable box and Vagrantfile as a reproducible
  local arm64 guest enabler and records the fallback recommendation.
- The built `bin/harry-potter` binary (with `hp` aliases when installed).
- A local build context containing a `Jailfile` or `Dockerfile`; no registry
  access is required for pulling in Phase 2, but a `RUN` package-install scenario
  needs outbound FreeBSD mirror/package-repository access through the host stack.
- No manual `/etc/pf.conf` or `/etc/devfs.rules` edits are expected: `host-setup`
  owns its managed blocks in Phase 2.

## 🧪 Local Checks

```sh
make check-spelling
make check-docs
make check-yaml-ext
make check-file-length
make check-docker-compat
make vet
make test
make coverage-gate
```

CI also runs `make check-windows`, the FreeBSD cross-builds (amd64/arm64) and
the FreeBSD 14.5 E2E job. Fixture refreshes are separate reviewed changes with
updated FreeBSD version/command provenance.

## 👣 Operator Flow

### 🛠️ 1. Prepare a clean host with confirmation

```sh
bin/harry-potter host-setup --dry-run
bin/harry-potter host-setup -y
bin/harry-potter host-setup -y
```

- Interactive `host-setup --dry-run` displays checks, exact planned changes and
  asks for confirmation; declining exits non-zero with no changes.
- Without a terminal, no `-y`/`--yes` refuses with no changes; `-y`/`--yes`
  skips every prompt, including with `--dry-run`; `--dry-run` never writes.
- First `-y` creates datasets (including `layers`/`build`), data directory,
  loopback, managed `/etc/pf.conf` anchors and `/etc/devfs.rules` set with
  retained `.pre-harry-potter` backups; second `-y` reports no changes and exits
  0.
- Verify unrelated `/etc/pf.conf` lines are preserved, backups exist, SSH remains
  reachable after reload, and rollback instructions are documented.

### 🧾 2. Scaffold and select build files and profiles

```sh
mkdir demo && cd demo
hp init
# edit Jailfile or copy an unchanged Dockerfile into this directory
hp build -t demo:latest .
```

- `hp init` writes the commented starter `Jailfile` and next-step guidance;
  existing `Jailfile`/case variants are refused without `--force`.
- Selection precedence is `-f/--file` > case-insensitive deterministic discovery
  of `Jailfile` > `Potfile` > `Potionfile` > `Dockerfile`; no filesystem-order
  dependence, multiple case variants warn, selected path and mode are printed.
- Strict Docker mode applies to `Dockerfile`, `*.docker`, `*.dockerfiles` and
  `*.dockerfile`; BSD mode applies to Jailfile family names, BSD suffixes and
  unknown names. `--strict-docker-mode` and `--strict-bsd-mode` override the
  filename; both together fail before reading/mutation.
- Verify a Dockerfile builds unchanged in strict mode; naming it `Jailfile`
  switches to BSD mode and `--strict-docker-mode` restores Docker mode.

### 🏗️ 3. Build, cache and inspect a custom image

Create a context exercising the supported instructions and modifiers, for
example:

```dockerfile
FROM freebsd:14.5-RELEASE
ENV APP_HOME=/app
WORKDIR /app
COPY --chmod=644 --exclude=*.tmp app.conf /app/
ADD assets.tar.gz /app/assets/
USER app:app
LABEL org.example.role=web
MAINTAINER example@example.invalid
SHELL ["/bin/sh", "-c"]
RUN pkg install -y jq
ENTRYPOINT ["jq"]
CMD ["--version"]
```

(Adjust package installation/user to exist in the image or use a simple local
`ADD`/`COPY`/`RUN` command as appropriate for the clean-host smoke; the
validation checklist covers ownership, modes, exclusions, labels, user/shell
and the full command matrix with controlled fixtures.)

```sh
hp build -t demo:latest .
hp images
hp history demo:latest
hp tag demo:v1
hp run -d --name app demo:latest
hp ps
hp exec app /bin/sh -c 'echo ok; test "$(id -u)" = ...'
hp stop app
hp rm app
hp rmi demo:v1 demo:latest
```

- First build creates deterministic layer snapshots; they are listed in
  `history` with no `ENV` values/secrets.
- Repeat the build: selection/cache output reports reused layers, zero
  instructions execute and layer/image identities are unchanged.
- Change a copied file or modifier: only that layer and descendants rebuild;
  change an excluded `.tmp` file: cache remains hit.
- `--no-cache` executes every step again; a repeated identical result reuses the
  immutable layer, while differing external output fails cleanly as a conflict
  without overwriting immutable state.
- Built images inherit `ENV`, `WORKDIR`, `USER`, `SHELL`, `LABEL`,
  `MAINTAINER`, `ENTRYPOINT`/`CMD`; `hp run` applies the full Docker
  composition matrix including runtime argument override, shell-form
  `ENTRYPOINT` ignoring `CMD`/args, child `CMD` reset and missing-command error.
- Tags alias digest/layer chains without copying; removing one tag leaves the
  other tag, layers and any referencing jail usable; removing the last
  reference refuses while a jail or dependent image uses it and removes
  unreachable layers when safe. `history` works without root.

### 🚦 4. Verify error and deferred-syntax policy

- Malformed syntax, unknown instructions, invalid modifiers/JSON, missing
  `FROM`, bad archive entries and duplicate/bad flags fail with line/reason and
  no state/host residue.
- `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` in a build file warn with line,
  directive and Phase 3, are skipped, and produce a final summary warning; the
  build exits 0 and the image may differ from Docker.
- `ARG`, `ONBUILD`, heredocs, multiple `FROM`/multi-stage/`COPY --from`,
  `RUN --mount`/`--network`, `COPY --link`, remote/Git `ADD`, `xz`/`zstd`,
  `ADD --unpack`, wildcard/JSON forms, instruction substitution, unknown
  modifiers and `# escape=` fail before mutation naming Phase 6.
- BSD mode rejects absolute/`..` sources, root-escaping paths and implicit
  tar UID/GID, strips implicit setuid/setgid with a warning while honouring
  explicit special bits via `--chmod` with a warning, and enforces stricter
  archive bounds; strict Docker mode follows Docker semantics.
- Build FAIL injection: malformed/unsafe archive, copy failure, unknown
  `USER`/`--chown`, `RUN` non-zero/network failure/interrupt, busy ZFS or
  disk-full style failures clean working clone, jail, config, address and
  temporary resolver data, leave no image/tag, and retain completed layers.

### 🔁 5. Failure injection, crash and teardown

- Inject failures at working-clone create/apply/snapshot/rename/publish/build
  jail start and resolver injection; confirm next reconciling command reports or
  cleans stale `builds.json` resources and preserves completed layers.
- Stop/remove built-image jails, verify `ps` never showed ephemeral build jails,
  confirm no `hp-test` datasets, md devices, loopback aliases, pf anchors/rules,
  build configs, state, temporary resolver files or installed test binaries
  remain, while production host jails/SSH remain untouched.

## 🧪 Phase 2 Exit Checklist (amd64 and arm64)

Run the identical checklist on the pinned FreeBSD 14.5 amd64 host and a
FreeBSD 14.5 arm64 environment (native or emulated, recording environment,
hypervisor/emulator, patch level and architecture; the reproducible local QEMU
arm64 runner from HP-081 runs the same checklist). On each environment make two
independent clean passes: the automated E2E suite (`make build` and
`HP_E2E=1 scripts/e2e.sh`) from a clean host, then the scripted
`scripts/phase-exit.sh prepare`, `run`, reboot, `resume` and `clean` cycle from
a clean or freshly reset host. Commands, outputs, exit codes, results and
expected architecture-specific differences (`uname -m`, base archive
checksum/digest, package paths) are recorded side by side in the Phase 2 exit
report; the phase-exit transcripts capture branch, commit, architecture and
`freebsd-version -kru` for both environments.

- [ ] Clean host prepared only by `host-setup` (confirmation/`--dry-run`/`-y`,
      idempotence, backups/rollback path, unrelated pf lines preserved, SSH
      intact); no manual `pf`/`devfs` edits.
- [ ] `pull freebsd:14.5-RELEASE` verifies the architecture-specific base archive
      checksum/digest and extracts the base image on that architecture.
- [ ] `init`, discovery precedence/case variants, strict Docker/BSD modes and
      explicit mode-flag overrides; selected path/mode reported.
- [ ] Build with supported directives/modifiers, `LABEL`/`MAINTAINER`, full
      `ENTRYPOINT`/`CMD` matrix, cache hit/invalidation, excluded-file stability,
      `--no-cache`, network-dependent `RUN` on cache miss, deferred warnings and
      Phase 6 failures, failure cleanup and completed-layer reuse. Confirm the
      E2E suite injects and cleans up working-clone/apply/snapshot/rename/
      publish failures, build-jail start/resolver/network failures, host-setup
      validation/rollback and interrupted-build recovery.
- [ ] `tag`, `history`, `images`, `rmi` alias/shared-layer/reference rules;
      built image run/ps/exec/stop/rm and port publishing; no build jails in
      `ps`; no ENV/host-resolver leakage in layers/output/state.
- [ ] Clean teardown leaves no datasets/snapshots/clones, loopback aliases,
      anchors/rules, devfs blocks, build configs/state, binaries or temp files;
      production host state and SSH remain intact.
- [ ] Architecture-independent semantics, metadata, permissions, output
      schemas, exit statuses and error behaviour match; expected
      architecture-specific differences are documented. Emulation is functional
      parity only; any unverified required item blocks phase closure and the
      parity claim.

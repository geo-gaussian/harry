# 🧙 harry

[![CodeCov](https://codecov.io/gh/geo-gaussian/harry/branch/main/graph/badge.svg)](https://codecov.io/gh/geo-gaussian/harry)
[![Release](https://img.shields.io/github/v/release/geo-gaussian/harry)](https://github.com/geo-gaussian/harry/releases)
[![Docker-compatible features](https://img.shields.io/badge/Docker--compatible_features-53%2F74_%2872%25%29-blue)](docs/docker-compatibility.md)
[![License: BSD 3-Clause](https://img.shields.io/badge/License-BSD_3--Clause-blue.svg)](LICENSE)

**harry** (`harry`, alias `hp`) is a Go command-line tool for a FreeBSD jail manager. It aims to provide a unified interface for jail lifecycle, images, networks, volumes, and system monitoring.

> **Status:** **v0.2.0** was released on 26 December 2026; see
> [CHANGELOG.md](./CHANGELOG.md). It combines the clean-break rename from
> `harry-potter` to `harry` with Phase 1 core lifecycle, Phase 2 declarative
> builds and Phase 3 operational parity, verified by unit tests, the 100%
> per-package coverage gate, the FreeBSD 14.5 E2E suite and clean-host
> `amd64`/`arm64` phase-exit evidence. Follow the
> [v0.1.0 to v0.2.0 migration guide](docs/migration-v0.1-to-v0.2.md) before
> upgrading an existing host. Phase 3 adds full jail lifecycle control
> (`create`, `start`, `restart`, `rename`, `pause`, `unpause`, `kill`, `cp`,
> `attach`, `top`, `wait`, `prune` and `STOPSIGNAL`-aware `stop`),
> no-daemon observability
> (`logs`, `stats`, `events`, `system df`, `system info`), shared table, JSON
> and Go-template output, ZFS-backed named and anonymous volumes with bind
> mounts and `--volumes-from`, resource limits and `update`, jail-to-image
> `commit`/`diff`/`export`/`import`, `VOLUME`/`STOPSIGNAL`/`HEALTHCHECK`
> metadata, safe image, system and volume pruning and live build progress with
> `--quiet` and `--progress`. See the
> [Phase 3 quickstart](specs/003-operational-parity/quickstart.md) for the
> validation flow and clean-host exit report, and the
> [compatibility reference](docs/docker-compatibility.md) for per-feature
> evidence.
>
> Phase 1 lifecycle and port flows and the Phase 2 build, profile, cache,
> tag/history, built-image and clean-host ownership flows passed the FreeBSD
> 14.5 E2E suite and the clean-host phase-exit checklist on `amd64` and `arm64`;
> the side-by-side evidence is in the
> [Phase 2 exit report](specs/002-declarative-builds/quickstart.md#-phase-2-exit-report).
> `harry init` writes the commented starter `Jailfile` and refuses
> case-insensitive overwrite without `--force`. `harry host-setup` owns its
> delimited `/etc/pf.conf`, `/etc/devfs.rules` and `/etc/rc.conf.d/netif`
> blocks with backups, validation, rollback and confirmation. `harry build`
> selects a `Jailfile` or Dockerfile deterministically, supports strict Docker
> and BSD modes, applies the supported directives and `COPY`/`ADD` modifiers,
> caches immutable ZFS layers, streams live plan, cache, step, warning and
> result progress, supports `--quiet` and `--progress auto|plain|tty|rawjson`,
> and rejects Phase 6 syntax before mutation. `--runtime` selects the
> entry-point or run-control jail configuration; entry-point jails record their
> exit status and `ps -a` reports `exited (code)`, while run-control mode boots
> `/etc/rc` and shuts services down with `/etc/rc.shutdown`. `--rm` remains a
> follow-up. Attached `run -i` and `exec -i` inherit the host's standard
> streams, and `-t` requires a terminal; raw mode and window resizing are
> deferred by R-8. Crash recovery, build failure cleanup, lifecycle, volume and
> mount rollback, observability, jail-to-image, limits, runtime-directive,
> prune and build-output failures are E2E-verified. Port publishing is
> E2E-verified on the host-local path and verified on the external LAN path
> during the pinned hardware phase-exit run recorded in the
> [Phase-Exit Report](specs/001-mvp-core/quickstart.md#-phase-exit-report).
> Phase 4 virtual networks, Phase 5 registry and image save/load distribution
> and Phase 6 advanced build syntax remain planned; examples for later phases
> describe the intended interface and unimplemented commands or flags fail
> explicitly before mutation. [BRD.md](./BRD.md) records the phased plan.

📚 Documentation and spike evidence: <https://geo-gaussian.github.io/harry/>

Tracked Docker-compatible features and their verification status are listed in
[docs/docker-compatibility.md](docs/docker-compatibility.md). The
[Jailfile reference](docs/jailfile-reference.md) documents the supported
instructions, modifiers, profiles, deferred syntax and runtime command
composition with examples. The [CLI reference](docs/cli-reference.md) is
generated from the command tree by `make docs`. Release history is recorded in
[CHANGELOG.md](./CHANGELOG.md).

## ✨ Intended Features

Phases refer to the delivery plan in [BRD.md](./BRD.md).

| Feature | Description | Phase |
| --- | --- | --- |
| **Familiar CLI** | Identical command structure and flags to what experienced system operators already know. | 1 |
| **Jail lifecycle** | Create, start, stop, restart, pause, kill, remove jails and inspect their state. | 1 (core), 3 (full) |
| **Image management** | Fetch base images, build custom jail images from a `Jailfile`, tag, push, save, and load. | 1 (base), 2 (build), 5 (registry) |
| **Virtual networking** | Define virtual networks backed by `epair(4)` and `bridge(4)`, connect jails at runtime. | 4 |
| **Persistent volumes** | Manage named volumes via `nullfs` mounts or ZFS datasets. | 3 |
| **Resource limits** | Enforce CPU and memory quotas through FreeBSD's `rctl(8)` subsystem. | 3 |
| **Port forwarding** | Expose jail services to the host network through `pf(4)` rules. | 1 |
| **Structured output** | Format any listing as a table, JSON, or Go template string. | 3 |
| **System overview** | Disk usage, live event stream, and system-wide prune. | 3 |

## 📋 Intended Runtime Requirements

These requirements apply to all implemented commands; the clean-host Phase 2
and Phase 3 exits verified FreeBSD 14.5 `amd64` and `arm64` functional parity,
with emulation recorded as functional evidence rather than a performance claim.

- FreeBSD `14.5-RELEASE` and its patch levels on `amd64` or `arm64`; older
  releases are unsupported
- Root; implemented mutating commands fail early when the process is not
  privileged, while `ps`, `images`, `history` and `version` remain usable. The
  CLI does not drop privileges and must not be installed setuid or setgid
- ZFS required (`kern.features.zfs=1`) for image layering, cloning, and snapshots
- `pf(4)` enabled for port forwarding
- Phase 1 addresses jails on a dedicated loopback interface; virtual network
  stacks arrive in Phase 4

## 🗺️ Roadmap

| Phase | Focus | Status |
| --- | --- | --- |
| **1 — MVP core** | `host-setup`, base image `pull`, `run`/`ps`/`exec`/`stop`/`rm`, `images`/`rmi`, dual runtime modes, `pf` port mapping, durable state. | Complete — hardware phase-exit run recorded; `--rm` remains a follow-up |
| **2 — Builds** | `init` scaffolding, Docker-compatible Jailfile directives (`LABEL` and `MAINTAINER` included) and modifiers, Docker/BSD build modes, layer caching, tags/history, clean-host `host-setup` ownership and compatibility docs. | Complete — unit tests, FreeBSD 14.5 `amd64`/`arm64` E2E and the clean-host Phase 2 exit evidence are recorded in the [Phase 2 report](specs/002-declarative-builds/quickstart.md#-phase-2-exit-report) |
| **3 — Operational parity** | Remaining jail commands, logs, statistics, events, structured output, volumes and `VOLUME`, `STOPSIGNAL`/`HEALTHCHECK`, `rctl` limits, jail-to-image transfer, pruning, system inspection and live build progress. | Complete — unit tests, FreeBSD 14.5 `amd64`/`arm64` E2E and clean-host exit evidence are recorded in the [Phase 3 exit report](specs/003-operational-parity/quickstart.md#-phase-3-exit-report) |
| **4 — Virtual networking** | `epair(4)`/`bridge(4)` networks and VNET jails. | Planned |
| **5 — Distribution** | Registry pull/push/login/logout/search, image save/load and metadata distribution. | Planned |
| **6 — Advanced builds** | `ARG`, `ONBUILD`, heredocs, BuildKit modifiers, remote/Git `ADD`, `xz`/`zstd`, `--unpack`, wildcard/JSON forms, instruction substitution, multi-stage builds and remaining Dockerfile compatibility. | Planned — unscheduled |

The current release is v0.2.0, covering Phases 1–3: the v0.1.0 MVP baseline
plus Phase 3 operational parity under
[specs/003-operational-parity](specs/003-operational-parity/) with identical
clean-host `amd64`/`arm64` exit evidence. Later phases remain planned and
require their own reviewed specifications.
See [BRD.md](./BRD.md) for requirements, acceptance criteria, and the rationale
for this order. Work is tracked in GitHub issues and the `harry CLI` project
board.

## 📦 Installation

```sh
git clone https://github.com/geo-gaussian/harry.git
cd harry
make build
make install   # installs harry and creates the hp symlink in /usr/local/bin
```

GitHub is the canonical repository for v0.2.0 and planned releases, and the Go
module path is `github.com/geo-gaussian/harry`. A move to Codeberg may follow
after v0.2.0; the module path and import paths change with it.

### 🔗 Command aliases

The canonical binary is `harry`. One handy `hp` symlink is created at install time:

| Alias    | Resolves to |
|----------|-------------|
| `hp`     | `harry`     |

## 🚀 Quick Start

The Phase 1, 2 and 3 commands work: `harry host-setup`, `harry pull`,
`harry init`, `harry build`, `harry tag`, `harry history`, `harry create`,
`harry run` (including `-p`, `-i`, `-t`, `-v` and `--volumes-from`),
`harry start`, `harry restart`, `harry rename`, `harry pause`, `harry unpause`,
`harry kill`, `harry cp`, `harry attach`, `harry top`, `harry wait`, `harry ps`,
`harry exec`, `harry logs`, `harry stats`, `harry events`, `harry inspect`,
`harry port`, `harry stop`, `harry rm`, `harry update`, `harry commit`,
`harry diff`, `harry export`, `harry import`, `harry images`, `harry rmi`,
`harry volume`, `harry jail prune`, `harry image prune`, `harry system df`,
`harry system info`, `harry system events` and `harry system prune`.
`--rm`, network commands, registry distribution, image `save`/`load` and
remote URL import remain planned or unsupported and fail explicitly before
mutation. Start with a prepared FreeBSD host.

```sh
# Prepare the host: datasets, loopback, pf and devfs managed blocks
harry host-setup

# Pull a base image
harry pull freebsd:14.5-RELEASE

# Run a jail interactively
harry run -it freebsd:14.5-RELEASE /bin/sh

# Run a jail in the background with a name
harry run -d --name web01 --ip 10.0.0.10 freebsd:14.5-RELEASE /usr/local/sbin/nginx

# Publish jail port 80 on host port 8080
harry run -d --name web -p 8080:80 freebsd:14.5-RELEASE /usr/local/sbin/nginx
fetch -qo - http://127.0.0.1:8080/

# List running jails
harry ps

# Tail logs from a running jail
harry logs -f web01

# Execute a command inside a running jail
harry exec web01 pkg install -y curl

# Stop and remove the jail
harry stop web01
harry rm web01

# List local images and remove an unreferenced one with its snapshots
harry images
harry rmi freebsd:14.5-RELEASE

# Scaffold a Jailfile in the current directory
harry init

# Build a custom image from a Jailfile, inspect history and add a tag
harry build -t myapp:latest .
harry history myapp:latest
harry tag myapp:latest myapp:v1

# Rebuild without reusing cached layers
harry build --no-cache -t myapp:latest .

# Create a persistent volume, create and control a jail, and inspect it
harry volume create data
harry create --name app --memory 256m -v data:/var/lib/app myapp:latest /bin/sh -c 'sleep 30'
harry start app
harry inspect --format json app
harry logs --tail 20 app
harry update --memory 512m app
harry commit -m snapshot app myapp:snapshot
harry export -o app.tar app
harry import app.tar myapp:imported
harry stop app
harry rm -v app
harry volume rm data

# Show system-wide disk usage, host information and recent events
harry system df
harry system info
harry system events --since 1m
```

Phase 1 covers `host-setup`, `pull`, `run` (including `-p`), `ps`, `exec`,
`stop`, `rm`, `images` and `rmi`; Phase 2 adds `init`, `build`, `tag` and
`history`; Phase 3 adds full lifecycle control, observability, structured
output, volumes and mounts, limits, jail-to-image transfer, runtime directives,
pruning and build progress. Virtual networks, registry distribution and
advanced build syntax remain later phases; see [BRD.md](./BRD.md).

## 🛠️ Management commands

`harry host-setup` prepares the host and must run first. The `jail`, `image`,
`volume` and `system` command groups below are implemented except commands
explicitly noted as later-phase placeholders; `network` commands are Phase 4
placeholders. Unimplemented commands and unsupported flags return explicit
errors without mutation. See [BRD.md](./BRD.md) for later phases.

### 🔒 `jail` — manage jails

Aliases: `container`, `pot`

```
harry jail attach    Attach to a running jail's stdio
harry jail commit    Create an image from a jail's current state
harry jail cp        Copy files between host and jail
harry jail create    Create a jail without starting it
harry jail diff      Show filesystem changes in a jail
harry jail exec      Run a command in a running jail
harry jail export    Export a jail filesystem as a tar archive
harry jail inspect   Show detailed jail information
harry jail kill      Send a signal to a running jail
harry jail logs      Fetch jail log output
harry jail ls        List jails
harry jail pause     Suspend all processes in a jail
harry jail port      List port mappings for a jail
harry jail prune     Remove all stopped jails
harry jail rename    Rename a jail
harry jail restart   Restart a jail
harry jail rm        Remove one or more jails
harry jail run       Create and start a jail from an image
harry jail start     Start a stopped jail
harry jail stats     Live resource usage statistics
harry jail stop      Stop a running jail
harry jail top       Show processes running inside a jail
harry jail unpause   Resume a paused jail
harry jail update    Update resource limits of a running jail
harry jail wait      Wait for a jail to exit
```

### 🖼️ `image` — manage images

`pull` fetches official FreeBSD base archives; registry pulls arrive in Phase 5.
`build`, `tag`, `history`, `ls`, `rm`, `inspect`, `import` and `prune` operate on
local images; `save` and `load` remain later-phase commands.

```
harry image build         Build an image from a Jailfile
harry image history       Show layer history of an image
harry image import        Import a tarball as a new image
harry image inspect       Show detailed image information
harry image load          Load an image from a tar archive or stdin
harry image ls            List locally available images
harry image prune         Remove unused images
harry image pull          Pull an image from a registry
harry image push          Push an image to a registry
harry image rm            Remove one or more images
harry image save          Save images to a tar archive
harry image tag           Create a new tag for an image
```

### 🌐 `network` — manage networks

```
harry network connect     Connect a jail to a network
harry network create      Create a virtual network
harry network disconnect  Disconnect a jail from a network
harry network inspect     Show detailed network information
harry network ls          List networks
harry network prune       Remove unused networks
harry network rm          Remove one or more networks
```

### 💾 `volume` — manage volumes

```
harry volume create       Create a named volume
harry volume inspect      Show detailed volume information
harry volume ls           List volumes
harry volume prune        Remove unused volumes
harry volume rm           Remove one or more volumes
```

### ⚙️ `system` — system-wide operations

```
harry system df           Show disk usage by images, jails, and volumes
harry system events       Stream real-time jail events
harry system info         Display host and runtime information
harry system prune        Remove all unused resources
```

## ⚡ Top-level shorthands

Every frequently used command is also available directly at the top level, without the management group prefix. The list includes Phase 4 and Phase 5 placeholders for compatibility; unimplemented `network`, `load`, `login`, `logout`, `push`, `save` and `search` shorthands fail explicitly:

```
harry attach      harry commit      harry cp          harry create
harry diff        harry events      harry exec        harry export
harry history     harry images      harry import      harry info
harry inspect     harry kill        harry load        harry login
harry logout      harry logs        harry pause       harry port
harry ps          harry pull        harry push        harry rename
harry restart     harry rm          harry rmi         harry run
harry save        harry search      harry start       harry stats
harry stop        harry tag         harry top         harry unpause
harry update      harry wait        harry build       harry volumes
```

## 📄 Jailfile

A `Jailfile` defines the steps to build a jail image, analogous to a
`Dockerfile`. Supported instructions are `FROM`, `RUN`, `COPY`, `ADD`,
`ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`,
`ENTRYPOINT`, `CMD` and the Phase 3 runtime directives `VOLUME`, `STOPSIGNAL`
and `HEALTHCHECK`; `COPY` and `ADD` accept `--chown`, `--chmod` (octal and
symbolic) and `--exclude`. Phase 2 `ADD` is limited to local files and
content-detected uncompressed, gzip and bzip2 tar archives; remote/Git sources,
`xz`/`zstd`, `--unpack`, wildcard/JSON source forms and instruction environment
substitution are deferred to Phase 6. The
[Jailfile reference](docs/jailfile-reference.md) gives the full syntax,
modifier, profile and runtime-composition reference with examples; the
[compatibility reference](docs/docker-compatibility.md) tracks status by
domain.

`harry build` uses `-f/--file` when given, then searches case-insensitively and
deterministically for `Jailfile`, `Potfile` and `Dockerfile`
without relying on filesystem order. `Dockerfile`, `*.docker`, `*.dockerfiles`
and `*.dockerfile` select strict Docker mode; the Jailfile family, BSD suffixes
and unknown names select BSD mode. `--strict-docker-mode` and
`--strict-bsd-mode` override the filename and cannot be combined. BSD mode
shares the Dockerfile grammar and runtime rules while applying stricter safety
in the documented areas and reserving room for FreeBSD-specific extensions.
`VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` are validated, inherited and reported
by inspection and history. Structural Phase 6 syntax fails naming its phase,
and unknown or malformed syntax always fails. `harry init` scaffolds a
commented starter `Jailfile` in the current directory, analogous to
`docker init`, and refuses case-insensitive overwrite without `--force`. The
following example assumes `app.conf` and `sites.tar.gz` (a local gzip tar
archive) are in the build context and the base image has been pulled with
`harry pull freebsd:14.5-RELEASE`:

```dockerfile
FROM freebsd:14.5-RELEASE

ENV APP_HOME=/app
WORKDIR /app
RUN printf 'ready\n' > index.html
COPY --chown=daemon:daemon --chmod=640 --exclude=*.tmp app.conf ./app.conf
ADD --chown=root:wheel --chmod=644 sites.tar.gz ./sites/
LABEL org.example.role=web
MAINTAINER example@example.invalid
EXPOSE 8080/tcp
SHELL ["/bin/sh", "-c"]
ENTRYPOINT ["/bin/sh", "-c"]
CMD ["echo ready"]
```

The supported `COPY`/`ADD` modifiers are `--chown` (named or numeric IDs),
`--chmod` (octal or symbolic) and repeatable `--exclude` patterns. `--strict-docker-mode`
and `--strict-bsd-mode` select an explicit profile for a build; `-f/--file`
selects an explicit build file. Phase 6 syntax and malformed instructions fail
before mutation, while runtime directives are validated and recorded as image
metadata.

Jails support two runtime modes: `run-control` (`rc`, `run-commands`), which
boots `/etc/rc` for full userland services, and `entry-point` (`ep`), which
runs a single foreground process and stops the jail when that process exits.
`entry-point` is the default.

## 🔧 Configuration

The CLI reads `~/.harry/config.yaml` on startup and refuses to run when
the file is invalid. Settings resolve as command-line flag, `HARRY_`
environment variable, configuration file, built-in default. These names are a
clean break from the earlier `harry-potter` paths and `HARRY_POTTER_*` prefix:
move the configuration, state, log and image-mirror paths and environment
variables manually; no legacy fallback is provided. Unknown keys and removed
v0.2.0 keys such as `data_dir`, `zfs.enabled`, `stop.signal` and `templates.*`
are rejected before mutation. The runtime identifiers are also a
clean break: the `harry` pf anchor, `# BEGIN harry`/`# END harry` managed blocks,
`.pre-harry` backups, `.harry.tmp` temporary files, the `harry` devfs ruleset
and the `zroot/harry/images` dataset layout replace the v0.1.0 names. v0.1.0
host blocks, anchors, rulesets and datasets require manual migration with
backups; nothing is deleted or renamed automatically. Follow the
[v0.1.0 to v0.2.0 migration guide](docs/migration-v0.1-to-v0.2.md) for exact
backup, verification and rollback steps. The following illustrates the
Phase 4 nested configuration schema; state and log directories default under
the operator's home directory:

```yaml
paths:
  state: ~/.harry/state
  log: ~/.harry/logs

zfs:
  dataset: zroot/harry

network:
  jail:
    # Legacy loopback identifier used for migration diagnostics.
    interface: lo1
    # IPv4 CIDR used by the default VNET network.
    cidr: 10.0.0.0/24
  # Host NIC used by pf redirects; never used for jail addressing.
  published-interface: em0

stop:
  timeout: 10s

images:
  mirror: https://download.freebsd.org/releases
```

Pass a custom path with the global `--config` flag.

## 🧑‍💻 Development

See [DEVELOPMENT.md](./DEVELOPMENT.md) for setup, checks, the optional Git hook,
and the spec-driven workflow. The runtime is FreeBSD-only; development hosts can
be any OS with Go and a POSIX shell. Windows contributors use WSL2 for the POSIX
make targets and scripts and run `go test` natively. Run the tests locally on
your host; CI runs Linux and FreeBSD only. [BRD.md](./BRD.md) is the phased
requirements baseline and [ARCHITECTURE.md](./ARCHITECTURE.md) describes the
current structure and planned architecture; [CONTRIBUTING.md](./CONTRIBUTING.md)
and [AGENTS.md](./AGENTS.md) provide contributor and agent guidance.

```sh
make build   # compile to bin/harry
make tidy    # go mod tidy
make fmt     # gofmt
make vet     # go vet
make test    # race-enabled Go tests
make coverage  # race-enabled tests with coverage.out
make coverage-gate  # fail when any package is below 100% statement coverage
make check-fmt   # verify Go formatting without modifying files
make check-yaml-ext  # reject project-authored YAML files with a .yml extension
make check-docs  # check relative Markdown links
make check-line-length  # enforce .editorconfig line lengths
make check-windows  # cross-build the Go code for Windows
make check-spelling  # British English spelling (requires Node.js and pnpm)
```

The Makefile's `build`, `install`, `uninstall`, `check-fmt`, `check-yaml-ext`,
`check-docs`, `check-line-length` and `check-windows` targets delegate to POSIX
programs under `scripts/`.

## 📜 License

See [LICENSE](LICENSE).

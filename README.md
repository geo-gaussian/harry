# 🧙 harry

<!-- cspell:ignore groupmod sysvshm sysvsem sysvmsg sysvipc -->

[![CodeCov](https://codecov.io/gh/geo-gaussian/harry/branch/main/graph/badge.svg)](https://codecov.io/gh/geo-gaussian/harry)
[![Release](https://img.shields.io/github/v/release/geo-gaussian/harry)](https://github.com/geo-gaussian/harry/releases)
[![Docker-compatible features](https://img.shields.io/badge/Docker--compatible_features-57%2F76_%2875%25%29-blue)](docs/docker-compatibility.md)
[![License: BSD 3-Clause](https://img.shields.io/badge/License-BSD_3--Clause-blue.svg)](LICENSE)

**harry** (`harry`, alias `hp`) is a Go command-line tool for a FreeBSD jail manager. It aims to provide a unified interface for jail lifecycle, images, networks, volumes, and system monitoring.

> **Status:** **v0.2.0** (26 December 2026) delivered Phases 1–3 — core jail
> lifecycle, declarative builds and operational parity. Phase 4 — rootless
> privilege separation, virtual networking, typed private-namespace
> capabilities and live build `RUN` output — is implemented in this checkout
> and verified by unit tests, the 100% per-package coverage gate, FreeBSD 14.5
> E2E and cross-builds; clean-host `amd64`/`arm64` Phase 4 exit evidence remains
> to be recorded. The narrow root-owned `potter` helper service is the only
> background process; there is no general-purpose daemon or observability
> collector. Phases 5–6 remain planned. See
> [project status and validation details](docs/status.md), follow the
> [v0.1.0 to v0.2.0 migration guide](docs/migration-v0.1-to-v0.2.md) for the
> rename and the
> [v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md) before
> upgrading a Phase 3 host.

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
| **Virtual networking** | Define helper-managed `epair(4)`/`bridge(4)` networks, attach VNET jails, and publish ports with `pf(4)`. | 4 |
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
- Root only for `harry helper setup` and `harry helper repair`. Normal commands
  run as an unprivileged operator in group `harry` through the root-owned
  `potter` helper over `/var/run/harry/potter.sock`; they fail closed when the
  helper or socket is unavailable. The CLI is never setuid or setgid
- ZFS required (`kern.features.zfs=1`) for image layering, cloning, volumes and
  snapshots
- `pf(4)` enabled for port forwarding and VNET outbound NAT; `epair(4)` and
  `bridge(4)` available for managed networks and VNET jails
- Operator state and logs live under `~/.harry/state` and `~/.harry/logs`
  (`0700` directories, `0600` files); root helper policy and state live in
  `/usr/local/etc/harry/potter.yaml` and `/var/db/potter`. `potter` is a narrow
  foreground helper started by rc.d; there is no general-purpose daemon,
  scheduler, remote API or background observability collector

## 🗺️ Roadmap

| Phase | Focus | Status |
| --- | --- | --- |
| **1 — MVP core** | `host-setup`, base image `pull`, `run`/`ps`/`exec`/`stop`/`rm`, `images`/`rmi`, dual runtime modes, `pf` port mapping, durable state. | Complete — hardware phase-exit run recorded; `--rm` remains a follow-up |
| **2 — Builds** | `init` scaffolding, Docker-compatible Jailfile directives (`LABEL` and `MAINTAINER` included) and modifiers, Docker/BSD build modes, layer caching, tags/history, clean-host `host-setup` ownership and compatibility docs. | Complete — unit tests, FreeBSD 14.5 `amd64`/`arm64` E2E and the clean-host Phase 2 exit evidence are recorded in the [Phase 2 report](specs/002-declarative-builds/quickstart.md#-phase-2-exit-report) |
| **3 — Operational parity** | Remaining jail commands, logs, statistics, events, structured output, volumes and `VOLUME`, `STOPSIGNAL`/`HEALTHCHECK`, `rctl` limits, jail-to-image transfer, pruning, system inspection and live build progress. | Complete — unit tests, FreeBSD 14.5 `amd64`/`arm64` E2E and clean-host exit evidence are recorded in the [Phase 3 exit report](specs/003-operational-parity/quickstart.md#-phase-3-exit-report) |
| **4 — Virtual networking** | `epair(4)`/`bridge(4)` networks and VNET jails, rootless helper boundary, typed capabilities and live build output. | Implemented — unit, adapter and FreeBSD 14.5 E2E coverage complete; clean-host exit verification is tracked in the [Phase 4 quickstart](specs/004-rootless-virtual-networking/quickstart.md) |
| **5 — Distribution** | Registry pull/push/login/logout/search, image save/load and metadata distribution. | Planned |
| **6 — Advanced builds** | `ARG`, `ONBUILD`, heredocs, BuildKit modifiers, remote/Git `ADD`, `xz`/`zstd`, `--unpack`, wildcard/JSON forms, instruction substitution, multi-stage builds and remaining Dockerfile compatibility. | Planned — unscheduled |

The current release is v0.2.0, covering Phases 1–3: the v0.1.0 MVP baseline
plus Phase 3 operational parity under
[specs/003-operational-parity](specs/003-operational-parity/) with identical
clean-host `amd64`/`arm64` exit evidence. Phase 4 is implemented under
[specs/004-rootless-virtual-networking](specs/004-rootless-virtual-networking/)
and the
[v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md) covers the
clean-break helper, configuration, state and VNET changes. Phases 5–6 remain
planned and require their own reviewed specifications.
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

The Phase 1–4 commands work: `harry host-setup`, `harry pull`,
`harry init`, `harry build`, `harry tag`, `harry history`, `harry create`,
`harry run` (including `-p`, `-i`, `-t`, `-v`, `--volumes-from`, `--network`
and `--cap-add`/`--cap-drop`), `harry start`, `harry restart`, `harry rename`,
`harry pause`, `harry unpause`, `harry kill`, `harry cp`, `harry attach`,
`harry top`, `harry wait`, `harry ps`, `harry exec`, `harry logs`,
`harry stats`, `harry events`, `harry inspect`, `harry port`, `harry stop`,
`harry rm`, `harry update`, `harry commit`, `harry diff`, `harry export`,
`harry import`, `harry images`, `harry rmi`, `harry volume`,
`harry network`, `harry jail prune`, `harry image prune`, `harry system df`,
`harry system info`, `harry system events` and `harry system prune`.
`--rm`, registry distribution, image `save`/`load` and remote URL import remain
planned or unsupported and fail explicitly before mutation.

Install the narrow root-owned helper once as root and add your operator account
to group `harry`; then run normal commands as that unprivileged operator:

```sh
# Root bootstrap: install the potter helper service and managed roots
harry helper setup -y
pw groupmod harry -m <operator>

# As the operator in group harry:
harry host-setup
```

```sh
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

# Stream live RUN output and retain successful terminal scrollback only
harry build --keep-run-output -t myapp:latest .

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

# Create a managed VNET network and run with private SysV IPC capabilities
harry network create appnet --subnet 10.60.0.0/24
harry run -d --name api --network appnet --cap-add sysvipc freebsd:14.5-RELEASE /bin/sh -c 'sleep 300'
harry inspect --format json api
harry stop api
harry rm api
harry network rm appnet

# Show system-wide disk usage, host information and recent events
harry system df
harry system info
harry system events --since 1m
```

Phase 1 covers `host-setup`, `pull`, `run` (including `-p`), `ps`, `exec`,
`stop`, `rm`, `images` and `rmi`; Phase 2 adds `init`, `build`, `tag` and
`history`; Phase 3 adds full lifecycle control, observability, structured
output, volumes and mounts, limits, jail-to-image transfer, runtime directives,
pruning and build progress; Phase 4 replaces the root CLI with the unprivileged
operator helper workflow, adds managed VNET networks and typed private-namespace
capabilities, and streams live `RUN` output. Registry distribution, image
`save`/`load` and advanced build syntax remain later phases; see
[BRD.md](./BRD.md).

## 🛠️ Management commands

`harry host-setup` prepares the host through the helper and must run first.
The `jail`, `image`, `network`, `volume` and `system` command groups below are
implemented except commands explicitly noted as later-phase placeholders.
Unimplemented commands and unsupported flags return explicit errors without
mutation. See [BRD.md](./BRD.md) for later phases.

### 🔐 Rootless helper and operator state

`harry helper setup` is root-only and idempotent: it creates or repairs the
`harry` group, `/usr/local/etc/harry/potter.yaml` (`0600`), `/var/db/potter`
(`0700`), `/var/run/harry/jails` (`0700`), the root-owned `rc.d` service
`potter` and its enable flag, manages the configured dataset root, and starts
`potter`. The helper is the narrow foreground service started by rc.d; it
authenticates every Unix-socket caller with kernel peer credentials, accepts
only closed typed operations scoped to managed roots, journals mutations and
redacts audit details. Normal commands run as an unprivileged operator in group
`harry` and fail closed when the helper is stopped or unavailable. Root-only
`harry helper repair --dry-run|-y [--transfer KIND:ID=UID]` reconciles helper
records, leases, journals, network plumbing, anchors and datasets without being
called automatically by normal commands.

### 🧩 Typed private-namespace capabilities

`harry run` and `harry create` accept repeatable comma-separated `--cap-add`
and `--cap-drop` tokens from the closed canonical set `sysvshm`, `sysvsem`,
`sysvmsg` and the `sysvipc` aggregate alias. Capabilities start empty, are
persisted sorted in `jails.json` v3, survive start/restart, and appear in
`harry inspect`; drop wins over add and capabilities are immutable after
creation. The helper renders only private-namespace parameters
(`sysvshm = "new";`, `sysvsem = "new";`, `sysvmsg = "new";`), gates requests
against root policy `policy.allowed_capabilities` and rejects
`allow.sysvipc`, `inherit`, `ALL`, mixed case, blank values and raw parameters
before mutation. Each enabled capability isolates the jail from host and other
jails' System V IPC keys; a missing capability leaves the FreeBSD default
disabled. Administrators still monitor host kernel IPC resource use and may
remove capabilities from policy to deny them.

### 📣 Live build `RUN` output

`harry build` streams helper-audited `RUN` stdout/stderr through typed frames.
In terminal `auto`/`tty` mode the CLI shows a bounded rolling tail (at most 8
lines), clears successful output when the step completes, always retains a
bounded redacted failure tail, and supports terminal scrollback retention with
`--keep-run-output`. `plain` emits ordered lines, `rawjson` emits NDJSON `log`
records (`type`, `step`, `total`, `stream`, `data`, `truncated`), and `--quiet`
suppresses progress and takes precedence over both flags. Image `ENV` values
are redacted across chunk/line boundaries, ANSI/control/CR/binary output is
sanitised, lines are bounded to 4096 bytes, and `RUN` output is never persisted
in state, events, image metadata, cache, logs or helper audit. Cache hits emit
no `RUN` output; rebuilds and `--no-cache` stream again; cancellation, closed
stdout and helper disconnect clean build resources. `RUN` steps also receive
transient `ASSUME_ALWAYS_YES=yes` for non-interactive `pkg` installs unless
overridden by image `ENV` or the command, without persisting that value.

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

Managed networks use one `bridge(4)` and `epair(4)` pairs per membership with
validated IPv4 subnet/gateway/range, deterministic IPAM and helper-owner
authorisation. `run`/`create` accept repeatable `--network NAME` and
`--network-alias ALIAS`; omitting `--network` uses the non-removable default
network `harry` seeded from `network.jail.cidr`. External networks install
outbound NAT/pass rules in `harry/net-<id>` and forwarding; internal networks
do not. `disconnect --force` removes the primary network's redirects, in-use
networks are protected from `rm`/`prune`, and failures roll back epairs,
bridge members, leases, anchors and state. Legacy loopback-alias records are
retained only for inspection/migration and rejected by start/run/connect.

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

Every frequently used command is also available directly at the top level, without the management group prefix. Phase 5 placeholders (`load`, `login`, `logout`, `push`, `save` and `search`) remain visible for compatibility and fail explicitly before mutation:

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
metadata. `RUN` steps execute in ephemeral VNET build jails through the helper
with temporary resolver injection and address leases; the live output is
streamed to the owning operator and cleaned up without persistence. Package
installs receive a transient `ASSUME_ALWAYS_YES=yes` default unless the image
`ENV` or command overrides it, and explicit image or command overrides win
without entering cache identity or metadata.

Jails support two runtime modes: `run-control` (`rc`, `run-commands`), which
boots `/etc/rc` for full userland services, and `entry-point` (`ep`), which
runs a single foreground process and stops the jail when that process exits.
`entry-point` is the default. New jails use VNET networking; the optional
runtime allowlist, `--network`, `--ip` and `--network-alias` are described
above and in the [Phase 4 quickstart](specs/004-rootless-virtual-networking/quickstart.md).

## 🔧 Configuration

The CLI reads `~/.harry/config.yaml` (or `--config PATH`) on startup and
refuses invalid files before mutation. Settings resolve as command-line flag,
`HARRY_` environment variable, configuration file, built-in default. The
Phase 4 schema is a clean break from v0.2.0 root-oriented keys and v0.1.0
names: unknown keys, removed keys such as `data_dir`, `zfs.enabled`,
`zfs.pool`, `stop.signal`, `stop.timeout_seconds`, `templates.*` and
`network.loopback_*`/`network.external_interface`, and legacy `HARRY_*`
environment names are rejected with replacement guidance; no fallback is
provided. The `harry` pf anchor and managed blocks, `.pre-harry` backups,
`.harry.tmp` temporaries, `[harry=N]` devfs ruleset and `zroot/harry` dataset
layout remain from v0.2.0.

State and logs are operator-private (`0700` directories, `0600` files) under
`~/.harry/state` and `~/.harry/logs`; root helper policy and state live in
`/usr/local/etc/harry/potter.yaml` (`0600`) and `/var/db/potter` (`0700`).
Create the state and log directories as the operator before first use. Follow
the [v0.1.0 to v0.2.0 migration guide](docs/migration-v0.1-to-v0.2.md) for the
rename and the
[v0.2.0 to v0.3.0 migration guide](docs/migration-v0.2-to-v0.3.md) for the
Phase 4 helper, configuration, state, VNET and capability migration. The
nested schema is:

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

Environment overrides map nested keys to uppercase underscore names:
`HARRY_PATHS_STATE`, `HARRY_PATHS_LOG`, `HARRY_ZFS_DATASET`,
`HARRY_NETWORK_JAIL_INTERFACE`, `HARRY_NETWORK_JAIL_CIDR`,
`HARRY_NETWORK_PUBLISHED_INTERFACE`, `HARRY_STOP_TIMEOUT` and
`HARRY_IMAGES_MIRROR`. `paths.state` and `paths.log` must be owned by the
operator with mode `0700`, must not be symlinks, and may not use the legacy
`/var/db/harry` or `/var/log/harry` paths. Pass a custom path with the global
`--config` flag. Root helper policy independently controls allowed dataset
roots, host files, runtime directories, network ranges, published interfaces
and `policy.allowed_capabilities`.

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
make check-spelling  # British English spelling (requires Panini)
```

The Makefile's `build`, `install`, `uninstall`, `check-fmt`, `check-yaml-ext`,
`check-docs`, `check-line-length` and `check-windows` targets delegate to POSIX
programs under `scripts/`.

## 📜 License

See [LICENSE](LICENSE).

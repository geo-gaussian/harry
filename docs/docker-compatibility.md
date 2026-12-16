# 🧭 Docker Compatibility

This reference tracks the Docker-compatible surface of harry-potter. It is the
source of truth for the README compatibility badge and is updated in the same
change as every verified feature. Planned rows describe intent and are not
evidence that a feature exists.

**Last reviewed:** 16 December 2026.

## 📐 Status and Percentage

- **Supported** — implemented and verified by unit tests, plus E2E or hardware
  phase-exit evidence where host operations are involved.
- **Partial** — implemented with a documented limitation.
- **Planned** — scheduled for the stated phase; not yet implemented or verified.
- **Out of scope** — not planned unless [BRD.md](../BRD.md) is amended.

The badge counts
`Supported / (Supported + Partial + Planned)` across the tables below, rounded
to the nearest whole percent. Out-of-scope items are excluded from the
denominator, and partial items do not count as complete.
`make check-docker-compat` verifies that the README badge matches these counts.

## 🚀 CLI and Jail Lifecycle

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Run a detached named jail (`run -d`, `--name`) | Supported | 1 | Unit-tested and E2E-verified on FreeBSD 14.5. |
| Interactive run (`run -i`, `-t`) | Partial | 1 | Inherited standard streams; raw mode and window resizing remain deferred (R-8). |
| List jails (`ps`, `ps -a`) | Supported | 1 | Unit-tested and E2E-verified, with host reconciliation. |
| Execute in a running jail (`exec`) | Supported | 1 | Unit-tested and E2E-verified; exit status is propagated. |
| Interactive exec (`exec -i`, `-t`) | Partial | 1 | Inherited standard streams; raw mode and window resizing remain deferred (R-8). |
| Stop a jail (`stop`) | Supported | 1 | Unit-tested and E2E-verified; idempotent for stopped jails. |
| Remove a jail (`rm`) | Supported | 1 | Unit-tested and E2E-verified; refuses a running jail and tears down resources. |
| Auto-remove on exit (`run --rm`) | Planned | 3 | Remaining follow-up from Phase 1. |
| Environment variables at run time (`run -e`) | Planned | 3 | Part of operational parity. |
| Remaining lifecycle commands (`create`, `start`, `restart`, `rename`, `pause`, `unpause`, `kill`, `cp`, `wait`, `attach`, `top`, `prune`) | Planned | 3 | Phase 3 full jail lifecycle. |

## 🖼️ Images and Distribution

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Base image pull (`pull freebsd:<release>`) | Supported | 1 | Official FreeBSD `base.txz` archives only; registry pull is Phase 5. |
| List images (`images`) | Supported | 1 | Unit-tested and E2E-verified. |
| Remove an image (`rmi`) | Supported | 1 | Unit-tested and E2E-verified; Phase 1 single-image removal only. |
| Build an image (`build`) | Planned | 2 | Jailfile engine and deterministic layer caching. |
| Tag an image (`tag`) | Planned | 2 | Tags resolve to a digest without copying layers. |
| Show layer history (`history`) | Planned | 2 | Displays the layer chain without exposing `ENV` values. |
| Shared tag and layer removal | Planned | 2 | `rmi` removes a tag or unreachable shared layers safely. |
| Jail-to-image operations (`commit`, `diff`, `export`, `import`) | Planned | 3 | Uses the same layer and identity model as builds. |
| Registry operations (`pull`, `push`, `login`, `logout`, `search`) | Planned | 5 | Registry distribution through the Phase 5 model. |
| Image archive transfer (`save`, `load`) | Planned | 5 | Moves images between hosts through archives. |

## 📄 Jailfile Directives and Modifiers

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| `FROM` | Planned | 2 | Single local image; multi-stage builds are Phase 6. |
| `RUN` | Planned | 2 | Shell and JSON exec forms inside an ephemeral build jail. |
| `COPY` | Planned | 2 | Local context files; supports Phase 2 modifiers. |
| `ADD` | Planned | 2 | Local context files and supported local tar archives; remote URLs are Phase 6. |
| `ENV` | Planned | 2 | Applies to later `RUN` steps and image metadata. |
| `EXPOSE` | Planned | 2 | Metadata only; never publishes ports automatically. |
| `WORKDIR` | Planned | 2 | Sets build and runtime working directory. |
| `USER` | Planned | 2 | Applies to later `RUN` steps and runtime defaults. |
| `SHELL` | Planned | 2 | JSON array form for shell-form instructions. |
| `ENTRYPOINT` | Planned | 2 | JSON array and shell-string forms. |
| `CMD` | Planned | 2 | Explicit `hp run` arguments replace `CMD`. |
| `COPY`/`ADD` `--chown` | Planned | 2 | Resolves user and group ownership. |
| `COPY`/`ADD` `--chmod` | Planned | 2 | Applies octal permissions to copied paths. |
| `COPY`/`ADD` `--exclude` | Planned | 2 | Excluded paths do not affect the layer cache key. |
| `LABEL` | Planned | 3 | Image metadata exposed by inspection and structured output. |
| `MAINTAINER` | Planned | 3 | Deprecated Docker metadata accepted for compatibility. |
| `VOLUME` | Planned | 3 | Image-declared mount point with runtime volume support. |
| `STOPSIGNAL` | Planned | 3 | Used by lifecycle stop behaviour. |
| `HEALTHCHECK` | Planned | 3 | Requires the Phase 3 no-daemon execution model. |

## 🏗️ Build Engine and Advanced Build Features

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Scaffold a starter `Jailfile` (`init`) | Planned | 2 | Refuses overwrite without `--force`. |
| Layer caching and `--no-cache` | Planned | 2 | Content-addressed ZFS layer cache with positional invalidation. |
| `ARG` and `--build-arg` | Planned | 6 | Build-time variables and cache-key semantics. |
| `ONBUILD` | Planned | 6 | Triggers instructions when used as a base image. |
| `RUN` heredocs | Planned | 6 | Multi-line shell and copy syntax. |
| `RUN --mount` | Planned | 6 | BuildKit mount types and cache semantics. |
| `RUN --network` and similar BuildKit build modifiers | Planned | 6 | Build-time network and build modifier controls. |
| `COPY --link` | Planned | 6 | Requires defined ZFS layer semantics. |
| Remote `ADD` sources | Planned | 6 | Remote URL sources, checksums and cache semantics. |
| Multi-stage builds (`FROM … AS`, `--target`, `COPY --from`, stage cache and cleanup) | Planned | 6 | Advanced build graph and stage lifecycle. |

## 🌐 Networking

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Publish ports (`run -p`, `--publish`) | Supported | 1 | Host-local and LAN paths verified; rules live only in the `harry-potter` anchor. |
| Static jail address (`run --ip`) | Supported | 1 | Allocated from the configured loopback subnet. |
| Virtual network commands (`network create`, `connect`, `disconnect`, `inspect`, `ls`, `rm`, `prune`) | Planned | 4 | Backed by `epair(4)`/`bridge(4)`. |
| VNET attachment and isolation | Planned | 4 | Replaces Phase 1 address aliasing. |

## 💾 Volumes and Storage

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Volume commands (`volume create`, `inspect`, `ls`, `rm`, `prune`) | Planned | 3 | Named storage through `nullfs` mounts or ZFS datasets. |
| Bind and named volume mounts (`run -v`, `--volume`) | Planned | 3 | Runtime mount support. |
| Volume mount flag (`run --mount`) | Planned | 3 | Runtime volume mount form; build-time `RUN --mount` is Phase 6. |
| Nullfs and ZFS volume backends | Planned | 3 | Persistent storage backends. |

## 🧰 System, Observability and Output

| Feature | Status | Phase | Notes |
| :--- | :--- | :--- | :--- |
| Show version information (`version`) | Supported | 1 | Unit-tested CLI command. |
| Jail logs (`logs`) | Planned | 3 | Uses the event log and host queries without a daemon. |
| Resource statistics (`stats`) | Planned | 3 | Host-query statistics. |
| Events stream (`events`, `system events`) | Planned | 3 | Append-only event log. |
| Host and storage overview (`system df`, `system info`) | Planned | 3 | System-wide inspection. |
| Prune unused resources (`system prune`) | Planned | 3 | Removes unused images and jails safely. |
| Inspect objects (`inspect`) | Planned | 3 | Includes image metadata. |
| List jail ports (`port`) | Planned | 3 | Port mapping inspection. |
| Structured output (table, JSON, Go template) | Planned | 3 | Shared output formatting layer. |

## 🚫 Out of Scope

The following are not counted in the compatibility percentage and are not
planned unless [BRD.md](../BRD.md) is amended:

- OCI/Docker Hub image compatibility and Linuxulator integration;
- Docker daemon, REST or gRPC API, and remote BuildKit builders;
- Docker Compose and Swarm orchestration;
- build secrets and remote cache import/export;
- cross-architecture emulation through `--platform`;
- a graphical interface;
- BastilleBSD and AppJail compatibility, which needs separate discovery before
  scheduling.

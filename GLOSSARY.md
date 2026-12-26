# 📖 Glossary

Cross-cutting vocabulary used across the repository documents. These entries are
descriptive: they explain what a term means in this project and how it is used,
but they impose no obligations. Requirements live in [BRD.md](./BRD.md), the
specifications under `specs/`, and
[.specify/memory/constitution.md](./.specify/memory/constitution.md).

The naming contract for the runtime object — *jail*, *pot* and *container* —
stays in [the Phase 1 specification](./specs/001-mvp-core/spec.md), because it
is a normative choice rather than a definition.

## 🗺️ Delivery Vocabulary

- **Product phase** — a harry delivery stage from the roadmap: Phase 1 (MVP
  core), Phase 2 (Builds), Phase 3 (Operational parity), Phase 4 (Rootless
  privilege separation and virtual networking), Phase 5 (OCI image
  distribution) and Phase 6 (Advanced builds). It names the BRD scope,
  milestones, `phase/N` labels and tickets.
- **Spec Kit task phase** — a local grouping heading inside
  `specs/.../tasks.md` produced by Spec Kit (for example "Phase 1: Setup" or
  "Phase 4: User Story 2"). It is planning vocabulary only and is unrelated to
  the product phase number or release sequence.

## 🔥 Firewall and Networking

- **Anchor** — a named subsection of a `pf` ruleset, loaded and replaced with
  `pfctl -a`. Every rule this project writes lives inside the `harry`
  anchor or a per-jail sub-anchor beneath it; `/etc/pf.conf` is never edited.
- **Loopback alias** — the Phase 1 addressing model: each jail is given an
  address on a dedicated loopback interface, by default `lo1` with
  `10.0.0.0/24`. Jails share the host network stack, so they are not isolated at
  layer 3 until Phase 4.
- **Port binding** — a mapping from a host port to a jail port, expressed on
  the command line as `-p <host_port>:<jail_port>`.
- **`rdr`** — a `pf` rule that rewrites the destination of incoming packets.
  Port mapping is implemented as an `rdr` rule inside the anchor.
- **Sub-anchor** — an anchor nested beneath `harry`, one per jail,
  named `harry/<jail-id>`. Flushing it removes exactly one jail's rules
  and leaves the others in place.

## 🧱 FreeBSD and Jails

- **`base.txz`** — the official FreeBSD release archive containing the base
  userland. `pull` downloads it, verifies its checksum and extracts it into an
  image dataset.
- **`devfs`** — the FreeBSD device filesystem. It is mounted inside a jail and
  must be unmounted deterministically before the jail's dataset can be
  destroyed.
- **`epair(4)`** — a linked pair of virtual Ethernet interfaces used to
  connect a VNET jail to a bridge (Phase 4).
- **Jail** — FreeBSD's operating-system-level isolation mechanism, and this
  project's runtime object. The domain package is `internal/jail`.
- **Jailfile** — the declarative recipe for building an image, modelled on a
  Dockerfile (Phase 2).
- **JID** — the numeric jail identifier reported by `jls`. It is reused after
  a jail is removed, so it identifies a running process, never a durable
  record.
- **`nullfs`** — a FreeBSD loopback filesystem that makes a directory appear
  at a second path. It backs bind-style volumes (Phase 3).
- **`rctl`** — FreeBSD's resource-limits framework, used for CPU and memory
  limits (Phase 3).
- **VNET** — a per-jail virtual network stack, giving a jail its own
  interfaces and routing table (Phase 4).

## 🐹 Go Toolchain

- **cgo** — Go's mechanism for calling C code, enabled by `import "C"` and
  switched with the `CGO_ENABLED` environment variable. The release binary is
  built with `CGO_ENABLED=0`, so it is pure Go, links no C library and
  cross-compiles to FreeBSD without a C toolchain. Test runs enable cgo because
  the race detector requires it, so "no cgo" constrains the release build only.
- **Cross-compilation** — building for a `GOOS`/`GOARCH` other than the
  host's. CI builds `freebsd/amd64` and `freebsd/arm64` on an Ubuntu runner
  because the release binary needs no C toolchain.
- **Race detector** — the `go test -race` instrumentation for concurrent
  memory access. It requires cgo, which is why the test environment differs
  from the release build.

## 🧠 State and Identity

- **Digest** — a SHA256 checksum that identifies an archive or image content.
  Downloaded archives are verified against it and the check fails closed.
- **Event log** — the append-only `events.jsonl` file that records state
  changes and reconciliation corrections.
- **Identity** — the canonical `repository:tag` plus digest recorded in the
  state store. Dataset names are a derived representation of it, never the
  primary key.
- **Reconciliation** — comparing persisted state with the host, through `jls`
  and `zfs list`, at start-up. Records for jails that were stopped, removed or
  partially created while the CLI was not running are corrected rather than
  reported as running.

## 🗄️ ZFS and Storage

- **Bookmark** — a ZFS reference to a destroyed snapshot's history, mentioned
  only because encoded names must not be able to create one.
- **Clone** — a writable dataset created from a snapshot with `zfs clone`. A
  running jail's root is a clone of the snapshot of the image it was created
  from, which is why jail writes never touch the image.
- **Dataset** — a ZFS filesystem or volume, addressed by a path such as
  `zroot/harry/jails/<jail-id>`. The project uses datasets for base images
  under `images/` and for jail clones under `jails/`.
- **Encoded dataset name** — the reversible byte escape that turns an image
  identity into a single dataset path component. Characters outside the
  whitelist become `_` plus two hexadecimal digits, and `encoding_version`
  records which scheme produced the name so it can be migrated.
- **Layer** — an immutable snapshot produced by one build step and cached by a
  hash of its parent, its instruction and any copied files, so an unchanged
  rebuild reuses it instead of repeating the work (Phase 2).
- **Pool** — a `zpool`, the set of disks that datasets live in. The dataset
  root comes from configuration and defaults to `zroot/harry`.
- **Snapshot** — a read-only point-in-time copy of a dataset, written
  `dataset@name`. A base image is snapshotted as `@base`, and each cached build
  layer is its own snapshot.

# 📜 Changelog

All notable changes to harry-potter are recorded in this file. Product releases
use annotated `vMAJOR.MINOR.PATCH` Git tags; spike evidence uses the separate
protected `spike/HP-NNN` tags.

## 🚀 v0.1.0 - 2026-12-19

First MVP release. It combines Phase 1 (MVP core) and Phase 2 (declarative
builds, profiles and clean-host ownership).

### ✨ Added

- **Host preparation:** `hp host-setup` creates the configured datasets, data
  directory and loopback interface, owns delimited managed blocks in
  `/etc/pf.conf`, `/etc/devfs.rules` and `/etc/rc.conf.d/netif` with retained
  backups, validation, rollback, `--dry-run`, confirmation and `-y`/`--yes`,
  and validates the FreeBSD kernel and userland versions.
- **Base images and jail lifecycle:** `hp pull` verifies and extracts official
  FreeBSD 14.5 archives and registers canonical image identities and encoded
  datasets. `hp run` supports detached, interactive, entry-point and
  run-control jails; `hp ps`, `hp exec`, `hp stop`, `hp rm`, `hp images`,
  `hp rmi` and `run -p` cover listing, execution, teardown, cleanup and `pf`
  port redirects inside the `harry-potter` anchor tree.
- **Durable state:** JSON state documents with schema versions, atomic writes,
  an exclusive state lock, an append-only event log, reconciliation against
  `jls` and `zfs list`, crash recovery and encoding-version migration.
- **Declarative builds:** `hp init` scaffolds a commented `Jailfile`; build-file
  discovery is deterministic and case-insensitive; strict Docker and BSD
  profiles and explicit mode flags are enforced; `FROM`, `RUN`, `COPY`, `ADD`,
  `ENV`, `EXPOSE`, `WORKDIR`, `USER`, `SHELL`, `LABEL`, `MAINTAINER`,
  `ENTRYPOINT` and `CMD` are supported with `--chown`, octal/symbolic
  `--chmod`, repeatable `--exclude` and bounded local tar/gzip/bzip2 `ADD`.
- **Layer caching and image management:** canonical SHA256 layer hashing,
  immutable ZFS layer snapshots, cache hits and positional invalidation,
  `--no-cache`, ephemeral build jails with temporary resolver handling and
  address leases, failed-step cleanup, `hp tag`, redacted `hp history`, shared
  layer rules for `hp rmi` and built-image lifecycle and port publishing.
- **Deferred-syntax policy:** `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` warn and
  skip for Phase 3 with a summary; structural Phase 6 syntax, unknown
  instructions and malformed input fail with line and reason before mutation.
- **Documentation and tooling:** the Docker compatibility reference (33/70
  features, 47%), the Jailfile reference, the generated CLI reference and man
  pages via `make docs`, documentation-example validation in unit and FreeBSD
  E2E tests, and the documentation-only E2E skip that preserves the required
  status check.
- **Verification:** 100% statement coverage per included package, FreeBSD 14.5
  E2E on `amd64`, clean-host Phase 2 exit evidence on `amd64` and `arm64`, and
  Windows and `freebsd/amd64`/`freebsd/arm64` cross-builds.

### 🛡️ Security and Known Limitations

- Implemented mutating commands require root; `init` writes only a local
  `Jailfile`, while `ps`, `images`, `history` and `version` remain usable
  without root. The CLI does not drop privileges and must not be installed
  setuid or setgid.
- Errors, history output and event records apply the documented redaction and
  secret-exclusion rules; state documents are written with mode `0600`.
- `Jailfile` input, build contexts and local `ADD` archives are treated as
  untrusted: traversal, escaping links, special files, corrupt or over-limit
  archives and unsupported syntax fail without residue.
- The runtime is not a hardened security boundary and does not guarantee jail
  isolation. Jails and build `RUN` steps share the host network stack until
  Phase 4; build only trusted `Jailfile` and context input on a shared host.
- `--rm`, raw terminal mode and window resizing are deferred. Phase 3 to Phase 6
  commands, directives and advanced Dockerfile/BuildKit syntax remain planned or
  explicitly deferred as recorded in [BRD.md](./BRD.md) and
  [docs/docker-compatibility.md](./docs/docker-compatibility.md).

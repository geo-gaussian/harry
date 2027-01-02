<!-- cspell:ignore postgis -->

# 🧪 Capability IPC Probe Fixture

`ipc_probe.c` is the deterministic in-repo System V IPC consumer used by the
typed capability end-to-end coverage. It exercises shared memory, semaphores
and message queues without network package downloads:

- `shm`, `sem` and `msg` perform one create/use/remove round trip for the
  requested key.
- `hold` and `create` leave one object of each kind under a key so another jail
  or the host can prove namespace separation.
- `read`, `exists`, `absent` and `destroy` verify markers, presence and
  isolation; `release` removes any remaining host-side objects.

The Probe is used with the same image built from `freebsd:14.5-RELEASE` and
copied to `/bin/ipc-probe`.

## 🐘 Pinned PostgreSQL 16 and PostGIS Evidence

The standard CI capability scenario uses only the deterministic probe and never
fetches packages. On a dedicated isolated FreeBSD 14.5 guest with pinned
package-version evidence, install the PostgreSQL 16 server and matching
PostGIS package, then run a jail created through the unprivileged helper
workflow with `--cap-add sysvipc` and an unprivileged database user. Initialise
with `initdb`, start the server, run `CREATE EXTENSION postgis;`, and query
`SELECT postgis_full_version();`. Record the exact package names, versions,
command output and clean teardown with the pull request or release evidence; do
not add this network-dependent package fetch to the default CI E2E path.

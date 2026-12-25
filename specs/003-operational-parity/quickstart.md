# 🚀 Quickstart: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md) | **Contracts**: [contracts/](./contracts/)

## 🎯 Purpose
Runnable validation scenarios proving Phase 3 on an isolated FreeBSD 14.5 host/guest (`amd64` and `arm64`). Run as root; never on a production host. Local unit checks can run on a development host with Go 1.27.4.

## 🧪 Local Checks
```sh
make check-spelling check-docs check-yaml-ext check-docker-compat
make check-file-length check-inline-programs check-pr-size
make vet check-windows coverage-gate
```
CI runs the FreeBSD cross-builds and full E2E in `vmactions/freebsd-vm`; arm64 phase-exit validation uses the documented native/emulated clean guest.

## 👣 Validation Flow
1. **Prepare and inspect host**: `bin/harry host-setup -y`; run `harry system info`, `harry system df`, `harry system events --since 1m`; verify explicit fields and no daemon process.
2. **Build with feedback**: in a context containing `Jailfile`, run `harry build -t phase3-demo:latest .`; repeat for cache hit, `--no-cache`, `harry build --quiet -t phase3-demo:quiet .`, and each `--progress` mode. Verify stdout progress/cache lines, stderr errors from a malformed build file, quiet identity-only output and valid raw JSON lines; modify a file and verify invalidation/cache decisions.
3. **Lifecycle**: `harry create --name demo phase3-demo:latest /bin/sh -c 'sleep 30'`, `harry start demo`, `harry ps -a`, `harry pause demo`, `harry unpause demo`, `harry rename demo demo2`, `harry cp hostfile demo2:/tmp/file`, `harry top demo2`, `harry kill -s TERM demo2`, `harry wait demo2`, `harry jail prune -f`; verify state, copied file, exit code, process visibility and zero residue after `harry rm -f demo2`.
4. **Observability**: run a jail writing stdout/stderr, use `harry logs -f --timestamps jail`, `harry stats --no-stream`, `harry system events --since 1m`; stop/remove and verify logs/events/stream cleanup and error behaviour for missing jail.
5. **Volumes and mounts**: `harry volume create data`, run with `-v data:/var/lib/app`, an image with `VOLUME /var/lib/app` and a source jail with mounted volumes using `--volumes-from source`; verify persistence, precedence/conflicts, read-only host permissions unchanged, `rm -v`/`volume rm`/`volume prune` (default anonymous-only and `-a`) protection and no residue after removal.
6. **Limits and update**: run with `--cpus 1 --memory 256m --pids-limit 64`, inspect `harry inspect` and `harry ps`, update with `harry update --memory 512m jail`, verify rejected invalid/unsupported values preserve old state and removal clears limits.
7. **Jail-to-image**: modify a jail, `harry diff jail`, `harry commit -m demo jail jailed:latest`, run the image, `harry export -o jail.tar jail`, `harry import jail.tar imported:latest`, assert metadata/digest/history and that unsafe tar/traversal fails without tags. Verify `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` metadata/inheritance/`NONE` through build and inspect; no daemon/health scheduler exists.
8. **Pruning and exit**: exercise `harry image prune`, `harry system prune`, `harry volume prune` and `harry volume prune -a` with confirmation/force, running jail and in-use volume protection; record full E2E and identical clean-host results in the Phase 3 exit report. Verify compatibility docs/README/CLI reference updates and run documentation audit before phase closure.

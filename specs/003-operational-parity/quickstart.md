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
1. **Prepare and inspect host**: `bin/harry-potter host-setup -y`; run `hp system info`, `hp system df`, `hp system events --since 1m`; verify explicit fields and no daemon process.
2. **Build with feedback**: in a context containing `Jailfile`, run `hp build -t phase3-demo:latest .`; repeat for cache hit, `--no-cache`, `hp build --quiet -t phase3-demo:quiet .`, and each `--progress` mode. Verify stdout progress/cache lines, stderr errors from a malformed build file, quiet identity-only output and valid raw JSON lines; modify a file and verify invalidation/cache decisions.
3. **Lifecycle**: `hp create --name demo phase3-demo:latest /bin/sh -c 'sleep 30'`, `hp start demo`, `hp ps -a`, `hp pause demo`, `hp unpause demo`, `hp rename demo demo2`, `hp cp hostfile demo2:/tmp/file`, `hp top demo2`, `hp kill -s TERM demo2`, `hp wait demo2`, `hp jail prune -f`; verify state, copied file, exit code, process visibility and zero residue after `hp rm -f demo2`.
4. **Observability**: run a jail writing stdout/stderr, use `hp logs -f --timestamps jail`, `hp stats --no-stream`, `hp system events --since 1m`; stop/remove and verify logs/events/stream cleanup and error behaviour for missing jail.
5. **Volumes and mounts**: `hp volume create data`, run with `-v data:/var/lib/app`, an image with `VOLUME /var/lib/app` and a source jail with mounted volumes using `--volumes-from source`; verify persistence, precedence/conflicts, read-only host permissions unchanged, `rm -v`/`volume rm`/`volume prune` (default anonymous-only and `-a`) protection and no residue after removal.
6. **Limits and update**: run with `--cpus 1 --memory 256m --pids-limit 64`, inspect `hp inspect` and `hp ps`, update with `hp update --memory 512m jail`, verify rejected invalid/unsupported values preserve old state and removal clears limits.
7. **Jail-to-image**: modify a jail, `hp diff jail`, `hp commit -m demo jail jailed:latest`, run the image, `hp export -o jail.tar jail`, `hp import jail.tar imported:latest`, assert metadata/digest/history and that unsafe tar/traversal fails without tags. Verify `VOLUME`, `STOPSIGNAL` and `HEALTHCHECK` metadata/inheritance/`NONE` through build and inspect; no daemon/health scheduler exists.
8. **Pruning and exit**: exercise `hp image prune`, `hp system prune`, `hp volume prune` and `hp volume prune -a` with confirmation/force, running jail and in-use volume protection; record full E2E and identical clean-host results in the Phase 3 exit report. Verify compatibility docs/README/CLI reference updates and run documentation audit before phase closure.

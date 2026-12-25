# 🗂️ Volume Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md`

## 🎯 Storage Model

- **Named volume**: a persistent ZFS dataset under `<datasetRoot>/volumes/`
  with a record in `volumes.json`, a validated unique name and a managed
  mountpoint derived from an encoded identifier. Unrecorded or duplicate names
  fail explicitly.
- **Anonymous volume**: a generated managed volume created for an image
  `VOLUME` path when no explicit named or bind mount covers that target; it has
  an ID/name recorded with `anonymous: true` and remains until unreferenced and
  removed by `rm -v`/prune.
- **Bind mount**: an operator-supplied absolute host directory mounted through
  `nullfs` at an absolute jail target. Host paths keep their ownership,
  permissions and propagation behaviour; harry never changes host ownership or permissions or
  recursively creates host directories to satisfy a request.
- **Mount record**: destination absolute normalized path within the jail,
  source kind (`volume` or `bind`), volume name/source, anonymous flag,
  read-only flag, origin (`explicit`, `volumes-from`, `image-volume`) and
  reference jail. Destinations and volume references are unique and validated
  before mutation.

## 🧾 Command Semantics

### `harry volume create [OPTIONS] [VOLUME]`

Creates a named volume (generated name when omitted), validates the name,
initializes the managed dataset/mountpoint and records it. Duplicate names,
invalid labels/options or storage creation failure return non-zero with no
record/partial dataset left. Supports `-d/--driver` (local/ZFS only),
`--label` and `-o/--opt` (validated local options only; unsupported driver or
option fails).

### `harry volume inspect [OPTIONS] VOLUME...`

Returns name, ID, driver, dataset/mountpoint, size, anonymous flag, labels,
scope, creation time and in-use references in table or structured output;
missing targets fail explicitly and preserve argument order.

### `harry volume ls [OPTIONS]`

Lists volumes with optional `--filter` (including `dangling=true`) and shared
format contract; `-q/--quiet` prints names only; ordering is deterministic.

### `harry volume rm [-f] VOLUME...`

Removes selected unreferenced volumes and their managed storage. Any volume
referenced by a jail, inherited through `--volumes-from`, or currently mounted is
refused; `-f/--force` still never deletes live/in-use data. Missing targets are
reported per item without deleting other valid targets silently.

### `harry volume prune [-a|--all] [--filter] [-f|--force]`

Removes unused volumes selected by the filter. By default only unreferenced
anonymous volumes are eligible; `-a/--all` includes unreferenced named volumes.
TTY prompts unless force; non-TTY without force refuses. Reports reclaimed
volumes and per-item errors; in-use volumes are always protected. Records prune
events.

## 🔗 Mounting and Precedence

### Image `VOLUME`

`VOLUME` metadata is cumulative and normalized unique absolute non-root jail
paths. When a jail is created/run, each declared path that is not covered by an
explicit mount gets an anonymous volume at that target with `image-volume`
origin. `VOLUME` never mounts host paths by itself.

### Explicit mounts: `-v/--volume`

Accepted forms are a named volume (`name:/jail/path`), an absolute host bind
path (`/host/path:/jail/path`), and an optional read-only mode where supported;
unsupported propagation suffixes (`shared`, `slave`, `private`, recursive
forms) fail before mutation. Malformed syntax, relative host paths, escaping
jail paths, unknown volume names and duplicate targets fail preflight.

### `--volumes-from SOURCE`

`run`/`create` accept repeatable `--volumes-from SOURCE` for existing recorded
source jails (created, stopped/exited, running or paused; partial/removing
targets fail preflight). The target inherits the source's mount set (volume
name/source, destination, type, read-only and origin where applicable):

- explicit target mounts override inherited mounts at the same destination;
- two inherited mounts at the same destination with different sources fail
  before mutation; identical duplicates are de-duplicated;
- missing/ambiguous source jails fail preflight;
- sharing an anonymous or named volume through inheritance adds a reference,
  so removing the source jail does not remove the volume while the target
  references it; `rm -v` removes only unreferenced anonymous volumes;
- removing the target releases its references; named volumes remain until
  explicit removal/prune.

Precedence at a destination: **explicit target mount > inherited
`--volumes-from` mount > image `VOLUME` anonymous volume**.

## 🧹 Removal and Data-Retention Rules

- `rm JAIL` without `-v` removes the jail record/clone/mounts but preserves all
  volumes (named and anonymous) for later reuse/inspection; `rm -v` removes
  only anonymous volumes with no remaining jail reference.
- Named volumes are never deleted by `rm`; they require explicit `volume rm` or
  `volume prune -a` after becoming unused.
- `system prune --volumes` removes only unused anonymous volumes selected by
  prune rules; without `--volumes` it leaves volumes intact, and unreferenced
  named volumes remain until `harry volume rm` or `harry volume prune -a`.
- Mount setup failure after clone creation unmounts partial mounts and destroys
  the clone; no partial jail is marked created/running. Unsupported host
  ownership changes remain an explicit error, never an implicit recursive
  operation.

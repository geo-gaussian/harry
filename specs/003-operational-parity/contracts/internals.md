# 🧩 Internal Contracts: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md` | **State**: [state.md](./state.md)

## 🎯 Scope and Boundaries

Phase 3 adds focused service packages behind narrow interfaces and existing
`State Store`, `zfs.Manager`, `jail` adapter, `runner.CommandRunner` and
`network` seams. Handlers in `command/` validate flags/arguments and translate
results; they do not implement filesystem, ZFS, jail or formatting logic.
Every package, including adapters, targets 100% statement coverage.

## 🧱 Required Packages and Exposed Interfaces

### `internal/format`

```go
type Mode string // table, json, template
type Renderer interface {
    Render(w io.Writer, mode Mode, records any) error
}
```

- `Render` accepts typed Phase 3 records and returns explicit invalid-format,
  unsupported-value or write errors; formatting never mutates state or performs
  host I/O.
- Table, JSON and Go-template renderings use one field/tag source; redaction
  happens before rendering. Errors are returned before a caller commits output
  when practical; streaming writes report write failure.

### `internal/observe`

```go
type LogReader interface {
    Read(ctx context.Context, jailID string, opts LogOptions, w io.Writer) error
}
type EventReader interface {
    Read(ctx context.Context, opts EventOptions, w io.Writer) error
}
type HostStats interface {
    Stats(ctx context.Context, jails []string) ([]StatsRecord, error)
    DiskUsage(ctx context.Context) (DiskUsage, error)
    HostInfo(ctx context.Context) (HostInfo, error)
}
```

- All methods are synchronous and context-aware; no goroutine/background loop
  survives a call. Commands use `runner.CommandRunner` through these adapters,
  not `exec` directly. Missing host capabilities return explicit unavailable
  fields or errors, never fabricated zero data.
- Log capture/reader components return cancellation, truncation and write
  errors joined with cleanup failures; events are append-only reads.

### `internal/volume`

```go
type Manager interface {
    Create(ctx context.Context, name string, labels map[string]string) (jail.Volume, error)
    List(ctx context.Context) ([]jail.Volume, error)
    Inspect(ctx context.Context, name string) (jail.VolumeInspect, error)
    Remove(ctx context.Context, name string, force bool) error
    Prune(ctx context.Context, force bool) (PruneReport, error)
    Mount(ctx context.Context, jailID string, mounts []MountSpec) ([]jail.Mount, error)
    Unmount(ctx context.Context, jailID string) error
}
```

- `MountSpec` carries explicit named/bind mounts and inherited `--volumes-from`
  requests; validation resolves precedence and conflicts before any clone/mount.
  The manager records references, protects in-use volumes and rolls back mounts
  on failure. Host bind paths never have ownership or permissions changed; unsupported
  propagation fails validation. Volume datasets use `<datasetRoot>/volumes/`.

### `internal/limits`

```go
type Controller interface {
    Validate(spec jail.ResourceConfig) (CanonicalLimits, error)
    Apply(ctx context.Context, jail jail.Jail, spec CanonicalLimits) (AppliedLimits, error)
    Clear(ctx context.Context, jail jail.Jail) error
}
```

- Validation is pure and returns canonical units/fields before host mutation.
- `Apply` validates and applies all supplied fields, returning applied values;
  on partial failure it restores previous applied limits and returns joined
  error context. `Clear` is idempotent and tolerates already-absent limits.
- The adapter uses `rctl` or jail parameters supported by the host and returns
  explicit unsupported errors; no silent no-op.

### `internal/jailimage`

```go
type Service interface {
    Commit(ctx context.Context, opts CommitOptions) (jail.Image, error)
    Diff(ctx context.Context, jailID string) ([]DiffEntry, error)
    Export(ctx context.Context, jailID string, w io.Writer) error
    Import(ctx context.Context, opts ImportOptions) (jail.Image, error)
}
```

- Commit/import reuse Phase 2 layer-publishing/identity helpers and archive
  safety rules; temporary ZFS snapshots/clones are owned by the operation and
  cleaned on every return path. CLI flags map to validated option structs;
  metadata `--change` parsing rejects file-mutating instructions before work.

### `internal/lifecycle` extensions

```go
type LifecycleService interface {
    Create(ctx context.Context, opts CreateOptions) (jail.Jail, error)
    Start(ctx context.Context, names []string, opts StartOptions) error
    Restart(ctx context.Context, names []string, opts RestartOptions) error
    Rename(ctx context.Context, name, newName string) error
    Pause(ctx context.Context, names []string) error
    Unpause(ctx context.Context, names []string) error
    Kill(ctx context.Context, names []string, signal string) error
    Copy(ctx context.Context, src, dst string, opts CopyOptions) error
    Attach(ctx context.Context, name string, opts AttachOptions) error
    Top(ctx context.Context, name string, args []string, w io.Writer) error
    Wait(ctx context.Context, names []string) ([]int, error)
    Prune(ctx context.Context, opts PruneOptions) (PruneReport, error)
    Stop(ctx context.Context, names []string, opts StopOptions) error
}
```

- All methods reconcile host facts under the state lock, record events and
  return joined cleanup errors. Signal and timeout parsing happen before host
  calls. Copy validates source/destination and uses the copy/archive helpers;
  top/attach pass validated arguments through the jail adapter.

### `internal/build` progress extension

```go
type ProgressEvent struct {
    Type        string // plan, step, cache, warning, result
    Mode        string // optional plan mode: docker, bsd
    Source      string // optional plan build-file path
    Step, Total int
    Instruction string
    Cache       string // hit, miss, rebuild
    Outcome     string // success, failure, skipped
    Line        int
    Directive   string
    Phase       int
    Detail      string
    Message     string
    Identity    string
    Digest      string
}
```

- `Options.Progress` remains the sole output seam; the build engine emits
  redacted typed events at plan/decision/warning/step/result points. Output
  formatting belongs to the CLI/build renderer; service errors never depend on
  progress writer success, but a writer failure is reported explicitly and
  cleanup still runs. Fatal build errors stay on stderr rather than becoming
  progress records.

## 🔐 Error and Cleanup Ownership

- Services return wrapped errors with operation/target context; callers map
  them to non-zero exits and stderr. Package-specific sentinel errors preserve
  `errors.Is` classification.
- Every acquisition that creates a clone, snapshot, mount, limit rule, jail,
  temporary file or address is paired with a deferred cleanup that runs on all
  error paths and joins cleanup failures with the primary error.
- No package starts a daemon, uses `cgo`, adds a third-party dependency or
  interpolates untrusted values into shell commands. All command arguments are
  passed as argument slices through `runner`/adapters; scripts and fixtures
  remain standalone files.

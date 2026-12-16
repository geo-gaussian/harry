# 🧱 Internal Interfaces: Phase 2 — Parser, Build Engine and Host Seams

**Feature**: `002-declarative-builds` |
**Spec**: [../spec.md](../spec.md) |
**Plan**: [../plan.md](../plan.md) |
**Data model**: [../data-model.md](../data-model.md) |
**Phase 1 interfaces**: [../../001-mvp-core/contracts/internals.md](../../001-mvp-core/contracts/internals.md)

## 🎯 Purpose

This contract fixes the seams added or extended in Phase 2. Business logic never
invokes host tools directly; every `zfs`, `jail`, `jexec`, `jls`, `pfctl`, `devfs`
and host-file operation is reached through a narrow injectable interface with
separate arguments and no shell interpolation. Existing Phase 1 `CommandRunner`
and adapter interfaces remain valid unless extended as listed below.

## 🧰 `internal/jailfile`

Pure discovery/parser/profile/metadata code. Directory and host-file reads are
injected only for discovery/tests; no execution, state or host writes occur.

```go
package jailfile

type Mode string

const (
  ModeDocker Mode = "docker"
  ModeBSD    Mode = "bsd"
)

type DiscoveryOptions struct {
  ContextDir string
  FilePath   string // explicit -f path; empty means discover
  FileSet    bool   // whether -f was explicitly provided
  StrictDocker bool
  StrictBSD    bool
}

type Warning struct {
  Line       int
  Directive  string
  Phase      int
  Message    string
}

type Selection struct {
  Path      string
  Mode      Mode
  Cases     []string // canonical/case-variant candidates when multiple matched
  Warnings  []Warning
}

type Instruction struct {
  Kind      string // FROM, RUN, COPY, ADD, ENV, EXPOSE, WORKDIR, USER, SHELL,
                   // LABEL, MAINTAINER, ENTRYPOINT, CMD
  Line      int
  Raw       string
  Args      []string
  Form      CommandForm // exec/shell where applicable
  Modifiers Modifiers   // Chown/Chmod/Exclude setters when COPY/ADD
  Skipped   bool        // known deferred standalone directive
  SkipPhase int
}

type CommandForm string // "exec" or "shell"

type CommandSpec struct {
  Form    CommandForm
  Args    []string
  Command string
}

type Modifiers struct {
  Chown   string
  Chmod   string
  Exclude []string
}

type Plan struct {
  Selection Selection
  Instructions []Instruction
  Warnings  []Warning // selection + skipped standalone warnings
}

type Directory interface {
  ReadDir(name string) ([]Entry, error)
  ReadFile(name string) ([]byte, error)
}
```

Required pure functions (names may vary, contract behaviour is fixed):

- `Discover(ctx? no host access, fs Directory, dir string, options DiscoveryOptions) (Selection, error)` implementing R-18 precedence, ASCII case-insensitive
  deterministic sorting/canonical tie-break, warnings and mode classification;
- `Parse(source []byte, mode Mode) ([]Instruction, error)` implementing grammar,
  line numbers, supported forms/modifiers, LD/JSON/quoting/escaping/continuation,
  deferred standalone warnings vs structural Phase 6 errors;
- `Validate(instructions []Instruction, mode Mode, context ContextView) (Plan, error)`
  validating syntax/arguments/modifier formats/archives metadata and unsupported
  profile differences before mutation;
- `Compose(base ImageConfig, instructions []Instruction) (ImageConfig, error)`
  applying metadata/comment composition including LABEL/MAINTAINER, USER/group
  resolution hooks, ENTRYPOINT/CMD matrix and inherited CMD reset;
- `EffectiveCommand(config ImageConfig, runtimeArgs []string) ([]string, []string, error)`
  resolving the Docker matrix and shell-form rules for build/run adapters.

The package owns no environment/filesystem scan except injected `Directory` reads;
COPY/ADD content inspection, hashing and archive extraction are separate build
seams receiving validated instruction/plan data.

## 🏗️ `internal/build`

Orchestrates pure planning with adapters. Required interfaces/seams:

```go
type Options struct {
  ContextDir string
  FilePath   string
  FileSet    bool
  Tag        string
  NoCache    bool
  StrictDocker bool
  StrictBSD  bool
  DatasetRoot string
  DataDir    string
  Subnet     string
  Loopback   string
  DevfsRuleset string
  Progress   io.Writer
}

type Result struct {
  Selection jailfile.Selection
  Warnings  []jailfile.Warning
  Image     jail.Image
  Identity  string
}

type Service interface {
  Build(ctx context.Context, options Options) (Result, error)
}

type LayerPlanner interface {
  Plan(ctx context.Context, plan jailfile.Plan, base jail.Image) ([]PlannedStep, error)
}

// ContextReader isolates COPY/ADD source reads, symlink checks and hashing.
type ContextReader interface {
  Resolve(sources []string, excludes []string) ([]ContextEntry, error)
  Open(entry ContextEntry) (io.ReadCloser, error)
}

// ArchiveHandler detects content-based tar formats, validates entries and
// extracts supported uncompressed/gzip/bzip2 archives into a destination.
type ArchiveHandler interface {
  Detect(reader io.Reader) (ArchiveKind, error)
  Validate(archive io.Reader, options ExtractOptions) error
  Extract(ctx context.Context, archive io.Reader, destination string, options ExtractOptions) error
}

// BuildJail runs one ephemeral RUN step through the jail adapter seam.
type BuildJail interface {
  Run(ctx context.Context, spec BuildJailSpec) (BuildJailResult, error)
  Remove(ctx context.Context, name string) error
}

type BuildJailSpec struct {
  ID, Name, Path, DevfsRuleset, ConfigPath, Address string
  Command []string
  Env map[string]string
  WorkDir string
  UserID, GroupID *int
  ResolverConfig []byte // temporary build-jail-only resolver input
}

type BuildJailResult struct {
  ExitCode int
  Stdout []byte
  Stderr []byte // bounded by the service before error rendering
}

// LayerPublisher wraps ZFS layer dataset/snapshot operations behind the existing
// zfs.Manager plus snapshot existence/property checks.
type LayerPublisher interface {
  CreateWorkingClone(ctx context.Context, parentSnapshot, workDataset string) error
  Snapshot(ctx context.Context, dataset, snapshot string) error
  Publish(ctx context.Context, workDataset, layerDataset, layerIdentity, parent, mode string) error
  DestroyWorking(ctx context.Context, workDataset string) error
}
```

`internal/build` owns plan/step orchestration, canonical hashing
([build.md](./build.md)), state/build-record updates, cache identity checks,
`--no-cache` collision comparison, cleanup and warning/result rendering.
`command/` only parses flags, calls `Service.Build`, renders stable lines and maps
errors. Pure helpers for copy/archive/modifier/hash logic are separated into
focused files/packages to satisfy the 400-line source limit and are tested with
fakes/`ContextReader`/`ArchiveHandler` without touching the host.

## 🛡️ Host Setup Managed-Block Seams

```go
package host

type ManagedBlock struct {
  Path        string
  MarkerStart string
  MarkerEnd   string
  Content     []byte
  BackupPath  string // <path>.pre-harry-potter
}

type FileWriter interface {
  Read(path string) ([]byte, bool, error) // content, existed, error
  WriteAtomic(path string, data []byte, mode os.FileMode) error
  CopyBackup(source, backup string) error // create once; preserve mode
  RestoreOrRemove(path, backup string, existed bool) error
}

type PFConfManager interface {
  Plan(path string) (ManagedBlock, action string, error)
  Validate(ctx context.Context, path string) error // pfctl -nf <candidate>
  Reload(ctx context.Context, path string) error   // pfctl -f <path>
}

type DevfsRulesManager interface {
  Plan(path string) (ManagedBlock, int, error) // reuse/select numbered set
  Reload(ctx context.Context) error
}

type Confirmer interface {
  Confirm(ctx context.Context, checks, changes, warnings []string) (bool, error)
  IsTerminal() bool
}
```

- `host.SetupOptions` gains `Yes bool`; the setup service receives these seams
  from `command/host.go`; tests inject fakes and never touch `/etc`.
- Managed writes use delimited markers, preserve unrelated lines, create one
  retained `.pre-harry-potter` backup before first change, validate/reload before
  committing `/etc/pf.conf` and restore on failure; devfs writes choose an unused
  `[harry-potter=N]` number or reuse an existing one and reload devfs.
- `Confirmer` drives default interactive confirmation (including dry-run),
  non-TTY refusal without `-y`/`--yes`, bounded plan display and decline exit
  non-zero without writes. `--dry-run` never calls write/backup/reload.

## 🗄️ State, ZFS, Jail and Network Extensions

```go
// internal/state additions
type Store interface {
  // existing Phase 1 methods remain
  LoadImages(ctx context.Context) (ImagesFile, error) // accepts v1/v2, returns v2 view
  SaveImages(ctx context.Context, file ImagesFile) error // writes v2
  LoadBuilds(ctx context.Context) (BuildsFile, error)
  SaveBuilds(ctx context.Context, file BuildsFile) error
}

// internal/zfs additions to Manager
type Manager interface {
  // existing Phase 1 methods remain
  SnapshotExists(ctx context.Context, dataset, snapshot string) (bool, error)
  ListSnapshots(ctx context.Context, dataset string) ([]string, error)
}

// internal/jail additions to Params/Manager
type Params struct {
  // existing fields remain
  Env map[string]string
  WorkDir string
  UserID, GroupID *int
  Entrypoint []string // resolved or command argv as needed by adapter
}

type Manager interface {
  // existing Phase 1 methods remain
  RunBuild(ctx context.Context, spec BuildJailSpec) (BuildJailResult, error) // or dedicated BuildJail adapter
}

// internal/network additions
type AddressManager interface {
  AddAddress(ctx context.Context, ifName, cidr string) error
  RemoveAddress(ctx context.Context, ifName, cidr string) error
}
```

Existing `zfs.Adapter`, `jail.Adapter`, `network` loopback/pf and
`state.FileStore` implement these extensions with `CommandRunner`/file seams and
fixture/test-coverage obligations. No build or host-setup code bypasses the
interfaces above to call host tools directly.

## ⌨️ Command Wiring

`command/` remains thin: flags/args validation (including mutual exclusion and
unsupported build flags), calling one service method, rendering stable output and
mapping errors. `build` and `image build` share one `RunE`; `tag`/`history` share
the image service; `init` writes the embedded starter through an injected
filesystem seam for tests; `host-setup` passes `Yes`/dry-run/force and seams into
`host.Setup`. `hp history` and `hp init` skip root enforcement; mutating commands
retain Phase 1 root checks. No command embeds multi-line shell programs.

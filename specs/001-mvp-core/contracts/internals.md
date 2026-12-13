# 🧱 Internal Interfaces: Phase 1 — MVP Core

**Feature**: `001-mvp-core` |
**Spec**: [../spec.md](../spec.md) |
**Plan**: [../plan.md](../plan.md) |
**Data model**: [../data-model.md](../data-model.md)

## 🎯 Purpose

This contract fixes the seams that keep business logic testable on any
platform. Every host command flows through `CommandRunner`; adapters own no
business rules; services depend on interfaces, never on concrete adapters.

## 🔌 `internal/runner`

```go
package runner

import (
    "context"
    "io"
)

// Result is the outcome of one host command.
type Result struct {
    Stdout   []byte
    Stderr   []byte
    ExitCode int
}

// CommandRunner executes a host command with separate arguments.
type CommandRunner interface {
    // Run executes name with args and captures stdout and stderr.
    // A non-zero exit is reported in Result.ExitCode with a nil error;
    // an error means the command could not be executed or was cancelled.
    Run(ctx context.Context, name string, args ...string) (Result, error)

    // RunInput is Run with a supplied standard input.
    RunInput(ctx context.Context, stdin io.Reader, name string, args ...string) (Result, error)

    // RunAttached executes with the process's standard streams.
    RunAttached(ctx context.Context, name string, args ...string) (Result, error)
}
```

Rules:

- `name` is a fixed binary path resolved once, for example `/sbin/zfs` or
  `/usr/sbin/jail`; it is never a shell string.
- `args` are passed separately. No caller builds a command line.
- `RunAttached` is the only path that inherits the terminal, used by interactive
  `exec` and `run`.
- The real implementation, `osExecRunner`, is the only file excluded from the
  coverage gate; it is covered with harmless commands such as `true`.
- `FakeRunner` records `(name, args)` tuples, returns scripted `Result` values
  and errors, and asserts call order in tests.

## 🗄️ `internal/zfs`

```go
type Manager interface {
    EnsureDataset(ctx context.Context, name string) (created bool, err error)
    Exists(ctx context.Context, name string) (bool, error)
    List(ctx context.Context) ([]string, error)
    Snapshot(ctx context.Context, dataset, snapshot string) error
    Clone(ctx context.Context, snapshot, target string) error
    Destroy(ctx context.Context, dataset string, recursive bool) error
    Rename(ctx context.Context, from, to string) error
    GetProperty(ctx context.Context, dataset, key string) (string, error)
    SetProperty(ctx context.Context, dataset, key, value string) error
}
```

The adapter calls `zfs` with `-H -p` where available, classifies errors
(`dataset does not exist`, `dataset is busy`, `permission denied`) and returns
typed errors so callers can decide between retry and failure. It never parses
localised human text where a machine-readable form exists.

## 🧱 `internal/jail`

```go
type Params struct {
    ID            string
    Name          string
    Path          string
    Hostname      string
    IP4Addr       string
    DevfsRuleset  string
    RuntimeMode   RuntimeMode
    Command       []string
    ConfigPath    string
}

type Runtime struct {
    JID  int
    Name string
    Path string
    IP   string
}

type Manager interface {
    Start(ctx context.Context, params Params) (jid int, err error)
    List(ctx context.Context) ([]Runtime, error)
    Exec(ctx context.Context, ref string, command []string, attached bool) (runner.Result, error)
    Stop(ctx context.Context, ref string, signal string, timeout time.Duration) error
    Remove(ctx context.Context, ref string) error
}
```

The adapter renders the `<jail-id>.conf` file (R-1), starts with
`jail -f <file> -c`, stops with `jail -r <name>`, reads `jls --libxo json` for
status and runs `jexec` for `exec`. The configuration uses `host.hostname` and a
valid `exec.stop` path; `jail -f <file> -r` is not used because `-r` requires
the jail name. It does not allocate addresses, choose names or write state.

## 🌐 `internal/network`

```go
type Redirect struct {
    HostIP   string
    HostPort int
    JailIP   string
    JailPort int
    Protocol string
}

type Report struct {
    Interface string
    Changes   []string
}

type AnchorVerifier interface {
    VerifyAnchor(ctx context.Context, anchor string) error
}

type LoopbackManager interface {
    // CheckOverlap refuses a CIDR that overlaps a route on another interface.
    CheckOverlap(ctx context.Context, ifName, cidr string) error
    CheckLoopback(ctx context.Context, ifName, cidr string) (Report, error)
    EnsureLoopback(ctx context.Context, ifName, cidr string, dryRun bool) (Report, error)
}

type Manager interface {
    AnchorVerifier
    LoopbackManager
    ApplyRedirects(ctx context.Context, jailID string, rules []Redirect) (Report, error)
    RemoveRedirects(ctx context.Context, jailID string) error
    ListRedirects(ctx context.Context, jailID string) ([]Redirect, error)
}
```

Rules are loaded only into `harry-potter/<jail-id>` through
`pfctl -a ... -f -` (R-5), listed with `pfctl -P -a ... -sn`, and removed with
`-F all`. The adapter never runs `pfctl -f`, `pfctl -F` or edits
`/etc/pf.conf`. Non-zero `pfctl` stderr is classified as `ErrPFDisabled`,
`ErrAnchorMissing` or `ErrPFSyntax`; a missing sub-anchor has no rules.

## 🧠 `internal/state`

```go
type Unlock func() error

type Store interface {
    Lock(ctx context.Context) (Unlock, error)
    LoadJails(ctx context.Context) (JailsFile, error)
    SaveJails(ctx context.Context, file JailsFile) error
    LoadImages(ctx context.Context) (ImagesFile, error)
    SaveImages(ctx context.Context, file ImagesFile) error
    LoadPorts(ctx context.Context) (PortsFile, error)
    SavePorts(ctx context.Context, file PortsFile) error
    AppendEvent(ctx context.Context, event Event) error
}
```

Scenarios and file formats are fixed in
[state.md](./state.md) and [data-model.md](../data-model.md).

## 🖥️ `internal/host`

```go
type Version struct {
    InstalledKernel   string
    RunningKernel     string
    InstalledUserland string
    Machine           string
    Warnings          []string
}

type Prober interface {
    Probe(ctx context.Context) (Version, error)
}

type SetupOptions struct {
    DatasetRoot    string
    Loopback       string
    Subnet         string
    DataDir        string
    Anchor         string
    DevfsRulesPath string
    DryRun         bool
    Force          bool
}

type Report struct {
    Checks   []string
    Changes  []string
    Warnings []string
}

type SetupService interface {
    Setup(ctx context.Context, options SetupOptions) (Report, error)
}
```

The prober runs `freebsd-version -k`, `-r`, `-u` and `uname -K`, `-U`, `-m`
with a minimal environment that clears `ROOT` and `UNAME_*` (OD-2). The setup
service performs validation before any mutation and reports changes without
applying them when `DryRun` is set.

## 🚀 `internal/lifecycle`

```go
type RunOptions struct {
    Image         string
    Command       []string
    Name          string
    Address       string
    Ports         []string
    RuntimeMode   jail.RuntimeMode
    Detach        bool
    Interactive   bool
    TTY           bool
    RemoveOnExit  bool
}

type RunResult struct {
    ID string
}

type Services interface {
    Run(ctx context.Context, options RunOptions) (RunResult, error)
    List(ctx context.Context, all bool) ([]jail.Jail, error)
    Exec(ctx context.Context, ref string, command []string) error
    Stop(ctx context.Context, refs []string) error
    Remove(ctx context.Context, refs []string) error
    Pull(ctx context.Context, image string) (jail.Image, error)
    Images(ctx context.Context) ([]jail.Image, error)
    RemoveImage(ctx context.Context, refs []string) error
    Reconcile(ctx context.Context) error
}
```

Services own the orchestration: allocation, rollback, state transitions and
events. They call adapters, never `os/exec` or `pfctl` directly.

## 🧪 Testability Rules

- Every interface has a fake or an in-memory implementation used by service
  tests.
- Golden fixtures are replayed by adapter tests only; services are tested with
  fakes so their tests stay fast and deterministic.
- The coverage gate runs per package; an interface with no testable behaviour
  is a design smell, not an exemption.
- Build-tagged files isolate FreeBSD-only syscalls so the suite still builds
  and runs on non-FreeBSD development hosts.

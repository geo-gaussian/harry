package jail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

// Fixed paths to the base-system jail tools.
const (
	DefaultJailBinary   = "/usr/sbin/jail"
	DefaultJLSBinary    = "/usr/sbin/jls"
	DefaultJExecBinary  = "/usr/sbin/jexec"
	DefaultUmountBinary = "/sbin/umount"
)

// Adapter executes jail(8), jls(8) and jexec(8) through a runner.
type Adapter struct {
	runner       runner.CommandRunner
	jailBinary   string
	jlsBinary    string
	jexecBinary  string
	umountBinary string
	mkdirAll     func(string, os.FileMode) error
	writeFile    func(string, []byte) error
	buildFiles   buildFileOps
}

var _ Manager = (*Adapter)(nil)

// New returns an adapter that runs the fixed jail tools through r.
func New(r runner.CommandRunner) *Adapter {
	return &Adapter{
		runner:       r,
		jailBinary:   DefaultJailBinary,
		jlsBinary:    DefaultJLSBinary,
		jexecBinary:  DefaultJExecBinary,
		umountBinary: DefaultUmountBinary,
		mkdirAll:     os.MkdirAll,
		writeFile:    writeConfig,
		buildFiles:   defaultBuildFileOps(),
	}
}

// Start renders the jail configuration, writes it with mode 0600, starts the
// jail with jail -f <file> -c and returns its JID.
func (a *Adapter) Start(ctx context.Context, params Params) (int, error) {
	config, err := RenderConfig(params)
	if err != nil {
		return 0, err
	}
	if err := a.mkdirAll(filepath.Dir(params.ConfigPath), 0o700); err != nil {
		return 0, fmt.Errorf("creating jail config directory: %w", err)
	}
	if err := a.writeFile(params.ConfigPath, config); err != nil {
		return 0, fmt.Errorf("writing %s: %w", params.ConfigPath, err)
	}

	result, err := a.runner.Run(ctx, a.jailBinary, "-f", params.ConfigPath, "-c")
	if err != nil {
		return 0, fmt.Errorf("starting jail %s: %w", params.Name, err)
	}
	if result.ExitCode != 0 {
		return 0, jailFailure("starting jail", params.Name, result.Stderr)
	}
	return a.jid(ctx, params.Name)
}

func (a *Adapter) jid(ctx context.Context, name string) (int, error) {
	result, err := a.runner.Run(ctx, a.jlsBinary, "--libxo=json", "-j", name)
	if err != nil {
		return 0, fmt.Errorf("reading the JID of %s: %w", name, err)
	}
	if result.ExitCode != 0 {
		if errors.Is(classify(result.Stderr), ErrNotFound) {
			// The entry-point command may have exited before jls ran.
			return 0, nil
		}
		return 0, jailFailure("reading the JID of", name, result.Stderr)
	}

	jails, err := parseJLS(result.Stdout)
	if err != nil {
		return 0, err
	}
	if len(jails) == 0 {
		// The entry-point command may have exited before jls ran.
		return 0, nil
	}
	if len(jails) != 1 {
		return 0, fmt.Errorf("jls reported %d jails for %s", len(jails), name)
	}
	if jails[0].JID <= 0 {
		return 0, fmt.Errorf("jls reported an invalid JID %d for %s", jails[0].JID, name)
	}
	return jails[0].JID, nil
}

// List returns the running jails reported by jls. The jail hostname is set to
// the jail name by run, so jls's hostname field is the name used in state.
func (a *Adapter) List(ctx context.Context) ([]Runtime, error) {
	result, err := a.runner.Run(ctx, a.jlsBinary, "--libxo=json")
	if err != nil {
		return nil, fmt.Errorf("listing jails: %w", err)
	}
	if result.ExitCode != 0 {
		return nil, jailFailure("listing jails", "", result.Stderr)
	}

	jails, err := parseJLS(result.Stdout)
	if err != nil {
		return nil, err
	}
	runtimes := make([]Runtime, 0, len(jails))
	for _, entry := range jails {
		runtimes = append(runtimes, Runtime{
			JID:  entry.JID,
			Name: entry.Hostname,
			Path: entry.Path,
			IP:   entry.IPv4,
		})
	}
	return runtimes, nil
}

// Exec runs command in ref through jexec. An attached execution uses the
// process's standard streams; otherwise stdout and stderr are captured.
func (a *Adapter) Exec(ctx context.Context, ref string, command []string, attached bool) (runner.Result, error) {
	if ref == "" || len(command) == 0 {
		return runner.Result{}, fmt.Errorf("%w: exec needs a jail and a command", ErrInvalidParams)
	}
	args := append([]string{ref}, command...)
	var result runner.Result
	var err error
	if attached {
		result, err = a.runner.RunAttached(ctx, a.jexecBinary, args...)
	} else {
		result, err = a.runner.Run(ctx, a.jexecBinary, args...)
	}
	if err != nil {
		return runner.Result{}, fmt.Errorf("executing in jail %s: %w", ref, err)
	}
	return result, nil
}

// Stop asks jail(8) to stop ref. The timeout bounds the clean shutdown; the
// lifecycle stop service applies signal escalation and records the state.
func (a *Adapter) Stop(ctx context.Context, ref string, _ string, timeout time.Duration) error {
	if ref == "" {
		return fmt.Errorf("%w: stop needs a jail", ErrInvalidParams)
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	result, err := a.runner.Run(ctx, a.jailBinary, "-r", ref)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("stopping jail %s: timed out after %s: %w", ref, timeout, err)
		}
		return fmt.Errorf("stopping jail %s: %w", ref, err)
	}
	if result.ExitCode != 0 {
		return jailFailure("stopping jail", ref, result.Stderr)
	}
	return nil
}

// Unmount force-unmounts path, used for devfs and nullfs before destroy.
func (a *Adapter) Unmount(ctx context.Context, path string) error {
	if path == "" {
		return fmt.Errorf("%w: unmount needs a path", ErrInvalidParams)
	}
	result, err := a.runner.Run(ctx, a.umountBinary, "-f", path)
	if err != nil {
		return fmt.Errorf("unmounting %s: %w", path, err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("unmounting %s: %s", path, strings.TrimSpace(string(result.Stderr)))
	}
	return nil
}

// Remove asks jail(8) to remove ref. The lifecycle rm service removes the
// dataset, config, allocations and rules.
func (a *Adapter) Remove(ctx context.Context, ref string) error {
	if ref == "" {
		return fmt.Errorf("%w: remove needs a jail", ErrInvalidParams)
	}
	result, err := a.runner.Run(ctx, a.jailBinary, "-r", ref)
	if err != nil {
		return fmt.Errorf("removing jail %s: %w", ref, err)
	}
	if result.ExitCode != 0 {
		return jailFailure("removing jail", ref, result.Stderr)
	}
	return nil
}

type jlsReport struct {
	Version string `json:"__version"`
	Jails   struct {
		Entries []jlsEntry `json:"jail"`
	} `json:"jail-information"`
}

type jlsEntry struct {
	JID      int    `json:"jid"`
	IPv4     string `json:"ipv4"`
	Hostname string `json:"hostname"`
	Path     string `json:"path"`
}

func parseJLS(data []byte) ([]jlsEntry, error) {
	var report jlsReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, fmt.Errorf("parsing jls JSON: %w", err)
	}
	if report.Version != "2" {
		return nil, fmt.Errorf("unsupported jls JSON version %q", report.Version)
	}
	return report.Jails.Entries, nil
}

func writeConfig(path string, data []byte) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

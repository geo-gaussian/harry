package zfs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

// DefaultBinary is the fixed path to zfs(8).
const DefaultBinary = "/sbin/zfs"

// Adapter executes zfs(8) through a runner.CommandRunner.
type Adapter struct {
	runner runner.CommandRunner
	binary string
}

var _ Manager = (*Adapter)(nil)

// New returns an adapter that runs the fixed zfs binary through r.
func New(r runner.CommandRunner) *Adapter {
	return &Adapter{runner: r, binary: DefaultBinary}
}

// EnsureDataset creates name and its ancestors when it does not exist.
func (a *Adapter) EnsureDataset(ctx context.Context, name string) (bool, error) {
	exists, err := a.Exists(ctx, name)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}

	if _, err := a.run(ctx, "create", "-p", name); err != nil {
		// A concurrent creator is harmless: the dataset now exists.
		if errors.Is(err, ErrExists) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Exists reports whether name is a dataset.
func (a *Adapter) Exists(ctx context.Context, name string) (bool, error) {
	if _, err := a.run(ctx, "list", "-H", "-p", "-o", "name", name); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// List returns every dataset name.
func (a *Adapter) List(ctx context.Context) ([]string, error) {
	output, err := a.run(ctx, "list", "-H", "-p", "-o", "name")
	if err != nil {
		return nil, err
	}
	return splitLines(output), nil
}

// Snapshot creates dataset@snapshot.
func (a *Adapter) Snapshot(ctx context.Context, dataset, snapshot string) error {
	_, err := a.run(ctx, "snapshot", dataset+"@"+snapshot)
	return err
}

// SnapshotExists reports whether dataset@snapshot exists.
func (a *Adapter) SnapshotExists(ctx context.Context, dataset, snapshot string) (bool, error) {
	if _, err := a.run(ctx, "list", "-H", "-p", "-o", "name", dataset+"@"+snapshot); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ListSnapshots returns the snapshot names of dataset without the dataset@
// prefix.
func (a *Adapter) ListSnapshots(ctx context.Context, dataset string) ([]string, error) {
	output, err := a.run(ctx, "list", "-H", "-p", "-o", "name", "-t", "snapshot", "-d", "1", dataset)
	if err != nil {
		return nil, err
	}
	prefix := dataset + "@"
	names := make([]string, 0)
	for _, line := range splitLines(output) {
		if strings.HasPrefix(line, prefix) {
			names = append(names, strings.TrimPrefix(line, prefix))
		}
	}
	return names, nil
}

// Clone clones snapshot to target.
func (a *Adapter) Clone(ctx context.Context, snapshot, target string) error {
	_, err := a.run(ctx, "clone", snapshot, target)
	return err
}

// Mount mounts dataset at its configured mountpoint.
func (a *Adapter) Mount(ctx context.Context, dataset string) error {
	_, err := a.run(ctx, "mount", dataset)
	return err
}

// Unmount unmounts dataset, forcing the operation when requested.
func (a *Adapter) Unmount(ctx context.Context, dataset string, force bool) error {
	args := []string{"unmount"}
	if force {
		args = append(args, "-f")
	}
	args = append(args, dataset)
	_, err := a.run(ctx, args...)
	return err
}

// Destroy destroys dataset, recursively when requested.
func (a *Adapter) Destroy(ctx context.Context, dataset string, recursive bool) error {
	args := []string{"destroy"}
	if recursive {
		args = append(args, "-r")
	}
	args = append(args, dataset)
	_, err := a.run(ctx, args...)
	return err
}

// Rename renames from to to.
func (a *Adapter) Rename(ctx context.Context, from, to string) error {
	_, err := a.run(ctx, "rename", from, to)
	return err
}

// GetProperty returns the value of key on dataset.
func (a *Adapter) GetProperty(ctx context.Context, dataset, key string) (string, error) {
	output, err := a.run(ctx, "get", "-H", "-p", "-o", "value", key, dataset)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// SetProperty sets key=value on dataset.
func (a *Adapter) SetProperty(ctx context.Context, dataset, key, value string) error {
	_, err := a.run(ctx, "set", key+"="+value, dataset)
	return err
}

func (a *Adapter) run(ctx context.Context, args ...string) ([]byte, error) {
	result, err := a.runner.Run(ctx, a.binary, args...)
	if err != nil {
		return nil, fmt.Errorf("running zfs %s: %w", strings.Join(args, " "), err)
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("zfs %s: %w", strings.Join(args, " "), classify(result.Stderr))
	}
	return result.Stdout, nil
}

func splitLines(output []byte) []string {
	lines := make([]string, 0)
	for _, line := range strings.Split(string(output), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

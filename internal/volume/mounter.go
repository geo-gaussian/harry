package volume

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

type HostMounter struct {
	runner                    runner.CommandRunner
	mountBinary, umountBinary string
	stat                      func(string) (os.FileInfo, error)
	mkdirAll                  func(string, os.FileMode) error
}

func NewHostMounter(r runner.CommandRunner) *HostMounter {
	return &HostMounter{
		runner:       r,
		mountBinary:  "/sbin/mount",
		umountBinary: "/sbin/umount",
		stat:         os.Stat,
		mkdirAll:     os.MkdirAll,
	}
}

// Validate checks every mount source and destination before any host change.
func (m *HostMounter) Validate(ctx context.Context, mounts []jail.Mount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, mount := range mounts {
		if err := m.validateMount(mount); err != nil {
			return err
		}
	}
	return nil
}

func (m *HostMounter) validateMount(mount jail.Mount) error {
	switch mount.Type {
	case jail.MountTypeVolume, jail.MountTypeBind:
		if mount.Source == "" || mount.Source == "/" || !path.IsAbs(mount.Source) ||
			path.Clean(mount.Source) != mount.Source || hasControl(mount.Source) {
			return fmt.Errorf("%w: mount source %q must be a normalized absolute non-root path",
				ErrInvalidMount, mount.Source)
		}
		if _, err := normalizeMountDestination(mount.Destination); err != nil {
			return err
		}
		info, err := m.stat(mount.Source)
		if err != nil {
			return fmt.Errorf("%w: checking mount source %s: %w", ErrInvalidMount, mount.Source, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: mount source %s is not a directory", ErrInvalidMount, mount.Source)
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported mount type %q", ErrInvalidMount, mount.Type)
	}
}

// MountAll creates target directories and mounts nullfs entries in order. A
// failure unmounts entries already applied and joins cleanup errors.
func (m *HostMounter) MountAll(ctx context.Context, root string, mounts []jail.Mount) error {
	if len(mounts) == 0 {
		return nil
	}
	if err := validateMountRoot(root); err != nil {
		return err
	}
	if err := m.Validate(ctx, mounts); err != nil {
		return err
	}
	applied := make([]jail.Mount, 0, len(mounts))
	for _, mount := range mounts {
		target := mountTarget(root, mount.Destination)
		if err := m.mkdirAll(target, 0o755); err != nil {
			return errors.Join(fmt.Errorf("%w: creating mount target %s: %w", ErrInvalidMount, target, err),
				m.unmountApplied(ctx, root, applied))
		}
		args := []string{"-t", "nullfs"}
		if mount.ReadOnly {
			args = append(args, "-o", "ro")
		}
		args = append(args, mount.Source, target)
		result, err := m.runner.Run(ctx, m.mountBinary, args...)
		if err != nil {
			return errors.Join(fmt.Errorf("mounting %s at %s: %w", mount.Source, mount.Destination, err),
				m.unmountApplied(ctx, root, applied))
		}
		if result.ExitCode != 0 {
			return errors.Join(fmt.Errorf("mounting %s at %s: %s",
				mount.Source, mount.Destination, strings.TrimSpace(string(result.Stderr))),
				m.unmountApplied(ctx, root, applied))
		}
		applied = append(applied, mount)
	}
	return nil
}

// UnmountAll force-unmounts jail mounts in reverse order.
func (m *HostMounter) UnmountAll(ctx context.Context, root string, mounts []jail.Mount) error {
	if len(mounts) == 0 {
		return nil
	}
	if err := validateMountRoot(root); err != nil {
		return err
	}
	failures := make([]error, 0)
	for index := len(mounts) - 1; index >= 0; index-- {
		mount := mounts[index]
		if _, err := normalizeMountDestination(mount.Destination); err != nil {
			failures = append(failures, err)
			continue
		}
		target := mountTarget(root, mount.Destination)
		result, err := m.runner.Run(ctx, m.umountBinary, "-f", target)
		if err != nil {
			failures = append(failures, fmt.Errorf("unmounting %s: %w", mount.Destination, err))
			continue
		}
		if result.ExitCode != 0 && !strings.Contains(strings.ToLower(string(result.Stderr)), "not mounted") {
			failures = append(failures, fmt.Errorf("unmounting %s: %s",
				mount.Destination, strings.TrimSpace(string(result.Stderr))))
		}
	}
	return errors.Join(failures...)
}

func (m *HostMounter) unmountApplied(ctx context.Context, root string, mounts []jail.Mount) error {
	if len(mounts) == 0 {
		return nil
	}
	return m.UnmountAll(ctx, root, mounts)
}

func validateMountRoot(root string) error {
	if root == "" || root == "/" || !path.IsAbs(root) || path.Clean(root) != root || hasControl(root) {
		return fmt.Errorf("%w: jail root %q must be a normalized absolute non-root path", ErrInvalidMount, root)
	}
	return nil
}

func mountTarget(root, destination string) string {
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(destination, "/")))
}

package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func applyBootstrapActions(ctx context.Context, actions []bootstrapAction) error {
	var undoStack []func() error
	for _, action := range actions {
		undo, err := action.apply(ctx)
		if err != nil {
			return errors.Join(err, runUndo(undoStack))
		}
		if undo != nil {
			undoStack = append(undoStack, undo)
		}
	}
	return nil
}

func runUndo(undoStack []func() error) error {
	var errs []error
	for index := len(undoStack) - 1; index >= 0; index-- {
		if err := undoStack[index](); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (b *Bootstrap) groupCreateAction() bootstrapAction {
	return bootstrapAction{apply: func(ctx context.Context) (func() error, error) {
		if err := b.runCommand(ctx, b.pwCommand, "groupadd", "-n", DefaultSocketGroup); err != nil {
			return nil, fmt.Errorf("creating group %s: %w", DefaultSocketGroup, err)
		}
		return func() error {
			if err := b.runCommand(context.Background(), b.pwCommand, "groupdel", "-n", DefaultSocketGroup); err != nil {
				return fmt.Errorf("removing group %s: %w", DefaultSocketGroup, err)
			}
			return nil
		}, nil
	}}
}

func (b *Bootstrap) serviceAction(action string) bootstrapAction {
	return bootstrapAction{apply: func(ctx context.Context) (func() error, error) {
		if err := b.runCommand(ctx, b.serviceCommand, "potter", action); err != nil {
			return nil, fmt.Errorf("service potter %s: %w", action, err)
		}
		return nil, nil
	}}
}

func (b *Bootstrap) datasetAction(name string) bootstrapAction {
	return bootstrapAction{apply: func(ctx context.Context) (func() error, error) {
		created, err := b.datasets.EnsureDataset(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("creating managed dataset %s: %w", name, err)
		}
		if !created {
			return nil, nil
		}
		return func() error {
			if err := b.datasets.Destroy(context.Background(), name, false); err != nil {
				return fmt.Errorf("removing managed dataset %s: %w", name, err)
			}
			return nil
		}, nil
	}}
}

func (b *Bootstrap) mkdirAction(path string, mode os.FileMode) bootstrapAction {
	return bootstrapAction{apply: func(ctx context.Context) (func() error, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := b.mkdirAll(path, mode); err != nil {
			return nil, fmt.Errorf("creating directory %s: %w", path, err)
		}
		if err := b.chmod(path, mode); err != nil {
			_ = b.remove(path)
			return nil, fmt.Errorf("setting directory mode %s: %w", path, err)
		}
		return func() error {
			if err := b.remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("removing directory %s: %w", path, err)
			}
			return nil
		}, nil
	}}
}

func (b *Bootstrap) chmodAction(path string, mode, oldMode os.FileMode) bootstrapAction {
	return bootstrapAction{apply: func(ctx context.Context) (func() error, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := b.chmod(path, mode); err != nil {
			return nil, fmt.Errorf("setting mode on %s: %w", path, err)
		}
		return func() error {
			if err := b.chmod(path, oldMode); err != nil {
				return fmt.Errorf("restoring mode on %s: %w", path, err)
			}
			return nil
		}, nil
	}}
}

func (b *Bootstrap) writeAction(
	path string, data []byte, mode os.FileMode, existed bool, oldData []byte, oldMode os.FileMode,
) bootstrapAction {
	copiedData := append([]byte(nil), data...)
	copiedOld := append([]byte(nil), oldData...)
	return bootstrapAction{apply: func(ctx context.Context) (func() error, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := b.writeFile(path, copiedData, mode); err != nil {
			return nil, fmt.Errorf("writing %s: %w", path, err)
		}
		return func() error {
			if existed {
				if err := b.writeFile(path, copiedOld, oldMode); err != nil {
					return fmt.Errorf("restoring %s: %w", path, err)
				}
				return nil
			}
			if err := b.remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("removing %s: %w", path, err)
			}
			return nil
		}, nil
	}}
}

func (b *Bootstrap) runCommand(ctx context.Context, name string, args ...string) error {
	result, err := b.runner.Run(ctx, name, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(string(result.Stderr))
		if message == "" {
			message = strings.TrimSpace(string(result.Stdout))
		}
		if message == "" {
			message = fmt.Sprintf("exit status %d", result.ExitCode)
		}
		return fmt.Errorf("%s: %s", filepath.Base(name), message)
	}
	return nil
}

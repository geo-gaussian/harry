package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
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

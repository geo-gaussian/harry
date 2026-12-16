package host

import (
	"context"
	"errors"
	"fmt"
)

func (s *Setup) applyPF(ctx context.Context, block ManagedBlock) error {
	_, existed, err := s.files.Read(block.Path)
	if err != nil {
		return err
	}

	temp := block.Path + TempSuffix
	if err := s.files.WriteAtomic(temp, block.Content, 0); err != nil {
		return fmt.Errorf("writing candidate %s: %w", temp, err)
	}
	if err := s.pfConf.Validate(ctx, temp); err != nil {
		if cleanupErr := s.files.RestoreOrRemove(temp, "", false); cleanupErr != nil {
			return errors.Join(err, fmt.Errorf("removing candidate %s: %w", temp, cleanupErr))
		}
		return err
	}
	if err := s.files.RestoreOrRemove(temp, "", false); err != nil {
		return fmt.Errorf("removing candidate %s: %w", temp, err)
	}

	if err := s.files.CopyBackup(block.Path, block.BackupPath); err != nil {
		return fmt.Errorf("backing up %s: %w", block.Path, err)
	}
	if err := s.files.WriteAtomic(block.Path, block.Content, 0); err != nil {
		return fmt.Errorf("writing %s: %w", block.Path, err)
	}
	if err := s.pfConf.Reload(ctx, block.Path); err != nil {
		return rollbackManaged(s.files, block.Path, block.BackupPath, existed, err)
	}
	return nil
}

func (s *Setup) applyDevfs(ctx context.Context, block ManagedBlock) error {
	_, existed, err := s.files.Read(block.Path)
	if err != nil {
		return err
	}
	if err := s.files.CopyBackup(block.Path, block.BackupPath); err != nil {
		return fmt.Errorf("backing up %s: %w", block.Path, err)
	}
	if err := s.files.WriteAtomic(block.Path, block.Content, 0); err != nil {
		return fmt.Errorf("writing %s: %w", block.Path, err)
	}
	if err := s.devfsRules.Reload(ctx); err != nil {
		return rollbackManaged(s.files, block.Path, block.BackupPath, existed, err)
	}
	return nil
}

func rollbackManaged(files FileWriter, path, backup string, existed bool, cause error) error {
	if err := files.RestoreOrRemove(path, backup, existed); err != nil {
		return errors.Join(cause, fmt.Errorf("rolling back %s: %w", path, err))
	}
	return cause
}

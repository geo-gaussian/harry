package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func (s *buildSession) removeBuildJail(ctx context.Context) error {
	if err := s.e.buildJail.Remove(ctx, s.jailName); err != nil && !errors.Is(err, jail.ErrNotFound) {
		return fmt.Errorf("removing build jail %s: %w", s.jailName, err)
	}
	s.jailActive = false
	if s.jailMountpoint != "" {
		_ = s.e.buildJail.Unmount(ctx, filepath.Join(s.jailMountpoint, "dev"))
	}
	return nil
}

func (s *buildSession) releaseLease(ctx context.Context) error {
	if !s.leaseAcquired || s.e.leases == nil {
		return nil
	}
	if err := s.e.leases.Release(ctx, s.id, s.address); err != nil {
		return fmt.Errorf("releasing build address: %w", err)
	}
	s.leaseAcquired = false
	return nil
}

func (s *buildSession) removeConfig() error {
	if err := s.e.removeFile(s.configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing build config %s: %w", s.configPath, err)
	}
	return nil
}

func (s *buildSession) clearRecord(ctx context.Context) error {
	if !s.recordSaved {
		return nil
	}
	if err := s.e.store.SaveBuilds(ctx, state.BuildsFile{
		SchemaVersion: state.BuildsSchemaVersion,
	}); err != nil {
		return fmt.Errorf("clearing build transaction: %w", err)
	}
	s.recordSaved = false
	return nil
}

func (s *buildSession) rollbackImage(ctx context.Context) error {
	images, err := s.e.store.LoadImages(ctx)
	if err != nil {
		return fmt.Errorf("loading image state for rollback: %w", err)
	}
	images.Images = append([]jail.Image(nil), s.previousImages...)
	if err := s.e.store.SaveImages(ctx, images); err != nil {
		return fmt.Errorf("rolling back built image: %w", err)
	}
	s.imageSaved = false
	return nil
}

func (s *buildSession) cleanupFailure() error {
	ctx := context.WithoutCancel(s.ctx)
	failures := make([]error, 0)
	residue := false
	if s.imageSaved {
		if err := s.rollbackImage(ctx); err != nil {
			failures = append(failures, err)
			residue = true
		}
	}
	if s.uncommittedLayer != "" {
		if err := s.e.publisher.DestroyWorking(ctx, s.uncommittedLayer); err != nil {
			failures = append(failures, err)
			residue = true
		} else {
			s.uncommittedLayer = ""
		}
	}
	if s.workingCreated {
		if err := s.e.publisher.DestroyWorking(ctx, s.workingDataset); err != nil {
			failures = append(failures, err)
			residue = true
		} else {
			s.workingCreated = false
		}
	}
	if s.jailActive && s.e.buildJail != nil {
		if err := s.removeBuildJail(ctx); err != nil {
			failures = append(failures, err)
			residue = true
		}
	}
	if err := s.removeConfig(); err != nil {
		failures = append(failures, err)
		residue = true
	}
	if err := s.releaseLease(ctx); err != nil {
		failures = append(failures, err)
		residue = true
	}
	if s.recordSaved && !residue {
		if err := s.clearRecord(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	if err := s.appendEvent(ctx, state.ActionBuildFail, state.OutcomeFailure, map[string]any{
		"step": s.record.Step,
	}); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

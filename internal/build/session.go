package build

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/state"
)

func (s *buildSession) run() (Result, error) {
	if err := s.start(); err != nil {
		return Result{}, err
	}
	for index := range s.planned.steps {
		if err := s.executeStep(index); err != nil {
			return Result{}, err
		}
	}
	record, err := s.registerImage()
	if err != nil {
		return Result{}, err
	}
	if err := s.emitDeferredSummary(); err != nil {
		return Result{}, err
	}
	if err := s.emitProgress(ProgressEvent{
		Type: ProgressTypeResult, Identity: record.Identity, Digest: record.Digest,
	}); err != nil {
		return Result{}, err
	}
	if err := s.finish(record); err != nil {
		return Result{}, err
	}
	return Result{
		Selection:        s.planned.selection,
		Warnings:         append([]jailfile.Warning(nil), s.warnings...),
		Image:            record,
		Identity:         record.Identity,
		ProgressStreamed: s.options.Progress != nil,
	}, nil
}

func (s *buildSession) start() error {
	if err := s.emitProgress(ProgressEvent{
		Type: ProgressTypePlan, Mode: string(s.planned.selection.Mode), Source: s.planned.selection.Path,
	}); err != nil {
		return err
	}
	now := s.e.now().UTC()
	s.record = jail.BuildRecord{
		ID: s.id, SourcePath: s.planned.selection.Path, Mode: string(s.planned.selection.Mode),
		Step: 0, Parent: s.planned.base.Digest, WorkingDataset: s.workingDataset,
		JailName: s.jailName, JailConfigPath: s.configPath, Address: s.address,
		StartedAt: now, UpdatedAt: now,
	}
	if err := s.e.store.SaveBuilds(s.ctx, state.BuildsFile{
		SchemaVersion: state.BuildsSchemaVersion, Builds: []jail.BuildRecord{s.record},
	}); err != nil {
		return fmt.Errorf("recording build transaction: %w", err)
	}
	s.recordSaved = true
	if err := s.appendEvent(s.ctx, state.ActionBuildStart, state.OutcomeSuccess, map[string]any{
		"mode": string(s.planned.selection.Mode), "source": s.planned.selection.Path,
	}); err != nil {
		return err
	}
	for _, warning := range s.warnings {
		if err := s.recordWarning(s.ctx, warning); err != nil {
			return err
		}
	}
	return nil
}

func (s *buildSession) persistRecord() error {
	s.record.UpdatedAt = s.e.now().UTC()
	if err := s.e.store.SaveBuilds(s.ctx, state.BuildsFile{
		SchemaVersion: state.BuildsSchemaVersion, Builds: []jail.BuildRecord{s.record},
	}); err != nil {
		return fmt.Errorf("updating build transaction: %w", err)
	}
	return nil
}

func (s *buildSession) registerImage() (jail.Image, error) {
	images, err := s.e.store.LoadImages(s.ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading existing images: %w", err)
	}
	config, err := s.resolveFinalConfig()
	if err != nil {
		return jail.Image{}, err
	}
	layerIDs := make([]string, 0, len(s.chain))
	for _, layer := range s.chain {
		layerIDs = append(layerIDs, layer.Identity)
	}
	digest := ImageDigest(s.planned.base.Digest, layerIDs)
	identity := s.repo + ":" + s.tag + "@" + digest
	top := s.chain[len(s.chain)-1]
	record := jail.Image{
		Identity: identity, Repository: s.repo, Tag: s.tag, Digest: digest,
		SizeBytes:    s.planned.base.SizeBytes,
		Architecture: s.planned.base.Architecture, Release: s.planned.base.Release,
		Kind: jail.ImageBuilt, BaseImage: s.planned.base.Digest, Layers: layerIDs,
		Config: config, Dataset: top.Dataset, Snapshot: top.Snapshot,
		EncodingVersion: encode.Version, CreatedAt: s.e.now().UTC(),
	}
	previous := append([]jail.Image(nil), images.Images...)
	kept := make([]jail.Image, 0, len(images.Images)+1)
	for _, existing := range images.Images {
		if existing.Identity == identity || (existing.Repository == s.repo && existing.Tag == s.tag) {
			continue
		}
		kept = append(kept, existing)
	}
	images.Images = append(kept, record)
	if err := s.e.store.SaveImages(s.ctx, images); err != nil {
		return jail.Image{}, fmt.Errorf("registering built image: %w", err)
	}
	s.imageSaved = true
	s.previousImages = previous
	return record, nil
}

func (s *buildSession) resolveFinalConfig() (jail.ImageConfig, error) {
	config := s.planned.finalConfig.Clone()
	if config.User == "" || config.UserID != nil {
		return config, nil
	}
	dataset := s.chain[len(s.chain)-1].Dataset
	mountpoint, err := s.e.datasets.GetProperty(s.ctx, dataset, "mountpoint")
	if err != nil {
		return jail.ImageConfig{}, fmt.Errorf("reading top layer mountpoint: %w", err)
	}
	if !usableMountpoint(mountpoint) {
		return jail.ImageConfig{}, fmt.Errorf("top layer %s has unusable mountpoint %q", dataset, mountpoint)
	}
	passwd, err := readImageDatabase(mountpoint, "etc/passwd")
	if err != nil {
		return jail.ImageConfig{}, err
	}
	group, err := readImageDatabase(mountpoint, "etc/group")
	if err != nil {
		return jail.ImageConfig{}, err
	}
	if err := jail.ResolveUserIDs(&config, passwd, group); err != nil {
		return jail.ImageConfig{}, fmt.Errorf("resolving image USER %s: %w", config.User, err)
	}
	return config, nil
}

func (s *buildSession) finish(record jail.Image) error {
	if err := s.removeConfig(); err != nil {
		return err
	}
	if err := s.releaseLease(s.ctx); err != nil {
		return err
	}
	if err := s.clearRecord(s.ctx); err != nil {
		return err
	}
	return s.appendEvent(s.ctx, state.ActionBuildDone, state.OutcomeSuccess, map[string]any{
		"image": record.Identity,
	})
}

func (s *buildSession) recordWarning(ctx context.Context, warning jailfile.Warning) error {
	if err := s.appendEvent(ctx, state.ActionBuildWarn, state.OutcomeWarning, map[string]any{
		"line": warning.Line, "directive": warning.Directive,
		"phase": warning.Phase, "message": warning.Message,
	}); err != nil {
		return err
	}
	return s.emitProgress(ProgressEvent{
		Type: ProgressTypeWarning, Line: warning.Line, Directive: warning.Directive,
		Phase: warning.Phase, Message: warning.Message,
	})
}

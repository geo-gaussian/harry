package build

import (
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func (s *buildSession) executeStep(index int) error {
	step := s.planned.steps[index]
	total := len(s.planned.steps)
	s.step = index + 1
	s.total = total
	cache := NewCache(s.e.store, s.e.datasets, s.options.DatasetRoot)
	decision, err := cache.Decide(s.ctx, step, s.options.NoCache)
	if err != nil {
		baseErr := fmt.Errorf("checking cache for step %d: %w", index+1, err)
		progressErr := s.emitProgress(ProgressEvent{
			Type: ProgressTypeStep, Step: index + 1, Total: total,
			Instruction: step.Summary, Outcome: ProgressOutcomeFailure,
		})
		if progressErr != nil {
			return errors.Join(baseErr, progressErr)
		}
		return baseErr
	}
	cacheLabel := progressCacheLabel(decision.Action)
	if err := s.emitProgress(ProgressEvent{
		Type: ProgressTypeCache, Step: index + 1, Total: total,
		Instruction: step.Summary, Cache: cacheLabel,
	}); err != nil {
		return err
	}
	stepErr := s.executeStepAction(index, step, decision)
	outcome := ProgressOutcomeSuccess
	if stepErr != nil {
		outcome = ProgressOutcomeFailure
	} else if step.Skipped {
		outcome = ProgressOutcomeSkipped
	}
	progressErr := s.emitProgress(ProgressEvent{
		Type: ProgressTypeStep, Step: index + 1, Total: total,
		Instruction: step.Summary, Cache: cacheLabel, Outcome: outcome,
	})
	if progressErr != nil {
		if stepErr != nil {
			return errors.Join(stepErr, progressErr)
		}
		return progressErr
	}
	return stepErr
}

func (s *buildSession) executeStepAction(index int, step PlannedLayer, decision CacheDecision) error {
	if decision.Action == CacheReuse {
		return s.reuseStep(index, step, *decision.Existing, true)
	}
	var mountpoint string
	if s.e.workspace != nil {
		workspace, err := s.e.workspace.PrepareWorkspace(s.ctx, WorkspaceRequest{
			DatasetRoot: s.options.DatasetRoot, ParentSnapshot: s.parentSnapshot, BuildID: s.id,
		})
		if err != nil {
			return fmt.Errorf("preparing working workspace for step %d: %w", index+1, err)
		}
		s.workingDataset = workspace.Dataset
		s.workingCreated = true
		mountpoint = workspace.Mountpoint
	} else {
		if err := s.e.publisher.CreateWorkingClone(s.ctx, s.parentSnapshot, s.workingDataset); err != nil {
			return fmt.Errorf("creating working clone for step %d: %w", index+1, err)
		}
		s.workingCreated = true
		var err error
		mountpoint, err = s.e.datasets.GetProperty(s.ctx, s.workingDataset, "mountpoint")
		if err != nil {
			return fmt.Errorf("reading working mountpoint: %w", err)
		}
	}
	if !usableMountpoint(mountpoint) {
		return fmt.Errorf("working dataset %s has unusable mountpoint %q", s.workingDataset, mountpoint)
	}
	if err := s.applyInstruction(step.Instruction, s.planned.stepConfigs[index], mountpoint); err != nil {
		return fmt.Errorf("line %d %s: %w", step.Instruction.Line, step.Instruction.Kind, err)
	}
	if decision.Action == CacheRebuild && decision.Existing != nil {
		return s.compareRebuild(index, step, *decision.Existing, mountpoint)
	}
	return s.publishNew(index, step)
}

func (s *buildSession) reuseStep(index int, step PlannedLayer, layer jail.Layer, cacheHit bool) error {
	s.chain = append(s.chain, layer)
	s.parentSnapshot = layer.Dataset + "@" + layer.Snapshot
	s.record.Step = index + 1
	s.record.Parent = layer.Identity
	s.record.StagingSnapshot = ""
	if err := s.persistRecord(); err != nil {
		return err
	}
	action := state.ActionBuildHit
	if step.Skipped {
		action = state.ActionBuildSkip
	} else if !cacheHit {
		action = state.ActionBuildStep
	}
	return s.appendEvent(s.ctx, action, state.OutcomeSuccess, map[string]any{
		"step": index + 1, "layer": layer.Identity, "summary": step.Summary, "cache": cacheHit,
	})
}

func (s *buildSession) compareRebuild(index int, step PlannedLayer, existing jail.Layer, mountpoint string) error {
	existingMountpoint, err := s.e.datasets.GetProperty(s.ctx, existing.Dataset, "mountpoint")
	if err != nil {
		return fmt.Errorf("reading existing layer mountpoint: %w", err)
	}
	if !usableMountpoint(existingMountpoint) {
		return fmt.Errorf("existing layer %s has unusable mountpoint %q", existing.Identity, existingMountpoint)
	}
	equal, err := s.compareTrees(mountpoint, existingMountpoint, existing)
	if err != nil {
		return fmt.Errorf("comparing rebuilt layer %s: %w", step.Identity, err)
	}
	if err := CheckConflict(step, &existing, equal); err != nil {
		return err
	}
	if err := s.e.publisher.DestroyWorking(s.ctx, s.workingDataset); err != nil {
		return fmt.Errorf("discarding rebuilt layer working clone: %w", err)
	}
	s.workingCreated = false
	return s.reuseStep(index, step, existing, false)
}

func (s *buildSession) compareTrees(left, right string, existing jail.Layer) (bool, error) {
	leftChanges, leftErr := s.e.datasets.Diff(s.ctx, s.parentSnapshot, s.workingDataset)
	rightChanges, rightErr := s.e.datasets.Diff(s.ctx, s.parentSnapshot, existing.Dataset)
	if leftErr == nil && rightErr == nil {
		paths, err := mergeChangedPaths(left, right, leftChanges, rightChanges)
		if err != nil {
			return false, err
		}
		return compareTreePaths(s.ctx, left, right, paths, defaultFileOps())
	}
	return s.e.compareTrees(s.ctx, left, right)
}

func (s *buildSession) publishNew(index int, step PlannedLayer) error {
	layerDataset, err := LayerDataset(s.options.DatasetRoot, step.Identity)
	if err != nil {
		return err
	}
	s.record.Step = index + 1
	s.record.StagingSnapshot = LayerSnapshotName
	if err := s.persistRecord(); err != nil {
		return err
	}
	var published bool
	if session, ok := s.e.buildJail.(BuildSessionService); ok {
		result, err := session.Publish(s.ctx, PublishRequest{
			DatasetRoot: s.options.DatasetRoot, WorkingDataset: s.workingDataset,
			LayerIdentity: step.Identity, Parent: step.Parent,
			Mode: string(s.planned.selection.Mode),
		})
		if result.Published {
			published = true
			layerDataset = result.LayerDataset
		}
		if published {
			s.uncommittedLayer = layerDataset
		}
		if err != nil {
			return fmt.Errorf("publishing layer %s: %w", step.Identity, err)
		}
	} else {
		if err := s.e.publisher.Snapshot(s.ctx, s.workingDataset, LayerSnapshotName); err != nil {
			return fmt.Errorf("snapshotting working layer: %w", err)
		}
		var err error
		published, err = s.e.publisher.Publish(s.ctx, s.workingDataset, layerDataset,
			step.Identity, step.Parent, string(s.planned.selection.Mode))
		if published {
			s.uncommittedLayer = layerDataset
		}
		if err != nil {
			return fmt.Errorf("publishing layer %s: %w", step.Identity, err)
		}
	}
	s.workingCreated = false
	layer := jail.Layer{
		Identity: step.Identity, Parent: step.Parent, Mode: string(s.planned.selection.Mode),
		Instruction: step.Summary, Dataset: layerDataset, Snapshot: LayerSnapshotName,
		SizeBytes: 0, CreatedAt: s.e.now().UTC(), Skipped: step.Skipped, SkipPhase: step.SkipPhase,
	}
	images, err := s.e.store.LoadImages(s.ctx)
	if err != nil {
		return fmt.Errorf("loading images to record layer: %w", err)
	}
	images.Layers = append(images.Layers, layer)
	if err := s.e.store.SaveImages(s.ctx, images); err != nil {
		return fmt.Errorf("recording layer %s: %w", layer.Identity, err)
	}
	s.uncommittedLayer = ""
	s.chain = append(s.chain, layer)
	s.parentSnapshot = layer.Dataset + "@" + layer.Snapshot
	s.record.Parent = layer.Identity
	s.record.StagingSnapshot = ""
	if err := s.persistRecord(); err != nil {
		return err
	}
	action := state.ActionBuildStep
	if step.Skipped {
		action = state.ActionBuildSkip
	}
	return s.appendEvent(s.ctx, action, state.OutcomeSuccess, map[string]any{
		"step": index + 1, "layer": layer.Identity, "summary": step.Summary,
	})
}

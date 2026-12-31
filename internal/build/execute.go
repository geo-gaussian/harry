package build

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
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
	if err := s.e.publisher.CreateWorkingClone(s.ctx, s.parentSnapshot, s.workingDataset); err != nil {
		return fmt.Errorf("creating working clone for step %d: %w", index+1, err)
	}
	s.workingCreated = true
	mountpoint, err := s.e.datasets.GetProperty(s.ctx, s.workingDataset, "mountpoint")
	if err != nil {
		return fmt.Errorf("reading working mountpoint: %w", err)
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

func (s *buildSession) applyInstruction(instruction jailfile.Instruction,
	config jail.ImageConfig, mountpoint string) error {
	if instruction.Skipped {
		return nil
	}
	switch instruction.Kind {
	case "COPY", "ADD":
		passwd, err := readImageDatabase(mountpoint, "etc/passwd")
		if err != nil {
			return err
		}
		group, err := readImageDatabase(mountpoint, "etc/group")
		if err != nil {
			return err
		}
		options := ApplyOptions{
			Mode: s.planned.selection.Mode, Profile: jailfile.ProfileFor(s.planned.selection.Mode),
			DestinationRoot: mountpoint, Passwd: passwd, Group: group,
			Handler: s.e.archiveHandler, ops: s.e.fileOps,
		}
		var result ApplyResult
		if instruction.Kind == "COPY" {
			result, err = ApplyCopy(s.ctx, s.planned.reader, instruction, options)
		} else {
			result, err = ApplyAdd(s.ctx, s.planned.reader, instruction, options)
		}
		if err != nil {
			return err
		}
		for _, message := range result.Warnings {
			warning := jailfile.Warning{Line: instruction.Line, Directive: instruction.Kind, Message: message}
			s.warnings = append(s.warnings, warning)
			if err := s.recordWarning(s.ctx, warning); err != nil {
				return err
			}
		}
		return nil
	case "RUN":
		if s.e.buildJail == nil {
			return fmt.Errorf("RUN requires a build jail adapter")
		}
		if config.User != "" && config.UserID == nil {
			passwd, err := readImageDatabase(mountpoint, "etc/passwd")
			if err != nil {
				return err
			}
			group, err := readImageDatabase(mountpoint, "etc/group")
			if err != nil {
				return err
			}
			if err := jail.ResolveUserIDs(&config, passwd, group); err != nil {
				return fmt.Errorf("resolving RUN user %s: %w", config.User, err)
			}
		}
		command, err := runCommand(instruction, config)
		if err != nil {
			return err
		}
		bootstrap := newBuildBootstrapContext(config)
		resolverConfig, err := s.e.readFile(s.e.resolverPath)
		if errors.Is(err, os.ErrNotExist) {
			resolverConfig = nil
			err = nil
		}
		if err != nil {
			return fmt.Errorf("reading host resolver configuration: %w", err)
		}
		spec := BuildJailSpec{
			ID: s.id, Name: s.jailName, Path: mountpoint, WorkingDataset: s.workingDataset,
			DevfsRuleset: s.options.DevfsRuleset,
			ConfigPath:   s.configPath, Address: s.address, NetworkCIDR: s.options.Subnet,
			Command: command, Env: bootstrap.RuntimeEnv, WorkDir: config.WorkDir,
			UserID: config.UserID, GroupID: config.GroupID, ResolverConfig: resolverConfig,
		}
		var output *runOutput
		if s.options.Progress != nil && !s.options.Quiet {
			stepNumber, total := s.step, s.total
			if stepNumber == 0 {
				stepNumber = 1
			}
			if total == 0 {
				total = 1
			}
			output = newRunOutput(stepNumber, total, config.Env, s.emitProgress)
			spec.Stdout = output.stdoutWriter()
			spec.Stderr = output.stderrWriter()
		}
		s.jailActive = true
		s.jailMountpoint = mountpoint
		result, runErr := s.e.buildJail.Run(s.ctx, spec)
		if output != nil {
			if finishErr := output.finish(); finishErr != nil && !errors.Is(runErr, finishErr) {
				if runErr == nil {
					runErr = finishErr
				} else {
					runErr = errors.Join(runErr, finishErr)
				}
			}
		}
		bootstrap.finish(runErr, result.ExitCode)
		removeErr := s.removeBuildJail(s.ctx)
		if runErr != nil {
			if removeErr != nil {
				return errors.Join(runErr, removeErr)
			}
			return runErr
		}
		if removeErr != nil {
			return removeErr
		}
		if result.ExitCode != 0 {
			stderr := ""
			if output != nil {
				stderr = output.stderrDetail()
			}
			if stderr == "" {
				stderr = boundedOutput(result.Stderr, config.Env)
			}
			if stderr != "" {
				return fmt.Errorf("%s exited with status %d: %s",
					instruction.SafeSummary(), result.ExitCode, stderr)
			}
			return fmt.Errorf("%s exited with status %d", instruction.SafeSummary(), result.ExitCode)
		}
		return nil
	case "WORKDIR":
		if len(instruction.Args) != 1 {
			return fmt.Errorf("WORKDIR requires one path")
		}
		target, err := resolveDestination(mountpoint, instruction.Args[0])
		if err != nil {
			return err
		}
		created := make([]string, 0)
		if err := ensureDestinationDirectory(effectiveFileOps(s.e.fileOps), mountpoint, target, &created); err != nil {
			return err
		}
		return nil
	case "USER":
		if len(instruction.Args) != 1 {
			return fmt.Errorf("USER requires one user[:group]")
		}
		passwd, err := readImageDatabase(mountpoint, "etc/passwd")
		if err != nil {
			return err
		}
		group, err := readImageDatabase(mountpoint, "etc/group")
		if err != nil {
			return err
		}
		if _, err := jail.ResolveUserSpec(instruction.Args[0], passwd, group); err != nil {
			return fmt.Errorf("resolving USER %s: %w", instruction.Args[0], err)
		}
		return nil
	case "VOLUME":
		created := make([]string, 0)
		for _, raw := range instruction.Args {
			target, err := resolveDestination(mountpoint, raw)
			if err != nil {
				return err
			}
			if err := ensureDestinationDirectory(effectiveFileOps(s.e.fileOps), mountpoint, target, &created); err != nil {
				return err
			}
		}
		return nil
	case "ENV", "EXPOSE", "SHELL", "LABEL", "MAINTAINER", "ENTRYPOINT", "CMD", "STOPSIGNAL", "HEALTHCHECK":
		return nil
	default:
		return fmt.Errorf("unsupported instruction %s", instruction.Kind)
	}
}

func readImageDatabase(mountpoint, name string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(mountpoint, filepath.FromSlash(name)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading image database %s: %w", name, err)
	}
	return data, nil
}

func runCommand(instruction jailfile.Instruction, config jail.ImageConfig) ([]string, error) {
	switch instruction.Form {
	case jailfile.CommandShell:
		shell := append([]string(nil), config.Shell...)
		if len(shell) == 0 {
			shell = []string{"/bin/sh", "-c"}
		}
		return append(shell, instruction.Command), nil
	case jailfile.CommandExec:
		return append([]string(nil), instruction.Args...), nil
	default:
		return nil, fmt.Errorf("RUN requires shell or exec form")
	}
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
	if err := s.e.publisher.Snapshot(s.ctx, s.workingDataset, LayerSnapshotName); err != nil {
		return fmt.Errorf("snapshotting working layer: %w", err)
	}
	published, err := s.e.publisher.Publish(s.ctx, s.workingDataset, layerDataset,
		step.Identity, step.Parent, string(s.planned.selection.Mode))
	if published {
		s.uncommittedLayer = layerDataset
	}
	if err != nil {
		return fmt.Errorf("publishing layer %s: %w", step.Identity, err)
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

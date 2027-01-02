package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
)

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
			DestinationRoot: mountpoint, WorkingDataset: s.workingDataset, Passwd: passwd, Group: group,
			Handler: s.e.archiveHandler, ops: s.e.fileOps,
		}
		var result ApplyResult
		if s.e.apply != nil {
			if instruction.Kind == "COPY" {
				result, err = s.e.apply.ApplyCopy(s.ctx, s.planned.reader, instruction, options)
			} else {
				result, err = s.e.apply.ApplyAdd(s.ctx, s.planned.reader, instruction, options)
			}
		} else if instruction.Kind == "COPY" {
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
		if s.options.Progress != nil {
			emit := s.emitProgress
			if s.options.Quiet {
				emit = func(ProgressEvent) error { return nil }
			}
			stepNumber, total := s.step, s.total
			if stepNumber == 0 {
				stepNumber = 1
			}
			if total == 0 {
				total = 1
			}
			output = newRunOutput(stepNumber, total, config.Env, emit)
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
		removeErr := s.removeBuildJail(context.WithoutCancel(s.ctx))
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
		if s.e.apply != nil {
			return s.applyDirectories(mountpoint, instruction.Args)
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
		if s.e.apply != nil {
			return s.applyDirectories(mountpoint, instruction.Args)
		}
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

func (s *buildSession) applyDirectories(mountpoint string, paths []string) error {
	return s.e.apply.EnsureDirectories(s.ctx, ApplyOptions{
		Mode: s.planned.selection.Mode, Profile: jailfile.ProfileFor(s.planned.selection.Mode),
		DestinationRoot: mountpoint, WorkingDataset: s.workingDataset,
	}, paths)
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

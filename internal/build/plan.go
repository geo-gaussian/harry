package build

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/image"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

var planLayers = PlanLayers

type plannedBuild struct {
	selection   jailfile.Selection
	plan        jailfile.Plan
	base        jail.Image
	steps       []PlannedLayer
	stepConfigs []jail.ImageConfig
	finalConfig jail.ImageConfig
	reader      ContextReader
}

type buildDirectory struct {
	readDir  func(string) ([]os.DirEntry, error)
	readFile func(string) ([]byte, error)
}

func (d buildDirectory) ReadDir(name string) ([]jailfile.Entry, error) {
	entries, err := d.readDir(name)
	if err != nil {
		return nil, err
	}
	result := make([]jailfile.Entry, 0, len(entries))
	for _, entry := range entries {
		result = append(result, jailfile.Entry{Name: entry.Name(), IsDir: entry.IsDir()})
	}
	return result, nil
}

func (d buildDirectory) ReadFile(name string) ([]byte, error) {
	return d.readFile(name)
}

func normalizeBuildTag(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", fmt.Errorf("build tag is required")
	}
	if strings.Contains(trimmed, "@") {
		return "", "", fmt.Errorf("build tag %q must be repository:tag", raw)
	}
	lastSlash := strings.LastIndex(trimmed, "/")
	if strings.LastIndex(trimmed, ":") <= lastSlash {
		trimmed += ":latest"
	}
	parsed, err := image.Parse(trimmed)
	if err != nil {
		return "", "", fmt.Errorf("invalid build tag %q: %w", raw, err)
	}
	return parsed.Repository, parsed.Tag, nil
}

func validateContextDir(value string) error {
	if value == "-" {
		return fmt.Errorf("stdin build contexts are not supported")
	}
	lowered := strings.ToLower(value)
	if strings.Contains(lowered, "://") || strings.HasPrefix(lowered, "git@") {
		return fmt.Errorf("URL build contexts are not supported")
	}
	return nil
}

func (e *Engine) plan(ctx context.Context, options Options) (plannedBuild, error) {
	workingDir, err := e.getwd()
	if err != nil {
		return plannedBuild{}, fmt.Errorf("resolving working directory: %w", err)
	}
	directory := buildDirectory{readDir: e.readDir, readFile: e.readFile}
	selection, err := jailfile.Discover(directory, workingDir, jailfile.DiscoveryOptions{
		ContextDir: options.ContextDir, FilePath: options.FilePath, FileSet: options.FileSet,
		StrictDocker: options.StrictDocker, StrictBSD: options.StrictBSD,
	})
	if err != nil {
		return plannedBuild{}, err
	}
	source, err := e.readFile(selection.Path)
	if err != nil {
		return plannedBuild{}, fmt.Errorf("reading build file %s: %w", selection.Path, err)
	}
	instructions, err := jailfile.Parse(source, selection.Mode)
	if err != nil {
		return plannedBuild{}, err
	}
	plan := jailfile.BuildPlan(selection, instructions)
	images, err := e.store.LoadImages(ctx)
	if err != nil {
		return plannedBuild{}, fmt.Errorf("loading images: %w", err)
	}
	base, err := image.Lookup(images.Images, instructions[0].Args[0])
	if err != nil {
		return plannedBuild{}, fmt.Errorf("resolving FROM %s: %w", instructions[0].Args[0], err)
	}
	if base.Dataset == "" || base.Snapshot == "" {
		return plannedBuild{}, fmt.Errorf("base image %s has no dataset or snapshot", base.Identity)
	}
	if base.Digest == "" {
		return plannedBuild{}, fmt.Errorf("base image %s has no digest", base.Identity)
	}
	reader, err := e.newContextReader(options.ContextDir, selection.Mode)
	if err != nil {
		return plannedBuild{}, fmt.Errorf("opening build context: %w", err)
	}
	handler := e.archiveHandler
	if handler == nil {
		handler = NewArchiveHandler()
	}
	profile := jailfile.ProfileFor(selection.Mode)
	inputs := make([]StepInput, 0, len(instructions)-1)
	configs := make([]jail.ImageConfig, 0, len(instructions)-1)
	for index, instruction := range instructions[1:] {
		contentDigest, err := stepContentDigest(ctx, reader, handler, instruction, selection.Mode, profile)
		if err != nil {
			return plannedBuild{}, fmt.Errorf("line %d %s: %w", instruction.Line, instruction.Kind, err)
		}
		before, err := jailfile.Compose(base.Config, instructions[1:1+index])
		if err != nil {
			return plannedBuild{}, fmt.Errorf("composing image metadata: %w", err)
		}
		configs = append(configs, before)
		inputs = append(inputs, StepInput{Instruction: instruction, ContentDigest: contentDigest})
	}
	finalConfig, err := jailfile.Compose(base.Config, instructions[1:])
	if err != nil {
		return plannedBuild{}, fmt.Errorf("composing image metadata: %w", err)
	}
	steps, err := planLayers(base.Digest, selection.Mode, inputs)
	if err != nil {
		return plannedBuild{}, err
	}
	return plannedBuild{
		selection: selection, plan: plan, base: base, steps: steps,
		stepConfigs: configs, finalConfig: finalConfig, reader: reader,
	}, nil
}

func stepContentDigest(ctx context.Context, reader ContextReader, handler ArchiveHandler,
	instruction jailfile.Instruction, mode jailfile.Mode, profile jailfile.Profile) (string, error) {
	if instruction.Kind != "COPY" && instruction.Kind != "ADD" {
		return "", nil
	}
	if instruction.Skipped {
		return "", nil
	}
	if len(instruction.Args) < 2 {
		return "", fmt.Errorf("%s requires at least one source and a destination", instruction.Kind)
	}
	sources := instruction.Args[:len(instruction.Args)-1]
	combined := make([]ContextEntry, 0)
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		entries, err := reader.Resolve([]string{source}, instruction.Modifiers.Exclude)
		if err != nil {
			return "", err
		}
		if len(entries) == 0 {
			continue
		}
		normalized, err := normalizeContextSource(source, mode)
		if err != nil {
			return "", err
		}
		rootEntry, ok := findContextEntry(entries, normalized)
		if !ok {
			return "", fmt.Errorf("source %q did not resolve to a context entry", source)
		}
		if instruction.Kind == "ADD" && rootEntry.Type == EntryFile {
			kind, err := detectContextArchive(reader, rootEntry, handler)
			if err != nil {
				return "", err
			}
			if kind != ArchiveNone {
				if kind == ArchiveXZ || kind == ArchiveZstd {
					return "", fmt.Errorf("ADD %s archives are deferred to Phase 6", kind)
				}
				bounds := resolveBounds(ArchiveBounds{}, profile)
				raw, err := readBoundedContextFile(reader, rootEntry, bounds.MaxArchiveBytes)
				if err != nil {
					return "", err
				}
				extractOptions := ExtractOptions{
					Mode: mode, Profile: profile, Chmod: instruction.Modifiers.Chmod,
				}
				if err := handler.Validate(bytes.NewReader(raw), extractOptions); err != nil {
					return "", err
				}
				combined = append(combined, ContextEntry{
					Path: rootEntry.Path, Type: EntryFile, Mode: rootEntry.Mode,
					Size: int64(len(raw)), Digest: RawDigest(raw),
				})
				continue
			}
		}
		combined = append(combined, entries...)
	}
	return ContentDigest(combined), nil
}

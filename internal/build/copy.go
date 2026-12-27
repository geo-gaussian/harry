package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/jailfile"
)

type metadataTask struct {
	path      string
	mode      uint32
	owner     Ownership
	isSymlink bool
	isDir     bool
}

// ApplyCopy copies validated context entries into the image destination root.
func ApplyCopy(
	ctx context.Context,
	reader ContextReader,
	instruction jailfile.Instruction,
	options ApplyOptions,
) (ApplyResult, error) {
	if err := ctx.Err(); err != nil {
		return ApplyResult{}, err
	}
	if instruction.Kind != "COPY" {
		return ApplyResult{}, fmt.Errorf("ApplyCopy requires a COPY instruction, got %q", instruction.Kind)
	}
	return applyContext(ctx, reader, instruction, options, false)
}

// ApplyAdd copies local context entries and extracts content-detected local
// tar, gzip-tar or bzip2-tar archives into the image destination root.
func ApplyAdd(
	ctx context.Context,
	reader ContextReader,
	instruction jailfile.Instruction,
	options ApplyOptions,
) (ApplyResult, error) {
	if err := ctx.Err(); err != nil {
		return ApplyResult{}, err
	}
	if instruction.Kind != "ADD" {
		return ApplyResult{}, fmt.Errorf("ApplyAdd requires an ADD instruction, got %q", instruction.Kind)
	}
	return applyContext(ctx, reader, instruction, options, true)
}

func applyContext(ctx context.Context, reader ContextReader, instruction jailfile.Instruction,
	options ApplyOptions, allowArchives bool) (ApplyResult, error) {
	if len(instruction.Args) < 2 {
		return ApplyResult{}, fmt.Errorf("%s requires at least one source and a destination", instruction.Kind)
	}
	if instruction.Modifiers.Chmod != "" {
		if err := jailfile.ValidateChmod(instruction.Modifiers.Chmod); err != nil {
			return ApplyResult{}, fmt.Errorf("invalid --chmod: %w", err)
		}
	}
	for _, pattern := range instruction.Modifiers.Exclude {
		if _, err := filepath.Match(pattern, ""); err != nil {
			return ApplyResult{}, fmt.Errorf("invalid --exclude pattern %q: %w", pattern, err)
		}
	}
	explicitOwner, err := resolveOwnership(instruction.Modifiers.Chown, options.Passwd, options.Group)
	if err != nil {
		return ApplyResult{}, err
	}
	owner := Ownership{UID: 0, GID: 0}
	if explicitOwner != nil {
		owner = *explicitOwner
	}
	profile := effectiveProfile(options.Mode, options.Profile)
	ops := effectiveFileOps(options.ops)
	if options.DestinationRoot == "" {
		return ApplyResult{}, fmt.Errorf("image destination root is empty")
	}
	root, err := absolutePath(options.DestinationRoot)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("resolving image root: %w", err)
	}
	if err := ensureExistingDirectory(ops, root); err != nil {
		return ApplyResult{}, err
	}
	sources := instruction.Args[:len(instruction.Args)-1]
	destImage := instruction.Args[len(instruction.Args)-1]
	destPath, err := resolveDestination(root, destImage)
	if err != nil {
		return ApplyResult{}, err
	}
	destIsDir := len(sources) > 1
	if info, statErr := ops.lstat(destPath); statErr == nil && info.IsDir() {
		destIsDir = true
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return ApplyResult{}, fmt.Errorf("checking destination %s: %w", destPath, statErr)
	}
	handler := options.Handler
	if handler == nil {
		handler = NewArchiveHandler()
	}
	created := make([]string, 0)
	warnings := make([]string, 0)
	digestEntries := make([]ContextEntry, 0)
	success := false
	defer func() {
		if !success {
			cleanupCreatedPaths(ops, created)
		}
	}()

	for _, source := range sources {
		entries, err := reader.Resolve([]string{source}, instruction.Modifiers.Exclude)
		if err != nil {
			return ApplyResult{}, err
		}
		if len(entries) == 0 {
			continue
		}
		normalized, err := normalizeContextSource(source, options.Mode)
		if err != nil {
			return ApplyResult{}, err
		}
		rootEntry, ok := findContextEntry(entries, normalized)
		if !ok {
			return ApplyResult{}, fmt.Errorf("source %q did not resolve to a context entry", source)
		}
		if allowArchives && rootEntry.Type == EntryFile {
			kind, err := detectContextArchive(reader, rootEntry, handler)
			if err != nil {
				return ApplyResult{}, err
			}
			if kind != ArchiveNone {
				if kind == ArchiveXZ || kind == ArchiveZstd {
					return ApplyResult{}, fmt.Errorf("ADD %s archives are deferred to Phase 6", kind)
				}
				if err := ensureDestinationDirectory(ops, root, destPath, &created); err != nil {
					return ApplyResult{}, err
				}
				raw, err := readBoundedContextFile(reader, rootEntry, resolveBounds(options.Bounds, profile).MaxArchiveBytes)
				if err != nil {
					return ApplyResult{}, err
				}
				extractOptions := ExtractOptions{
					Mode:      options.Mode,
					Profile:   profile,
					Ownership: explicitOwner,
					Chmod:     instruction.Modifiers.Chmod,
					Bounds:    options.Bounds,
					Warnings:  &warnings,
					ops:       ops,
				}
				if err := handler.Validate(bytes.NewReader(raw), extractOptions); err != nil {
					return ApplyResult{}, err
				}
				if err := handler.Extract(ctx, bytes.NewReader(raw), destPath, extractOptions); err != nil {
					return ApplyResult{}, err
				}
				digestEntries = append(digestEntries, ContextEntry{
					Path: rootEntry.Path, Type: EntryFile, Mode: rootEntry.Mode,
					Size: int64(len(raw)), Digest: RawDigest(raw),
				})
				destIsDir = true
				continue
			}
		}
		digestEntries = append(digestEntries, entries...)
		if rootEntry.Type == EntryDir {
			if err := ensureDestinationDirectory(ops, root, destPath, &created); err != nil {
				return ApplyResult{}, err
			}
			destIsDir = true
			if err := applyContextTree(ops, reader, entries, normalized, destPath, root,
				owner, instruction.Modifiers.Chmod, profile, &warnings, &created); err != nil {
				return ApplyResult{}, err
			}
			continue
		}
		target := destPath
		if len(sources) > 1 || destIsDir {
			if err := ensureDestinationDirectory(ops, root, destPath, &created); err != nil {
				return ApplyResult{}, err
			}
			target = filepath.Join(destPath, path.Base(normalized))
		}
		if err := applySingleEntry(ops, reader, rootEntry, target, root, owner,
			instruction.Modifiers.Chmod, profile, &warnings, &created); err != nil {
			return ApplyResult{}, err
		}
	}
	success = true
	if options.Warnings != nil {
		*options.Warnings = append(*options.Warnings, warnings...)
	}
	return ApplyResult{Digest: ContentDigest(digestEntries), Warnings: warnings}, nil
}

func applyContextTree(ops *fileOps, reader ContextReader, entries []ContextEntry, sourcePrefix, destDir, root string,
	owner Ownership, chmod string, profile jailfile.Profile, warnings *[]string, created *[]string) error {
	tasks := make([]metadataTask, 0)
	for _, entry := range entries {
		relative := entry.Path
		if sourcePrefix != "." {
			relative = strings.TrimPrefix(entry.Path, sourcePrefix)
			relative = strings.TrimPrefix(relative, "/")
		}
		if relative == "" || relative == "." {
			if entry.Type == EntryDir {
				tasks = append(tasks, metadataTask{path: destDir, mode: entry.Mode, owner: owner, isDir: true})
				continue
			}
			return fmt.Errorf("source %q has an invalid root entry", entry.Path)
		}
		target := filepath.Join(destDir, filepath.FromSlash(relative))
		check, err := filepath.Rel(destDir, target)
		if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
			return fmt.Errorf("destination path %q escapes %s", target, destDir)
		}
		if entry.Type == EntryDir {
			if err := ensureDestinationDirectory(ops, root, target, created); err != nil {
				return err
			}
			tasks = append(tasks, metadataTask{path: target, mode: entry.Mode, owner: owner, isDir: true})
			continue
		}
		if err := applySingleEntry(ops, reader, entry, target, root, owner, chmod, profile, warnings, created); err != nil {
			return err
		}
	}
	for index := len(tasks) - 1; index >= 0; index-- {
		task := tasks[index]
		if err := applyFileMetadata(ops, task.path, task.isSymlink, task.isDir, task.mode,
			owner, chmod, profile, warnings); err != nil {
			return err
		}
	}
	return nil
}

func applySingleEntry(ops *fileOps, reader ContextReader, entry ContextEntry, target, root string,
	owner Ownership, chmod string, profile jailfile.Profile, warnings *[]string, created *[]string) error {
	switch entry.Type {
	case EntryFile:
		source, err := reader.Open(entry)
		if err != nil {
			return err
		}
		writeErr := writeDestinationFile(ops, root, target, source, created)
		closeErr := source.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return fmt.Errorf("closing context file %q: %w", entry.Path, closeErr)
		}
		return applyFileMetadata(ops, target, false, false, entry.Mode, owner, chmod, profile, warnings)
	case EntrySymlink:
		if err := createDestinationSymlink(ops, root, target, entry.LinkTarget, created); err != nil {
			return err
		}
		return applyFileMetadata(ops, target, true, false, entry.Mode, owner, chmod, profile, warnings)
	default:
		return fmt.Errorf("unsupported context entry type %q", entry.Type)
	}
}

func findContextEntry(entries []ContextEntry, target string) (ContextEntry, bool) {
	for _, entry := range entries {
		if entry.Path == target {
			return entry, true
		}
	}
	return ContextEntry{}, false
}

func detectContextArchive(reader ContextReader, entry ContextEntry, handler ArchiveHandler) (ArchiveKind, error) {
	source, err := reader.Open(entry)
	if err != nil {
		return ArchiveNone, err
	}
	defer func() { _ = source.Close() }()
	kind, err := handler.Detect(source)
	if err != nil {
		return ArchiveNone, fmt.Errorf("detecting archive %q: %w", entry.Path, err)
	}
	return kind, nil
}

func readBoundedContextFile(reader ContextReader, entry ContextEntry, limit int64) ([]byte, error) {
	source, err := reader.Open(entry)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(source, limit+1))
	closeErr := source.Close()
	if readErr != nil {
		return nil, fmt.Errorf("reading archive %q: %w", entry.Path, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("closing archive %q: %w", entry.Path, closeErr)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("archive %q exceeds the maximum compressed size of %d bytes", entry.Path, limit)
	}
	return data, nil
}

package build

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

// DirectoryReader resolves validated entries from one local build context.
type DirectoryReader struct {
	root string
	mode jailfile.Mode
	ops  *fileOps
}

// NewContextReader returns a reader rooted at a local build context directory.
func NewContextReader(root string, mode jailfile.Mode) (*DirectoryReader, error) {
	if root == "" {
		return nil, fmt.Errorf("build context directory is empty")
	}
	if mode != jailfile.ModeDocker && mode != jailfile.ModeBSD {
		return nil, fmt.Errorf("unknown build mode %q", mode)
	}
	absolute, err := absolutePath(root)
	if err != nil {
		return nil, fmt.Errorf("resolving build context %q: %w", root, err)
	}
	return &DirectoryReader{root: absolute, mode: mode, ops: defaultFileOps()}, nil
}

// Resolve validates sources and exclusions, rejects escaping links and special
// files, and returns deterministic sorted entries with content digests.
func (r *DirectoryReader) Resolve(sources, excludes []string) ([]ContextEntry, error) {
	if len(sources) == 0 {
		return nil, fmt.Errorf("at least one source is required")
	}
	for _, pattern := range excludes {
		if _, err := filepath.Match(pattern, ""); err != nil {
			return nil, fmt.Errorf("invalid --exclude pattern %q: %w", pattern, err)
		}
	}
	ops := r.ops
	if ops == nil {
		ops = defaultFileOps()
	}
	entries := make(map[string]ContextEntry)
	for _, raw := range sources {
		normalized, err := normalizeContextSource(raw, r.mode)
		if err != nil {
			return nil, err
		}
		if isExcluded(normalized, excludes) {
			continue
		}
		absolute := filepath.Join(r.root, filepath.FromSlash(normalized))
		if err := r.collect(ops, absolute, normalized, excludes, entries); err != nil {
			return nil, err
		}
	}
	paths := make([]string, 0, len(entries))
	for entryPath := range entries {
		paths = append(paths, entryPath)
	}
	sort.Strings(paths)
	resolved := make([]ContextEntry, 0, len(paths))
	for _, entryPath := range paths {
		resolved = append(resolved, entries[entryPath])
	}
	return resolved, nil
}

// Open opens one selected regular file entry.
func (r *DirectoryReader) Open(entry ContextEntry) (io.ReadCloser, error) {
	if entry.Type != EntryFile {
		return nil, fmt.Errorf("context entry %q is not a regular file", entry.Path)
	}
	if entry.Path == "" || path.IsAbs(entry.Path) || strings.Contains(entry.Path, "..") {
		return nil, fmt.Errorf("context entry %q has an unsafe path", entry.Path)
	}
	ops := r.ops
	if ops == nil {
		ops = defaultFileOps()
	}
	return ops.open(filepath.Join(r.root, filepath.FromSlash(entry.Path)))
}

func (r *DirectoryReader) collect(ops *fileOps, absolute, relative string, excludes []string, entries map[string]ContextEntry) error {
	if isExcluded(relative, excludes) {
		return nil
	}
	info, err := ops.lstat(absolute)
	if err != nil {
		return fmt.Errorf("reading context path %q: %w", relative, err)
	}
	mode := unixMode(info.Mode())
	switch {
	case info.Mode().IsRegular():
		digest, size, err := hashContextFile(ops, absolute)
		if err != nil {
			return fmt.Errorf("reading context path %q: %w", relative, err)
		}
		entries[relative] = ContextEntry{
			Path: relative, Type: EntryFile, Mode: mode, Size: size, Digest: digest,
		}
	case info.Mode().IsDir():
		entries[relative] = ContextEntry{Path: relative, Type: EntryDir, Mode: mode}
		children, err := ops.readDir(absolute)
		if err != nil {
			return fmt.Errorf("reading context directory %q: %w", relative, err)
		}
		names := make([]string, 0, len(children))
		for _, child := range children {
			names = append(names, child.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			childPath := path.Join(relative, name)
			childAbs := filepath.Join(absolute, name)
			if err := r.collect(ops, childAbs, childPath, excludes, entries); err != nil {
				return err
			}
		}
	case info.Mode()&os.ModeSymlink != 0:
		target, err := ops.readLink(absolute)
		if err != nil {
			return fmt.Errorf("reading context symlink %q: %w", relative, err)
		}
		if err := validateContextLink(absolute, target, r.root); err != nil {
			return fmt.Errorf("context symlink %q: %w", relative, err)
		}
		entries[relative] = ContextEntry{
			Path: relative, Type: EntrySymlink, Mode: mode, LinkTarget: filepath.ToSlash(target),
		}
	default:
		return fmt.Errorf("context path %q is a special file", relative)
	}
	return nil
}

func hashContextFile(ops *fileOps, absolute string) (string, int64, error) {
	file, err := ops.open(absolute)
	if err != nil {
		return "", 0, err
	}
	digest := sha256.New()
	size, copyErr := io.Copy(digest, file)
	closeErr := file.Close()
	if copyErr != nil {
		return "", 0, copyErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil)), size, nil
}

func validateContextLink(absolute, target, root string) error {
	if target == "" {
		return fmt.Errorf("link target is empty")
	}
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return fmt.Errorf("link target %q is absolute", target)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(absolute), filepath.FromSlash(target)))
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("link target %q escapes the build context", target)
	}
	return nil
}

func normalizeContextSource(source string, mode jailfile.Mode) (string, error) {
	if source == "" {
		return "", fmt.Errorf("context source path is empty")
	}
	if strings.ContainsRune(source, 0) {
		return "", fmt.Errorf("context source path contains a NUL byte")
	}
	if mode == jailfile.ModeBSD {
		if strings.HasPrefix(source, "/") {
			return "", fmt.Errorf("context source %q must be relative in BSD mode", source)
		}
		for _, part := range strings.Split(source, "/") {
			if part == ".." {
				return "", fmt.Errorf("context source %q may not contain .. in BSD mode", source)
			}
		}
		return path.Clean(source), nil
	}
	trimmed := strings.TrimLeft(source, "/")
	cleaned := path.Clean(trimmed)
	for cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		if cleaned == ".." {
			cleaned = "."
			break
		}
		cleaned = strings.TrimPrefix(cleaned, "../")
	}
	return cleaned, nil
}

func unixMode(mode os.FileMode) uint32 {
	value := uint32(mode.Perm())
	if mode&os.ModeSetuid != 0 {
		value |= 0o4000
	}
	if mode&os.ModeSetgid != 0 {
		value |= 0o2000
	}
	if mode&os.ModeSticky != 0 {
		value |= 0o1000
	}
	return value
}

func isExcluded(relative string, patterns []string) bool {
	relative = path.Clean(relative)
	base := path.Base(relative)
	for _, pattern := range patterns {
		candidates := []string{pattern}
		if strings.HasSuffix(pattern, "/") {
			candidates = append(candidates, strings.TrimSuffix(pattern, "/"))
		}
		for _, candidate := range candidates {
			if matched, _ := filepath.Match(candidate, relative); matched {
				return true
			}
			if !strings.Contains(candidate, "/") {
				if matched, _ := filepath.Match(candidate, base); matched {
					return true
				}
			}
		}
	}
	return false
}

package lifecycle

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type copyTreeEntry struct {
	rel        string
	source     string
	info       os.FileInfo
	linkTarget string
}

func collectCopyTree(ops *copyOps, sourceAbs, root string, jailRoot, follow bool) ([]copyTreeEntry, error) {
	entries := make([]copyTreeEntry, 0)
	seenLinks := make(map[string]bool)
	seenDirs := make(map[string]bool)
	var walk func(string, string) error
	walk = func(current, rel string) error {
		info, err := ops.lstat(current)
		if err != nil {
			return fmt.Errorf("reading copy source %s: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := ops.readLink(current)
			if err != nil {
				return fmt.Errorf("reading copy symlink %s: %w", current, err)
			}
			if follow {
				if seenLinks[current] {
					return fmt.Errorf("copy symlink cycle at %s", current)
				}
				seenLinks[current] = true
				resolved, err := resolveCopyLink(current, target, root, jailRoot)
				if err != nil {
					return err
				}
				return walk(resolved, rel)
			}
			if err := validatePreservedLink(rel, target); err != nil {
				return fmt.Errorf("copy symlink %s: %w", current, err)
			}
			entries = append(entries, copyTreeEntry{rel: rel, source: current, info: info, linkTarget: target})
			return nil
		}
		switch {
		case info.Mode().IsRegular():
			entries = append(entries, copyTreeEntry{rel: rel, source: current, info: info})
		case info.IsDir():
			if seenDirs[current] {
				return fmt.Errorf("copy directory cycle at %s", current)
			}
			seenDirs[current] = true
			entries = append(entries, copyTreeEntry{rel: rel, source: current, info: info})
			children, err := ops.readDir(current)
			if err != nil {
				return fmt.Errorf("reading copy directory %s: %w", current, err)
			}
			sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
			for _, child := range children {
				childRel := child.Name()
				if rel != "." {
					childRel = rel + "/" + child.Name()
				}
				if err := walk(filepath.Join(current, child.Name()), childRel); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("copy source %s is a special file", current)
		}
		return nil
	}
	if err := walk(sourceAbs, "."); err != nil {
		return nil, err
	}
	return entries, nil
}

func resolveCopyLink(linkPath, target, root string, jailRoot bool) (string, error) {
	if target == "" || copyHasControl(target) {
		return "", fmt.Errorf("%w: empty or unsafe symlink target", ErrInvalidOptions)
	}
	var resolved string
	if strings.HasPrefix(target, "/") {
		if jailRoot {
			resolved = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(path.Clean(target), "/")))
		} else {
			resolved = filepath.FromSlash(path.Clean(target))
		}
	} else {
		resolved = filepath.Join(filepath.Dir(linkPath), filepath.FromSlash(target))
	}
	resolved = filepath.Clean(resolved)
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: symlink target %q escapes the selected root", ErrInvalidOptions, target)
	}
	return resolved, nil
}

func validatePreservedLink(rel, target string) error {
	if target == "" || copyHasControl(target) || strings.HasPrefix(target, "/") {
		return fmt.Errorf("%w: absolute or unsafe symlink target %q", ErrInvalidOptions, target)
	}
	resolved := path.Clean(path.Join(path.Dir(rel), target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("%w: symlink target %q escapes the copy root", ErrInvalidOptions, target)
	}
	return nil
}

func copyMode(info os.FileInfo) os.FileMode {
	return info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
}

func writeCopyTree(
	ops *copyOps, entries []copyTreeEntry, sourceAbs, destAbs, jailRoot string, jailDest, archive bool,
) error {
	destInfo, err := ops.lstat(destAbs)
	destExists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking copy destination %s: %w", destAbs, err)
	}
	sourceIsDir := entries[0].info.IsDir()
	target := destAbs
	if destExists && destInfo.IsDir() {
		target = filepath.Join(destAbs, filepath.Base(sourceAbs))
	} else if destExists && sourceIsDir {
		return fmt.Errorf("destination %s is not a directory", destAbs)
	}
	created := make([]string, 0)
	dirs := make([]copyTreeEntry, 0)
	success := false
	defer func() {
		if !success {
			for i := len(created) - 1; i >= 0; i-- {
				_ = ops.removeAll(created[i])
			}
		}
	}()
	for _, entry := range entries {
		destPath := target
		if entry.rel != "." {
			destPath = filepath.Join(target, filepath.FromSlash(entry.rel))
		}
		parent := filepath.Dir(destPath)
		if jailDest {
			if err := ensureJailCopyParent(ops, jailRoot, parent, &created); err != nil {
				return err
			}
		} else if err := ops.mkdirAll(parent, 0o755); err != nil {
			return fmt.Errorf("creating copy directory %s: %w", parent, err)
		}
		switch {
		case entry.info.IsDir():
			if err := ensureCopyDir(ops, destPath, &created); err != nil {
				return err
			}
			dirs = append(dirs, copyTreeEntry{rel: destPath, info: entry.info, source: entry.source})
		case entry.linkTarget != "":
			if err := replaceCopyTarget(ops, destPath); err != nil {
				return err
			}
			if err := ops.symlink(entry.linkTarget, destPath); err != nil {
				return fmt.Errorf("creating copy symlink %s: %w", destPath, err)
			}
			created = append(created, destPath)
			if err := applyCopyOwner(ops, destPath, entry.info, true, archive); err != nil {
				return err
			}
		default:
			if err := replaceCopyTarget(ops, destPath); err != nil {
				return err
			}
			if err := copyRegularFile(ops, entry, destPath, &created, archive); err != nil {
				return err
			}
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		dir := dirs[i]
		if err := ops.chmod(dir.rel, copyMode(dir.info)); err != nil {
			return fmt.Errorf("setting mode on copy directory %s: %w", dir.rel, err)
		}
		if err := applyCopyOwner(ops, dir.rel, dir.info, false, archive); err != nil {
			return err
		}
	}
	success = true
	return nil
}

func ensureJailCopyParent(ops *copyOps, root, parent string, created *[]string) error {
	rel, err := filepath.Rel(root, parent)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: destination path %s escapes the jail root", ErrInvalidOptions, parent)
	}
	if rel == "." {
		return nil
	}
	current := root
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		current = filepath.Join(current, part)
		info, err := ops.lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := ops.mkdirAll(current, 0o755); err != nil {
				return fmt.Errorf("creating copy directory %s: %w", current, err)
			}
			*created = append(*created, current)
			continue
		}
		if err != nil {
			return fmt.Errorf("checking copy directory %s: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("destination parent %s is not a safe directory", current)
		}
	}
	return nil
}

func ensureCopyDir(ops *copyOps, path string, created *[]string) error {
	info, err := ops.lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := ops.mkdirAll(path, 0o755); err != nil {
			return fmt.Errorf("creating copy directory %s: %w", path, err)
		}
		*created = append(*created, path)
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking copy directory %s: %w", path, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("copy destination %s is not a directory", path)
	}
	return nil
}

func replaceCopyTarget(ops *copyOps, target string) error {
	info, err := ops.lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking copy target %s: %w", target, err)
	}
	if info.IsDir() {
		return fmt.Errorf("copy target %s is a directory", target)
	}
	if err := ops.remove(target); err != nil {
		return fmt.Errorf("replacing copy target %s: %w", target, err)
	}
	return nil
}

func copyRegularFile(ops *copyOps, entry copyTreeEntry, target string, created *[]string, archive bool) error {
	source, err := ops.open(entry.source)
	if err != nil {
		return fmt.Errorf("opening copy source %s: %w", entry.source, err)
	}
	writer, err := ops.create(target, 0o600)
	if err != nil {
		_ = source.Close()
		return fmt.Errorf("creating copy file %s: %w", target, err)
	}
	*created = append(*created, target)
	_, copyErr := io.Copy(writer, source)
	closeWriterErr := writer.Close()
	closeSourceErr := source.Close()
	if copyErr != nil {
		return fmt.Errorf("copying to %s: %w", target, copyErr)
	}
	if closeWriterErr != nil {
		return fmt.Errorf("closing copy file %s: %w", target, closeWriterErr)
	}
	if closeSourceErr != nil {
		return fmt.Errorf("closing copy source %s: %w", entry.source, closeSourceErr)
	}
	if err := ops.chmod(target, copyMode(entry.info)); err != nil {
		return fmt.Errorf("setting mode on copy file %s: %w", target, err)
	}
	return applyCopyOwner(ops, target, entry.info, false, archive)
}

func applyCopyOwner(ops *copyOps, path string, info os.FileInfo, link, archive bool) error {
	if !archive {
		return nil
	}
	uid, gid, ok := copyOwner(info)
	if !ok {
		return nil
	}
	var err error
	if link {
		err = ops.lchown(path, uid, gid)
	} else {
		err = ops.chown(path, uid, gid)
	}
	if err != nil {
		return fmt.Errorf("setting owner on copy path %s: %w", path, err)
	}
	return nil
}

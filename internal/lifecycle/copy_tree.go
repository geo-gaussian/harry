package lifecycle

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type copyTreeEntry struct {
	rel        string
	source     string
	info       os.FileInfo
	linkTarget string
}

func collectCopyTree(ops *copyOps, sourceAbs, root string, jailRoot, follow bool) ([]copyTreeEntry, error) {
	info, err := ops.lstat(sourceAbs)
	if err != nil {
		return nil, fmt.Errorf("reading copy source %s: %w", sourceAbs, err)
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return nil, fmt.Errorf("%w: symlink copy is not supported yet", ErrInvalidOptions)
	case info.Mode().IsRegular():
		return []copyTreeEntry{{rel: ".", source: sourceAbs, info: info}}, nil
	case info.IsDir():
		return nil, fmt.Errorf("%w: directory copy is not supported yet", ErrInvalidOptions)
	default:
		return nil, fmt.Errorf("%w: copy source %s is a special file", ErrInvalidOptions, sourceAbs)
	}
}

func copyMode(info os.FileInfo) os.FileMode {
	return info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
}

func writeCopyTree(ops *copyOps, entries []copyTreeEntry, sourceAbs, destAbs, jailRoot string, jailDest, archive bool) error {
	destInfo, err := ops.lstat(destAbs)
	destExists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking copy destination %s: %w", destAbs, err)
	}
	target := destAbs
	if destExists && destInfo.IsDir() {
		target = filepath.Join(destAbs, filepath.Base(sourceAbs))
	}
	created := make([]string, 0)
	success := false
	defer func() {
		if !success {
			for i := len(created) - 1; i >= 0; i-- {
				_ = ops.removeAll(created[i])
			}
		}
	}()
	parent := filepath.Dir(target)
	if jailDest {
		if err := ensureJailCopyParent(ops, jailRoot, parent, &created); err != nil {
			return err
		}
	} else if err := ops.mkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("creating copy directory %s: %w", parent, err)
	}
	if err := replaceCopyTarget(ops, target); err != nil {
		return err
	}
	if err := copyRegularFile(ops, entries[0], target, &created, archive); err != nil {
		return err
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
	return nil
}

package build

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func resolveDestination(root, imagePath string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("image destination root is empty")
	}
	if imagePath == "" || !strings.HasPrefix(imagePath, "/") || strings.ContainsRune(imagePath, 0) {
		return "", fmt.Errorf("destination path %q must be absolute", imagePath)
	}
	cleanImage := filepath.ToSlash(filepath.Clean(imagePath))
	absoluteRoot, err := absolutePath(root)
	if err != nil {
		return "", fmt.Errorf("resolving image root %q: %w", root, err)
	}
	relative := strings.TrimPrefix(cleanImage, "/")
	return filepath.Join(absoluteRoot, filepath.FromSlash(relative)), nil
}

func ensureParentDirectories(ops *fileOps, root, parent string, created *[]string) error {
	relative, err := filepath.Rel(root, parent)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("destination path %q escapes the image root", parent)
	}
	if relative == "." {
		return ensureExistingDirectory(ops, root)
	}
	current := root
	for _, component := range strings.Split(filepath.ToSlash(relative), "/") {
		current = filepath.Join(current, component)
		info, err := ops.lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := ops.mkdirAll(current, 0o755); err != nil {
				return fmt.Errorf("creating destination directory %s: %w", current, err)
			}
			*created = append(*created, current)
			continue
		}
		if err != nil {
			return fmt.Errorf("checking destination directory %s: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("destination path %s contains a symbolic link", current)
		}
		if !info.IsDir() {
			return fmt.Errorf("destination path %s is not a directory", current)
		}
	}
	return nil
}

func ensureExistingDirectory(ops *fileOps, path string) error {
	info, err := ops.lstat(path)
	if err != nil {
		return fmt.Errorf("checking destination directory %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("destination path %s is a symbolic link", path)
	}
	if !info.IsDir() {
		return fmt.Errorf("destination path %s is not a directory", path)
	}
	return nil
}

func ensureDestinationDirectory(ops *fileOps, root, target string, created *[]string) error {
	if err := ensureParentDirectories(ops, root, filepath.Dir(target), created); err != nil {
		return err
	}
	info, err := ops.lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		if err := ops.mkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("creating destination directory %s: %w", target, err)
		}
		*created = append(*created, target)
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking destination directory %s: %w", target, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("destination path %s is a symbolic link", target)
	}
	if info.IsDir() {
		return nil
	}
	if err := ops.remove(target); err != nil {
		return fmt.Errorf("replacing destination path %s: %w", target, err)
	}
	if err := ops.mkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("creating destination directory %s: %w", target, err)
	}
	*created = append(*created, target)
	return nil
}

func prepareDestinationFile(ops *fileOps, root, target string, created *[]string) error {
	if err := ensureParentDirectories(ops, root, filepath.Dir(target), created); err != nil {
		return err
	}
	info, err := ops.lstat(target)
	if err == nil {
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			return fmt.Errorf("destination path %s is a directory", target)
		}
		if err := ops.remove(target); err != nil {
			return fmt.Errorf("replacing destination path %s: %w", target, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking destination path %s: %w", target, err)
	}
	*created = append(*created, target)
	return nil
}

func writeDestinationFile(ops *fileOps, root, target string, reader io.Reader, created *[]string) error {
	if err := prepareDestinationFile(ops, root, target, created); err != nil {
		return err
	}
	writer, err := ops.create(target, 0o600)
	if err != nil {
		return fmt.Errorf("creating destination file %s: %w", target, err)
	}
	_, copyErr := io.Copy(writer, reader)
	closeErr := writer.Close()
	if copyErr != nil {
		return fmt.Errorf("writing destination file %s: %w", target, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("closing destination file %s: %w", target, closeErr)
	}
	return nil
}

func createDestinationSymlink(ops *fileOps, root, target, linkTarget string, created *[]string) error {
	if linkTarget == "" {
		return fmt.Errorf("symbolic link target for %s is empty", target)
	}
	if err := ensureParentDirectories(ops, root, filepath.Dir(target), created); err != nil {
		return err
	}
	info, err := ops.lstat(target)
	if err == nil {
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			return fmt.Errorf("destination path %s is a directory", target)
		}
		if err := ops.remove(target); err != nil {
			return fmt.Errorf("replacing destination path %s: %w", target, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking destination path %s: %w", target, err)
	}
	if err := ops.symlink(linkTarget, target); err != nil {
		return fmt.Errorf("creating destination symlink %s: %w", target, err)
	}
	*created = append(*created, target)
	return nil
}

func cleanupCreatedPaths(ops *fileOps, created []string) {
	for index := len(created) - 1; index >= 0; index-- {
		_ = ops.removeAll(created[index])
	}
}

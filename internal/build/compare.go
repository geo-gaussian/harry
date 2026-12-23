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
	"sort"
	"strings"
)

const compareBufferSize = 32 * 1024

// compareTreeContents performs one paired comparison without hashing either
// tree and is the exact fallback when ZFS diff paths are unavailable.
func compareTreeContents(ctx context.Context, left, right string) (bool, error) {
	return compareTreeContentsWithOps(ctx, left, right, defaultFileOps())
}
func compareTreeContentsWithOps(ctx context.Context, left, right string, ops *fileOps) (bool, error) {
	if err := checkCompareRoots(ctx, left, right, ops); err != nil {
		return false, err
	}
	return compareDirectory(ctx, left, right, ".", ops)
}

// compareTreePaths compares only changed paths between each clone and its
// shared parent snapshot; unchanged paths are identical by ZFS clone semantics.
func compareTreePaths(ctx context.Context, left, right string, paths []string, ops *fileOps) (bool, error) {
	if err := checkCompareRoots(ctx, left, right, ops); err != nil {
		return false, err
	}
	cleaned := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		relative, err := cleanComparePath(raw)
		if err != nil {
			return false, err
		}
		if relative == "" || seen[relative] {
			continue
		}
		seen[relative] = true
		cleaned = append(cleaned, relative)
	}
	sort.Strings(cleaned)
	for _, relative := range cleaned {
		equal, err := compareEntry(ctx, left, right, relative, ops, true, false)
		if err != nil || !equal {
			return equal, err
		}
	}
	return true, nil
}
func checkCompareRoots(ctx context.Context, left, right string, ops *fileOps) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, root := range []struct {
		side string
		path string
	}{{"left", left}, {"right", right}} {
		info, err := ops.lstat(root.path)
		if err != nil {
			return fmt.Errorf("reading %s root %s: %w", root.side, root.path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("%s root %s is not a directory", root.side, root.path)
		}
	}
	return nil
}
func mergeChangedPaths(leftRoot, rightRoot string, left, right []string) ([]string, error) {
	paths := make([]string, 0, len(left)+len(right))
	roots := []string{leftRoot, rightRoot}
	for index, items := range [][]string{left, right} {
		prefix := strings.TrimRight(filepath.ToSlash(roots[index]), "/")
		for _, raw := range items {
			value := filepath.ToSlash(raw)
			relative := ""
			switch {
			case prefix == "" && (value == "/" || value == ""):
				continue
			case prefix != "" && value == prefix:
				continue
			case prefix == "" && strings.HasPrefix(value, "/"):
				relative = strings.TrimPrefix(value, "/")
			case prefix != "" && strings.HasPrefix(value, prefix+"/"):
				relative = strings.TrimPrefix(value, prefix+"/")
			default:
				return nil, fmt.Errorf("changed path %q is outside mountpoint %q", raw, roots[index])
			}
			paths = append(paths, relative)
		}
	}
	return paths, nil
}
func cleanComparePath(raw string) (string, error) {
	value := strings.TrimPrefix(filepath.ToSlash(raw), "/")
	if value == "" || value == "." {
		return "", nil
	}
	cleaned := path.Clean(value)
	if cleaned == "." {
		return "", nil
	}
	if path.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("changed path %q escapes the tree", raw)
	}
	return cleaned, nil
}
func compareDirectory(ctx context.Context, leftRoot, rightRoot, relative string, ops *fileOps) (bool, error) {
	leftNames, err := compareDirectoryNames(ctx, leftRoot, relative, "left", ops)
	if err != nil {
		return false, err
	}
	rightNames, err := compareDirectoryNames(ctx, rightRoot, relative, "right", ops)
	if err != nil {
		return false, err
	}
	if len(leftNames) != len(rightNames) {
		return false, nil
	}
	for index := range leftNames {
		if leftNames[index] != rightNames[index] {
			return false, nil
		}
		child := leftNames[index]
		if relative != "." {
			child = path.Join(relative, child)
		}
		equal, err := compareEntry(ctx, leftRoot, rightRoot, child, ops, false, true)
		if err != nil || !equal {
			return equal, err
		}
	}
	return true, nil
}
func compareDirectoryNames(ctx context.Context, root, relative, side string, ops *fileOps) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	absolute := filepath.Join(root, filepath.FromSlash(relative))
	children, err := ops.readDir(absolute)
	if err != nil {
		return nil, fmt.Errorf("reading %s directory %s: %w", side, relative, err)
	}
	names := make([]string, 0, len(children))
	for _, child := range children {
		names = append(names, child.Name())
	}
	sort.Strings(names)
	return names, nil
}
func compareEntry(ctx context.Context, leftRoot, rightRoot, relative string, ops *fileOps,
	allowMissing, recurse bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	leftAbsolute := filepath.Join(leftRoot, filepath.FromSlash(relative))
	rightAbsolute := filepath.Join(rightRoot, filepath.FromSlash(relative))
	leftInfo, leftErr := ops.lstat(leftAbsolute)
	rightInfo, rightErr := ops.lstat(rightAbsolute)
	if leftErr != nil || rightErr != nil {
		if allowMissing {
			leftMissing := errors.Is(leftErr, os.ErrNotExist)
			rightMissing := errors.Is(rightErr, os.ErrNotExist)
			if (leftErr == nil || leftMissing) && (rightErr == nil || rightMissing) {
				return leftErr != nil && rightErr != nil, nil
			}
			if leftErr != nil && !leftMissing {
				return false, fmt.Errorf("reading left %s: %w", relative, leftErr)
			}
			return false, fmt.Errorf("reading right %s: %w", relative, rightErr)
		}
		if leftErr != nil {
			return false, fmt.Errorf("reading left %s: %w", relative, leftErr)
		}
		return false, fmt.Errorf("reading right %s: %w", relative, rightErr)
	}
	if !sameEntryMetadata(leftInfo, rightInfo, ops) {
		return false, nil
	}
	switch mode := leftInfo.Mode(); {
	case mode.IsRegular():
		return compareFileContents(ctx, leftAbsolute, rightAbsolute, relative, ops)
	case mode.IsDir():
		if !recurse {
			return true, nil
		}
		return compareDirectory(ctx, leftRoot, rightRoot, relative, ops)
	case mode&os.ModeSymlink != 0:
		leftTarget, err := ops.readLink(leftAbsolute)
		if err != nil {
			return false, fmt.Errorf("reading left symlink %s: %w", relative, err)
		}
		rightTarget, err := ops.readLink(rightAbsolute)
		if err != nil {
			return false, fmt.Errorf("reading right symlink %s: %w", relative, err)
		}
		return leftTarget == rightTarget, nil
	default:
		return true, nil
	}
}
func sameEntryMetadata(left, right os.FileInfo, ops *fileOps) bool {
	if unixMode(left.Mode()) != unixMode(right.Mode()) || left.Mode().Type() != right.Mode().Type() {
		return false
	}
	leftUID, leftGID := ops.ownership(left)
	rightUID, rightGID := ops.ownership(right)
	if leftUID != rightUID || leftGID != rightGID {
		return false
	}
	return !left.Mode().IsRegular() || left.Size() == right.Size()
}
func compareFileContents(ctx context.Context, left, right, relative string, ops *fileOps) (bool, error) {
	leftFile, err := ops.open(left)
	if err != nil {
		return false, fmt.Errorf("opening left %s: %w", relative, err)
	}
	rightFile, err := ops.open(right)
	if err != nil {
		_ = leftFile.Close()
		return false, fmt.Errorf("opening right %s: %w", relative, err)
	}
	equal, compareErr := compareReaders(ctx, leftFile, rightFile)
	closeErr := errors.Join(leftFile.Close(), rightFile.Close())
	if compareErr != nil {
		return false, fmt.Errorf("comparing %s: %w", relative, compareErr)
	}
	if closeErr != nil {
		return false, fmt.Errorf("closing %s: %w", relative, closeErr)
	}
	return equal, nil
}
func compareReaders(ctx context.Context, left, right io.Reader) (bool, error) {
	var leftBuffer, rightBuffer [compareBufferSize]byte
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		leftRead, leftErr := io.ReadFull(left, leftBuffer[:])
		rightRead, rightErr := io.ReadFull(right, rightBuffer[:])
		if leftErr != nil && !errors.Is(leftErr, io.EOF) && !errors.Is(leftErr, io.ErrUnexpectedEOF) {
			return false, leftErr
		}
		if rightErr != nil && !errors.Is(rightErr, io.EOF) && !errors.Is(rightErr, io.ErrUnexpectedEOF) {
			return false, rightErr
		}
		if leftRead != rightRead || !bytes.Equal(leftBuffer[:leftRead], rightBuffer[:rightRead]) {
			return false, nil
		}
		if leftErr != nil || rightErr != nil {
			return true, nil
		}
	}
}

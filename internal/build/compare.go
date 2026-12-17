package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

func compareTreeContents(ctx context.Context, left, right string) (bool, error) {
	leftDigest, err := treeDigest(ctx, left, defaultFileOps())
	if err != nil {
		return false, fmt.Errorf("digesting %s: %w", left, err)
	}
	rightDigest, err := treeDigest(ctx, right, defaultFileOps())
	if err != nil {
		return false, fmt.Errorf("digesting %s: %w", right, err)
	}
	return leftDigest == rightDigest, nil
}

func treeDigest(ctx context.Context, root string, ops *fileOps) (string, error) {
	info, err := ops.lstat(root)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", root)
	}
	digest := sha256.New()
	writeField(digest, []byte("harry-potter-tree-v1"))
	if err := walkTree(ctx, root, ".", ops, digest); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil)), nil
}

func walkTree(ctx context.Context, root, relative string, ops *fileOps, digest digestWriter) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	absolute := filepath.Join(root, filepath.FromSlash(relative))
	children, err := ops.readDir(absolute)
	if err != nil {
		return fmt.Errorf("reading directory %s: %w", relative, err)
	}
	names := make([]string, 0, len(children))
	for _, child := range children {
		names = append(names, child.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		childRelative := name
		if relative != "." {
			childRelative = path.Join(relative, name)
		}
		childAbsolute := filepath.Join(absolute, name)
		info, err := ops.lstat(childAbsolute)
		if err != nil {
			return fmt.Errorf("reading %s: %w", childRelative, err)
		}
		writeField(digest, []byte(childRelative))
		writeUint64(digest, uint64(unixMode(info.Mode())))
		switch mode := info.Mode(); {
		case mode.IsRegular():
			content, size, err := hashContextFile(ops, childAbsolute)
			if err != nil {
				return fmt.Errorf("reading %s: %w", childRelative, err)
			}
			writeField(digest, []byte("file"))
			writeUint64(digest, uint64(size))
			writeField(digest, []byte(content))
		case mode.IsDir():
			writeField(digest, []byte("dir"))
			writeUint64(digest, 0)
			writeField(digest, nil)
			if err := walkTree(ctx, root, childRelative, ops, digest); err != nil {
				return err
			}
		case mode&os.ModeSymlink != 0:
			target, err := ops.readLink(childAbsolute)
			if err != nil {
				return fmt.Errorf("reading symlink %s: %w", childRelative, err)
			}
			writeField(digest, []byte("symlink"))
			writeUint64(digest, 0)
			writeField(digest, []byte(target))
		default:
			writeField(digest, []byte("other"))
			writeUint64(digest, 0)
			writeField(digest, []byte(strings.TrimSpace(mode.String())))
		}
	}
	return nil
}

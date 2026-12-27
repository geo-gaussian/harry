package jailimage

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type exportEntry struct {
	rel        string
	abs        string
	info       os.FileInfo
	linkTarget string
	hardlink   bool
}

type exportHardlinkKey struct {
	dev uint64
	ino uint64
}

// Export writes a normalized safe tar stream of a jail's root filesystem.
// It archives a temporary snapshot clone so concurrent writes never produce
// an inconsistent stream, and cleans that clone and snapshot on every path.
func (o *Operations) Export(ctx context.Context, jailID string, w io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w == nil {
		return fmt.Errorf("%w: export writer is nil", ErrInvalidOptions)
	}
	record, err := o.loadJail(ctx, jailID)
	if err != nil {
		return err
	}
	token := strconv.FormatInt(o.now().UTC().UnixNano(), 10)
	snapshotName := "harry-export-" + token
	cloneDataset := record.Dataset + "-export-" + token
	snapshotCreated, cloneCreated, cloneMounted := false, false, false

	cleanup := func() error {
		cleanupCtx := context.WithoutCancel(ctx)
		failures := make([]error, 0)
		if cloneCreated {
			if cloneMounted {
				if err := o.datasets.Unmount(cleanupCtx, cloneDataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
					failures = append(failures, fmt.Errorf("unmounting export clone %s: %w", cloneDataset, err))
				}
			}
			if err := o.datasets.Destroy(cleanupCtx, cloneDataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
				failures = append(failures, fmt.Errorf("destroying export clone %s: %w", cloneDataset, err))
			}
			cloneCreated = false
		}
		if snapshotCreated {
			if err := o.datasets.DestroySnapshot(cleanupCtx, record.Dataset, snapshotName); err != nil &&
				!errors.Is(err, zfs.ErrNotFound) {
				failures = append(failures, fmt.Errorf("destroying export snapshot %s@%s: %w",
					record.Dataset, snapshotName, err))
			}
			snapshotCreated = false
		}
		return errors.Join(failures...)
	}
	finish := func(cause error) error {
		cleanupErr := cleanup()
		if cause == nil && cleanupErr == nil {
			return o.transferEvent(ctx, "image.export", record.ID, state.OutcomeSuccess,
				map[string]any{"jail": record.ID})
		}
		if cause == nil {
			cause, cleanupErr = cleanupErr, nil
		}
		eventErr := o.transferFailureEvent(context.WithoutCancel(ctx), "image.export", record.ID,
			map[string]any{"jail": record.ID})
		return errors.Join(cause, cleanupErr, eventErr)
	}

	if strings.TrimSpace(record.Dataset) == "" {
		return finish(fmt.Errorf("%w: jail %s has no dataset", ErrSourceUnavailable, record.Name))
	}
	exists, err := o.datasets.Exists(ctx, record.Dataset)
	if err != nil {
		return finish(fmt.Errorf("checking jail dataset %s: %w", record.Dataset, err))
	}
	if !exists {
		return finish(fmt.Errorf("%w: jail dataset %s is unavailable", ErrSourceUnavailable, record.Dataset))
	}
	if _, err := o.jailRoot(ctx, record); err != nil {
		return finish(err)
	}
	if err := o.datasets.Snapshot(ctx, record.Dataset, snapshotName); err != nil {
		return finish(fmt.Errorf("snapshotting jail %s for export: %w", record.Name, err))
	}
	snapshotCreated = true
	if err := o.datasets.Clone(ctx, record.Dataset+"@"+snapshotName, cloneDataset); err != nil {
		return finish(fmt.Errorf("cloning snapshot %s@%s for export: %w", record.Dataset, snapshotName, err))
	}
	cloneCreated = true
	mounted, err := o.datasets.GetProperty(ctx, cloneDataset, "mounted")
	if err != nil {
		return finish(fmt.Errorf("checking mount of export clone %s: %w", cloneDataset, err))
	}
	cloneMounted = mounted == "yes"
	if !cloneMounted {
		if err := o.datasets.Mount(ctx, cloneDataset); err != nil {
			return finish(fmt.Errorf("mounting export clone %s: %w", cloneDataset, err))
		}
		cloneMounted = true
		mounted, err = o.datasets.GetProperty(ctx, cloneDataset, "mounted")
		if err != nil {
			return finish(fmt.Errorf("checking mount of export clone %s: %w", cloneDataset, err))
		}
		if mounted != "yes" {
			return finish(fmt.Errorf("%w: export clone %s is not mounted", ErrSourceUnavailable, cloneDataset))
		}
	}
	cloneRoot, err := o.datasets.GetProperty(ctx, cloneDataset, "mountpoint")
	if err != nil {
		return finish(fmt.Errorf("reading mountpoint of export clone %s: %w", cloneDataset, err))
	}
	if !usableMountpoint(cloneRoot) {
		return finish(fmt.Errorf("%w: export clone %s has unusable mountpoint %q",
			ErrSourceUnavailable, cloneDataset, cloneRoot))
	}
	entries, err := o.collectExportEntries(ctx, filepath.Clean(cloneRoot), record.Mounts)
	if err != nil {
		return finish(err)
	}
	if err := o.writeExportArchive(ctx, entries, w); err != nil {
		return finish(err)
	}
	return finish(nil)
}

func (o *Operations) collectExportEntries(
	ctx context.Context,
	root string,
	mounts []jail.Mount,
) ([]exportEntry, error) {
	entries := make([]exportEntry, 0)
	hardlinks := make(map[exportHardlinkKey]string)
	var walk func(string, string) error
	walk = func(directory, relDir string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		children, err := o.readDir(directory)
		if err != nil {
			return fmt.Errorf("reading export directory %s: %w", directory, err)
		}
		sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
		for _, child := range children {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := child.Name()
			rel := name
			if relDir != "" {
				rel = relDir + "/" + name
			}
			jailPath := "/" + rel
			absolute := filepath.Join(directory, name)
			if excludedJailPath(jailPath, mounts) {
				if info, err := o.lstat(absolute); err == nil && info.IsDir() {
					entries = append(entries, exportEntry{rel: rel, abs: absolute, info: info})
				}
				continue
			}
			info, err := o.lstat(absolute)
			if err != nil {
				return fmt.Errorf("reading export path %s: %w", jailPath, err)
			}
			entry := exportEntry{rel: rel, abs: absolute, info: info}
			switch {
			case info.IsDir():
				entries = append(entries, entry)
				if err := walk(absolute, rel); err != nil {
					return err
				}
			case info.Mode().IsRegular():
				if dev, ino, links, ok := exportInode(info); ok && links > 1 {
					key := exportHardlinkKey{dev: dev, ino: ino}
					if first, exists := hardlinks[key]; exists {
						entry.hardlink = true
						entry.linkTarget = first
					} else {
						hardlinks[key] = rel
					}
				}
				entries = append(entries, entry)
			case info.Mode()&os.ModeSymlink != 0:
				target, err := o.readLink(absolute)
				if err != nil {
					return fmt.Errorf("reading export symlink %s: %w", jailPath, err)
				}
				normalized, err := normalizeExportLink(rel, target)
				if err != nil {
					return fmt.Errorf("%w: export symlink %s: %v", ErrInvalidOptions, jailPath, err)
				}
				entry.linkTarget = normalized
				entries = append(entries, entry)
			default:
				return fmt.Errorf("%w: export path %s is a special file", ErrInvalidOptions, jailPath)
			}
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return nil, err
	}
	return entries, nil
}

func normalizeExportLink(linkRel, target string) (string, error) {
	if target == "" || containsControl(target) {
		return "", errors.New("target is empty or contains control characters")
	}
	targetRel := ""
	if strings.HasPrefix(target, "/") {
		targetRel = strings.TrimPrefix(path.Clean(target), "/")
	} else {
		resolved := path.Clean(path.Join(path.Dir(linkRel), target))
		if resolved == ".." || strings.HasPrefix(resolved, "../") {
			return "", fmt.Errorf("link target %q escapes the jail root", target)
		}
		targetRel = resolved
	}
	return relativeLinkTarget(path.Dir("/"+linkRel), path.Clean("/"+targetRel)), nil
}

func relativeLinkTarget(linkDir, target string) string {
	linkParts := strings.Split(strings.TrimPrefix(path.Clean(linkDir), "/"), "/")
	if linkDir == "/" || path.Clean(linkDir) == "/" {
		linkParts = nil
	}
	targetParts := strings.Split(strings.TrimPrefix(path.Clean(target), "/"), "/")
	if target == "/" || path.Clean(target) == "/" {
		targetParts = nil
	}
	common := 0
	for common < len(linkParts) && common < len(targetParts) && linkParts[common] == targetParts[common] {
		common++
	}
	parts := make([]string, 0, len(linkParts)-common+len(targetParts)-common)
	for index := common; index < len(linkParts); index++ {
		parts = append(parts, "..")
	}
	parts = append(parts, targetParts[common:]...)
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, "/")
}

func (o *Operations) writeExportArchive(ctx context.Context, entries []exportEntry, w io.Writer) error {
	writer := tar.NewWriter(w)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		uid, gid := exportOwner(entry.info)
		header := &tar.Header{
			Name: entry.rel, Mode: int64(unixMode(entry.info.Mode())),
			ModTime: entry.info.ModTime(), Uid: uid, Gid: gid, Typeflag: tar.TypeReg,
			Size: entry.info.Size(),
		}
		switch {
		case entry.info.IsDir():
			header.Typeflag, header.Size = tar.TypeDir, 0
		case entry.hardlink:
			header.Typeflag, header.Size, header.Linkname = tar.TypeLink, 0, entry.linkTarget
		case entry.linkTarget != "":
			header.Typeflag, header.Size, header.Linkname = tar.TypeSymlink, 0, entry.linkTarget
		}
		if err := writer.WriteHeader(header); err != nil {
			return fmt.Errorf("writing export header %s: %w", entry.rel, err)
		}
		if entry.info.IsDir() || entry.linkTarget != "" {
			continue
		}
		file, err := o.open(entry.abs)
		if err != nil {
			return fmt.Errorf("opening export file %s: %w", entry.rel, err)
		}
		_, copyErr := io.Copy(writer, file)
		closeErr := file.Close()
		if copyErr != nil {
			return fmt.Errorf("archiving export file %s: %w", entry.rel, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("closing export file %s: %w", entry.rel, closeErr)
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("closing export archive: %w", err)
	}
	return nil
}

func exportOwner(info os.FileInfo) (uid, gid int) {
	raw := info.Sys()
	if raw == nil {
		return 0, 0
	}
	value := reflect.ValueOf(raw)
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return 0, 0
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return 0, 0
	}
	uidValue := value.FieldByName("Uid")
	gidValue := value.FieldByName("Gid")
	if !uidValue.IsValid() || !gidValue.IsValid() || !uidValue.CanUint() || !gidValue.CanUint() {
		return 0, 0
	}
	return int(uidValue.Uint()), int(gidValue.Uint())
}

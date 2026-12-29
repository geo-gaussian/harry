package lifecycle

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type treeArchiveDir struct {
	path string
	mode os.FileMode
	uid  int
	gid  int
}

// WriteTreeArchive writes a relative tar archive of source beneath root.
func WriteTreeArchive(root, source string, jailRoot, followLink bool, w io.Writer) error {
	return writeTreeArchive(defaultCopyOps(), root, source, jailRoot, followLink, w)
}

// ReadTreeArchive extracts a tree archive beneath root using cp destination
// rules and optional ownership preservation.
func ReadTreeArchive(
	root, dest, baseName string, jailRoot, archive bool,
	fallbackUID, fallbackGID int, r io.Reader,
) error {
	return readTreeArchive(
		defaultCopyOps(), root, dest, baseName, jailRoot, archive, fallbackUID, fallbackGID, r,
	)
}

// WriteStreamArchive writes the base-prefixed stream tar format for source.
func WriteStreamArchive(root, source, jailPath string, followLink bool, w io.Writer) error {
	return writeStreamArchive(
		defaultCopyOps(), root, source, jailPath,
		CopyOptions{FollowLink: followLink, Stdout: w},
	)
}

// ReadStreamArchive extracts the stream tar format beneath root.
func ReadStreamArchive(
	root, dest string, archive bool, fallbackUID, fallbackGID int, r io.Reader,
) error {
	return readStreamArchive(
		defaultCopyOps(), root, dest, CopyOptions{Archive: archive, Stdin: r},
		fallbackUID, fallbackGID,
	)
}

func writeTreeArchive(
	ops *copyOps, root, source string, jailRoot, followLink bool, w io.Writer,
) error {
	entries, err := collectCopyTree(ops, source, root, jailRoot, followLink)
	if err != nil {
		return err
	}
	writer := tar.NewWriter(w)
	for _, entry := range entries {
		header, headerErr := tar.FileInfoHeader(entry.info, entry.linkTarget)
		if headerErr != nil {
			return fmt.Errorf("archiving %s: %w", entry.source, headerErr)
		}
		header.Name = entry.rel
		if uid, gid, ok := copyOwner(entry.info); ok {
			header.Uid, header.Gid = uid, gid
		}
		if err := writer.WriteHeader(header); err != nil {
			return fmt.Errorf("writing archive header %s: %w", entry.rel, err)
		}
		if entry.linkTarget != "" || entry.info.IsDir() {
			continue
		}
		file, err := ops.open(entry.source)
		if err != nil {
			return fmt.Errorf("opening copy source %s: %w", entry.source, err)
		}
		_, copyErr := io.Copy(writer, file)
		closeErr := file.Close()
		if copyErr != nil {
			return fmt.Errorf("archiving %s: %w", entry.rel, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("closing copy source %s: %w", entry.source, closeErr)
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("closing archive output: %w", err)
	}
	return nil
}

func readTreeArchive(
	ops *copyOps, root, dest, baseName string, jailRoot, archive bool,
	fallbackUID, fallbackGID int, r io.Reader,
) error {
	if baseName == "" || baseName == "." || baseName == ".." || path.Base(baseName) != baseName ||
		copyHasControl(baseName) {
		return fmt.Errorf("%w: invalid copy base name %q", ErrInvalidOptions, baseName)
	}
	reader := tar.NewReader(r)
	first, err := reader.Next()
	if err != nil {
		return fmt.Errorf("reading archive root: %w", err)
	}
	if first.Name != "." {
		return fmt.Errorf("%w: archive root entry must be '.'", ErrInvalidOptions)
	}
	sourceIsDir := first.FileInfo().IsDir()
	destInfo, statErr := ops.lstat(dest)
	destExists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("checking copy destination %s: %w", dest, statErr)
	}
	target := dest
	if destExists && destInfo.IsDir() {
		target = filepath.Join(dest, baseName)
	} else if destExists && sourceIsDir {
		return fmt.Errorf("destination %s is not a directory", dest)
	}
	created := make([]string, 0)
	dirs := make([]treeArchiveDir, 0)
	seen := make(map[string]bool)
	success := false
	defer func() {
		if !success {
			for index := len(created) - 1; index >= 0; index-- {
				_ = ops.removeAll(created[index])
			}
		}
	}()
	header := first
	for {
		if err := extractTreeEntry(
			ops, root, target, jailRoot, archive, fallbackUID, fallbackGID,
			reader, header, seen, &created, &dirs,
		); err != nil {
			return err
		}
		header, err = reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("reading archive: %w", err)
		}
	}
	for index := len(dirs) - 1; index >= 0; index-- {
		dir := dirs[index]
		if err := ops.chmod(dir.path, dir.mode); err != nil {
			return fmt.Errorf("setting mode on copy directory %s: %w", dir.path, err)
		}
		if err := applyTreeOwner(ops, dir.path, false, archive, dir.uid, dir.gid, fallbackUID, fallbackGID); err != nil {
			return err
		}
	}
	success = true
	return nil
}

func extractTreeEntry(
	ops *copyOps, root, target string, jailRoot, archive bool,
	fallbackUID, fallbackGID int, reader *tar.Reader, header *tar.Header,
	seen map[string]bool, created *[]string, dirs *[]treeArchiveDir,
) error {
	name := header.Name
	if name != "." && (name == "" || strings.HasPrefix(name, "/") || copyHasControl(name) ||
		path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../")) {
		return fmt.Errorf("%w: unsafe archive entry %q", ErrInvalidOptions, name)
	}
	if seen[name] {
		return fmt.Errorf("%w: duplicate archive entry %q", ErrInvalidOptions, name)
	}
	seen[name] = true
	if header.Uid < 0 || header.Gid < 0 || header.Uid > int(^uint32(0)) || header.Gid > int(^uint32(0)) {
		return fmt.Errorf("%w: archive entry %q has invalid ownership", ErrInvalidOptions, name)
	}
	destPath := target
	if name != "." {
		destPath = filepath.Join(target, filepath.FromSlash(name))
	}
	parent := filepath.Dir(destPath)
	if jailRoot {
		if err := ensureJailCopyParent(ops, root, parent, created); err != nil {
			return err
		}
	} else if err := ops.mkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("creating copy directory %s: %w", parent, err)
	}
	mode := header.FileInfo().Mode()
	switch header.Typeflag {
	case tar.TypeDir:
		if err := ensureCopyDir(ops, destPath, created); err != nil {
			return err
		}
		*dirs = append(*dirs, treeArchiveDir{
			path: destPath, mode: mode, uid: header.Uid, gid: header.Gid,
		})
		return nil
	case tar.TypeSymlink:
		if err := validateStreamLink(name, header.Linkname); err != nil {
			return err
		}
		if err := replaceCopyTarget(ops, destPath); err != nil {
			return err
		}
		if err := ops.symlink(header.Linkname, destPath); err != nil {
			return fmt.Errorf("creating archive symlink %s: %w", destPath, err)
		}
		*created = append(*created, destPath)
		return applyTreeOwner(
			ops, destPath, true, archive, header.Uid, header.Gid, fallbackUID, fallbackGID,
		)
	case tar.TypeReg, tar.TypeRegA:
		if err := replaceCopyTarget(ops, destPath); err != nil {
			return err
		}
		writer, err := ops.create(destPath, 0o600)
		if err != nil {
			return fmt.Errorf("creating archive file %s: %w", destPath, err)
		}
		*created = append(*created, destPath)
		if _, err := io.Copy(writer, reader); err != nil {
			_ = writer.Close()
			return fmt.Errorf("writing archive file %s: %w", destPath, err)
		}
		if err := writer.Close(); err != nil {
			return fmt.Errorf("closing archive file %s: %w", destPath, err)
		}
		if err := ops.chmod(destPath, mode); err != nil {
			return fmt.Errorf("setting mode on archive file %s: %w", destPath, err)
		}
		return applyTreeOwner(
			ops, destPath, false, archive, header.Uid, header.Gid, fallbackUID, fallbackGID,
		)
	default:
		return fmt.Errorf("%w: archive entry %q is not a regular file, directory or symlink",
			ErrInvalidOptions, name)
	}
}

func applyTreeOwner(
	ops *copyOps, target string, link, archive bool,
	archiveUID, archiveGID, fallbackUID, fallbackGID int,
) error {
	var uid, gid int
	switch {
	case archive:
		uid, gid = archiveUID, archiveGID
	case fallbackUID >= 0 && fallbackGID >= 0:
		uid, gid = fallbackUID, fallbackGID
	default:
		return nil
	}
	var err error
	if link {
		err = ops.lchown(target, uid, gid)
	} else {
		err = ops.chown(target, uid, gid)
	}
	if err != nil {
		return fmt.Errorf("setting owner on archive path %s: %w", target, err)
	}
	return nil
}

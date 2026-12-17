package image

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (e *Extractor) writeEntry(archive *tar.Reader, header *tar.Header, dest, rel, target string) error {
	if err := e.checkParents(dest, rel); err != nil {
		return err
	}
	if err := e.ops.mkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("extract: creating parent of %s: %w", rel, err)
	}

	switch header.Typeflag {
	case tar.TypeDir:
		return e.writeDir(header, target)
	case tar.TypeReg, tar.TypeRegA:
		return e.writeFile(archive, header, target)
	case tar.TypeSymlink:
		return e.writeSymlink(header, target)
	case tar.TypeLink:
		return e.writeLink(header, dest, target)
	default:
		return fmt.Errorf("%w: %s has unsupported type %q", ErrUnsafeArchive, header.Name, header.Typeflag)
	}
}

func (e *Extractor) checkParents(dest, rel string) error {
	parts := strings.Split(rel, "/")
	current := dest
	for _, part := range parts[:len(parts)-1] {
		current = filepath.Join(current, part)
		info, err := e.ops.lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("extract: checking %s: %w", rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s traverses symlink %s", ErrUnsafeArchive, rel, current)
		}
		if !info.IsDir() {
			return fmt.Errorf("extract: %s has non-directory parent %s", rel, current)
		}
	}
	return nil
}

func (e *Extractor) writeDir(header *tar.Header, target string) error {
	info, err := e.ops.lstat(target)
	switch {
	case err == nil:
		if !info.IsDir() {
			return fmt.Errorf("extract: %s exists and is not a directory", target)
		}
	case errors.Is(err, os.ErrNotExist):
		if err := e.ops.mkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("extract: creating %s: %w", target, err)
		}
	default:
		return fmt.Errorf("extract: checking %s: %w", target, err)
	}

	return e.setAttributes(target, header)
}

func (e *Extractor) setAttributes(target string, header *tar.Header) error {
	if err := e.ops.chown(target, header.Uid, header.Gid); err != nil {
		return fmt.Errorf("extract: chown %s: %w", target, err)
	}
	if err := e.ops.chmod(target, header.FileInfo().Mode()); err != nil {
		return fmt.Errorf("extract: chmod %s: %w", target, err)
	}
	return nil
}

func (e *Extractor) writeFile(archive *tar.Reader, header *tar.Header, target string) error {
	if err := e.removeExisting(target); err != nil {
		return err
	}

	file, err := e.ops.openFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("extract: creating %s: %w", target, err)
	}

	_, copyErr := io.Copy(file, archive)
	closeErr := file.Close()

	switch {
	case copyErr != nil:
		return fmt.Errorf("extract: writing %s: %w", target, copyErr)
	case closeErr != nil:
		return fmt.Errorf("extract: closing %s: %w", target, closeErr)
	default:
		return e.setAttributes(target, header)
	}
}

func (e *Extractor) writeSymlink(header *tar.Header, target string) error {
	if err := e.removeExisting(target); err != nil {
		return err
	}
	if err := e.ops.symlink(header.Linkname, target); err != nil {
		return fmt.Errorf("extract: symlink %s: %w", target, err)
	}
	if err := e.ops.lchown(target, header.Uid, header.Gid); err != nil {
		return fmt.Errorf("extract: lchown %s: %w", target, err)
	}
	return nil
}

func (e *Extractor) writeLink(header *tar.Header, dest, target string) error {
	rel, err := archivePath(header.Linkname)
	if err != nil {
		return fmt.Errorf("extract: hard link %s: %w", header.Name, err)
	}
	if rel == "." || isDevfs(rel) {
		return fmt.Errorf("%w: %s links to %s", ErrUnsafeArchive, header.Name, header.Linkname)
	}
	if err := e.checkParents(dest, rel); err != nil {
		return err
	}

	linkTarget := filepath.Join(dest, filepath.FromSlash(rel))
	info, err := e.ops.lstat(linkTarget)
	if err != nil {
		return fmt.Errorf("extract: hard link %s: %w", header.Name, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s links to symlink %s", ErrUnsafeArchive, header.Name, header.Linkname)
	}
	if err := e.removeExisting(target); err != nil {
		return err
	}
	if err := e.ops.link(linkTarget, target); err != nil {
		return fmt.Errorf("extract: linking %s: %w", target, err)
	}
	return nil
}

func (e *Extractor) removeExisting(target string) error {
	err := e.ops.remove(target)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("extract: removing %s: %w", target, err)
}

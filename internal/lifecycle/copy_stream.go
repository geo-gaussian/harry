package lifecycle

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
)

func (s *CopyService) copyStreamOut(jailAbs, jailPath, root string, options CopyOptions) error {
	return writeStreamArchive(s.ops, root, jailAbs, jailPath, options)
}

func writeStreamArchive(
	ops *copyOps, root, jailAbs, jailPath string, options CopyOptions,
) error {
	entries, err := collectCopyTree(ops, jailAbs, root, true, options.FollowLink)
	if err != nil {
		return err
	}
	out := options.Stdout
	if out == nil {
		out = os.Stdout
	}
	base := path.Base(jailPath)
	if base == "/" || base == "." {
		base = ""
	}
	writer := tar.NewWriter(out)
	for _, entry := range entries {
		name := entry.rel
		if base != "" {
			if name == "." {
				name = base
			} else {
				name = path.Join(base, name)
			}
		}
		if name == "." {
			continue
		}
		header, _ := tar.FileInfoHeader(entry.info, entry.linkTarget)
		header.Name = name
		if uid, gid, ok := copyOwner(entry.info); ok {
			header.Uid, header.Gid = uid, gid
		}
		if err := writer.WriteHeader(header); err != nil {
			return fmt.Errorf("writing archive header %s: %w", name, err)
		}
		if entry.linkTarget != "" || entry.info.IsDir() {
			continue
		}
		source, err := ops.open(entry.source)
		if err != nil {
			return fmt.Errorf("opening copy source %s: %w", entry.source, err)
		}
		_, copyErr := io.Copy(writer, source)
		closeErr := source.Close()
		if copyErr != nil {
			return fmt.Errorf("archiving %s: %w", name, copyErr)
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

type streamEntry struct {
	name     string
	mode     os.FileMode
	content  []byte
	link     string
	isDir    bool
	isLink   bool
	uid, gid int
}

func (s *CopyService) copyStreamIn(jailAbs, jailRoot string, options CopyOptions) error {
	return readStreamArchive(s.ops, jailRoot, jailAbs, options, -1, -1)
}

func readStreamArchive(
	ops *copyOps, jailRoot, jailAbs string, options CopyOptions,
	fallbackUID, fallbackGID int,
) error {
	input := options.Stdin
	if input == nil {
		input = os.Stdin
	}
	raw, err := io.ReadAll(input)
	if err != nil {
		return fmt.Errorf("reading archive input: %w", err)
	}
	entries, err := validateStreamArchive(raw)
	if err != nil {
		return err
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
	before := len(created)
	if err := ensureJailCopyParent(ops, jailRoot, filepath.Dir(jailAbs), &created); err != nil {
		return err
	}
	if err := ensureCopyDir(ops, jailAbs, &created); err != nil {
		return err
	}
	if err := applyFallbackCreated(ops, created[before:], fallbackUID, fallbackGID); err != nil {
		return err
	}
	for _, entry := range entries {
		target := filepath.Join(jailAbs, filepath.FromSlash(entry.name))
		before = len(created)
		if err := ensureJailCopyParent(ops, jailRoot, filepath.Dir(target), &created); err != nil {
			return err
		}
		if err := applyFallbackCreated(ops, created[before:], fallbackUID, fallbackGID); err != nil {
			return err
		}
		before = len(created)
		switch {
		case entry.isDir:
			if err := ensureCopyDir(ops, target, &created); err != nil {
				return err
			}
			if err := applyFallbackCreated(ops, created[before:], fallbackUID, fallbackGID); err != nil {
				return err
			}
			if err := ops.chmod(target, entry.mode); err != nil {
				return fmt.Errorf("setting mode on archive directory %s: %w", target, err)
			}
		case entry.isLink:
			if err := replaceCopyTarget(ops, target); err != nil {
				return err
			}
			if err := ops.symlink(entry.link, target); err != nil {
				return fmt.Errorf("creating archive symlink %s: %w", target, err)
			}
			created = append(created, target)
			if options.Archive {
				if err := applyCopyIDs(ops, target, entry.uid, entry.gid, true); err != nil {
					return err
				}
			} else if err := applyFallbackOwner(ops, target, true, fallbackUID, fallbackGID); err != nil {
				return err
			}
		default:
			if err := replaceCopyTarget(ops, target); err != nil {
				return err
			}
			writer, err := ops.create(target, 0o600)
			if err != nil {
				return fmt.Errorf("creating archive file %s: %w", target, err)
			}
			created = append(created, target)
			if _, err := writer.Write(entry.content); err != nil {
				_ = writer.Close()
				return fmt.Errorf("writing archive file %s: %w", target, err)
			}
			if err := writer.Close(); err != nil {
				return fmt.Errorf("closing archive file %s: %w", target, err)
			}
			if err := ops.chmod(target, entry.mode); err != nil {
				return fmt.Errorf("setting mode on archive file %s: %w", target, err)
			}
			if options.Archive {
				if err := applyCopyIDs(ops, target, entry.uid, entry.gid, false); err != nil {
					return err
				}
			} else if err := applyFallbackOwner(ops, target, false, fallbackUID, fallbackGID); err != nil {
				return err
			}
		}
	}
	success = true
	return nil
}
func validateStreamArchive(raw []byte) ([]streamEntry, error) {
	reader := tar.NewReader(bytes.NewReader(raw))
	entries := make([]streamEntry, 0)
	seen := make(map[string]bool)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading archive: %w", err)
		}
		name := header.Name
		if name == "" || strings.HasPrefix(name, "/") || copyHasControl(name) ||
			path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
			return nil, fmt.Errorf("%w: unsafe archive entry %q", ErrInvalidOptions, name)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: duplicate archive entry %q", ErrInvalidOptions, name)
		}
		seen[name] = true
		entry := streamEntry{
			name: name, mode: header.FileInfo().Mode(),
			uid: header.Uid, gid: header.Gid,
		}
		switch header.Typeflag {
		case tar.TypeDir:
			entry.isDir = true
		case tar.TypeSymlink:
			if err := validateStreamLink(name, header.Linkname); err != nil {
				return nil, err
			}
			entry.isLink = true
			entry.link = header.Linkname
		case tar.TypeReg, tar.TypeRegA:
			var content bytes.Buffer
			if _, err := io.Copy(&content, reader); err != nil {
				return nil, fmt.Errorf("reading archive entry %q: %w", name, err)
			}
			entry.content = content.Bytes()
		default:
			return nil, fmt.Errorf("%w: archive entry %q is not a regular file, directory or symlink",
				ErrInvalidOptions, name)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func validateStreamLink(name, target string) error {
	if target == "" || strings.HasPrefix(target, "/") || copyHasControl(target) {
		return fmt.Errorf("%w: archive symlink %q has an unsafe target", ErrInvalidOptions, name)
	}
	resolved := path.Clean(path.Join(path.Dir(name), target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("%w: archive symlink %q escapes the destination", ErrInvalidOptions, name)
	}
	return nil
}

func applyCopyIDs(ops *copyOps, path string, uid, gid int, link bool) error {
	var err error
	if link {
		err = ops.lchown(path, uid, gid)
	} else {
		err = ops.chown(path, uid, gid)
	}
	if err != nil {
		return fmt.Errorf("setting owner on archive path %s: %w", path, err)
	}
	return nil
}

func copyOwner(info os.FileInfo) (uid, gid int, ok bool) {
	raw := info.Sys()
	if raw == nil {
		return 0, 0, false
	}
	value := reflect.ValueOf(raw)
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return 0, 0, false
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return 0, 0, false
	}
	uidValue := value.FieldByName("Uid")
	gidValue := value.FieldByName("Gid")
	if !uidValue.IsValid() || !gidValue.IsValid() || !uidValue.CanUint() || !gidValue.CanUint() {
		return 0, 0, false
	}
	return int(uidValue.Uint()), int(gidValue.Uint()), true
}

func applyFallbackCreated(ops *copyOps, paths []string, uid, gid int) error {
	for _, target := range paths {
		if err := applyFallbackOwner(ops, target, false, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

func applyFallbackOwner(ops *copyOps, target string, link bool, uid, gid int) error {
	if uid < 0 || gid < 0 {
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

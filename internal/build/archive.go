package build

import (
	"archive/tar"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/jailfile"
)

type archiveHandler struct{}

// NewArchiveHandler returns the bounded local archive handler.
func NewArchiveHandler() ArchiveHandler {
	return archiveHandler{}
}

func (archiveHandler) Detect(reader io.Reader) (ArchiveKind, error) {
	header, err := io.ReadAll(io.LimitReader(reader, 1024))
	if err != nil {
		return ArchiveNone, err
	}
	switch {
	case len(header) >= 6 && bytes.Equal(header[:6], []byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}):
		return ArchiveXZ, nil
	case len(header) >= 4 && bytes.Equal(header[:4], []byte{0x28, 0xb5, 0x2f, 0xfd}):
		return ArchiveZstd, nil
	case len(header) >= 2 && header[0] == 0x1f && header[1] == 0x8b:
		return ArchiveGzip, nil
	case len(header) >= 3 && string(header[:3]) == "BZh":
		return ArchiveBzip2, nil
	case isTarHeader(header):
		return ArchiveTar, nil
	default:
		return ArchiveNone, nil
	}
}

func (archiveHandler) Validate(archive io.Reader, options ExtractOptions) error {
	raw, err := readArchiveInput(archive, options)
	if err != nil {
		return err
	}
	_, err = inspectArchive(raw, options)
	return err
}

func (archiveHandler) Extract(ctx context.Context, archive io.Reader,
	destination string, options ExtractOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := readArchiveInput(archive, options)
	if err != nil {
		return err
	}
	profile := effectiveProfile(options.Mode, options.Profile)
	ops := effectiveFileOps(options.ops)
	root, err := absolutePath(destination)
	if err != nil {
		return fmt.Errorf("resolving archive destination %q: %w", destination, err)
	}
	if err := ensureExistingDirectory(ops, root); err != nil {
		return err
	}
	if _, err := inspectArchive(raw, options); err != nil {
		return err
	}
	decompressed, _ := decompressBytes(kindFromOptions(raw), raw, resolveBounds(options.Bounds, profile))
	tarReader := tar.NewReader(bytes.NewReader(decompressed))
	created := make([]string, 0)
	tasks := make([]metadataTask, 0)
	success := false
	defer func() {
		if !success {
			cleanupCreatedPaths(ops, created)
		}
	}()
	if err := extractArchiveEntries(ctx, tarReader, options, root, ops, profile, &tasks, &created); err != nil {
		return err
	}
	for index := len(tasks) - 1; index >= 0; index-- {
		task := tasks[index]
		if err := applyFileMetadata(ops, task.path, false, true, task.mode, task.owner,
			options.Chmod, profile, options.Warnings); err != nil {
			return err
		}
	}
	success = true
	return nil
}

func extractArchiveEntries(ctx context.Context, tarReader *tar.Reader, options ExtractOptions,
	root string, ops *fileOps, profile jailfile.Profile, tasks *[]metadataTask, created *[]string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading archive entry: %w", err)
		}
		entry, err := normalizeArchiveEntry(header, options, resolveBounds(options.Bounds, profile))
		if err != nil {
			return err
		}
		if entry.relative == "." {
			continue
		}
		target := filepath.Join(root, filepath.FromSlash(entry.relative))
		owner := archiveOwnership(entry.header, options, profile)
		switch entry.header.Typeflag {
		case tar.TypeReg, tar.TypeRegA:
			if err := writeDestinationFile(ops, root, target, tarReader, created); err != nil {
				return err
			}
			if err := applyFileMetadata(ops, target, false, false, entry.mode, owner,
				options.Chmod, profile, options.Warnings); err != nil {
				return err
			}
		case tar.TypeDir:
			if err := ensureDestinationDirectory(ops, root, target, created); err != nil {
				return err
			}
			*tasks = append(*tasks, metadataTask{path: target, mode: entry.mode, isDir: true, owner: owner})
		case tar.TypeSymlink:
			if err := createDestinationSymlink(ops, root, target, entry.header.Linkname, created); err != nil {
				return err
			}
			if err := applyFileMetadata(ops, target, true, false, entry.mode, owner,
				options.Chmod, profile, options.Warnings); err != nil {
				return err
			}
		case tar.TypeLink:
			linkTarget := filepath.Join(root, filepath.FromSlash(entry.linkTarget))
			if err := createArchiveHardlink(ops, root, target, linkTarget, created); err != nil {
				return err
			}
			if err := applyFileMetadata(ops, target, false, false, entry.mode, owner,
				options.Chmod, profile, options.Warnings); err != nil {
				return err
			}
		}
	}
}

type validatedArchiveEntry struct {
	relative   string
	mode       uint32
	linkTarget string
	header     *tar.Header
}

func inspectArchive(raw []byte, options ExtractOptions) ([]validatedArchiveEntry, error) {
	profile := effectiveProfile(options.Mode, options.Profile)
	bounds := resolveBounds(options.Bounds, profile)
	decompressed, err := decompressBytes(kindFromOptions(raw), raw, bounds)
	if err != nil {
		return nil, err
	}
	tarReader := tar.NewReader(bytes.NewReader(decompressed))
	entries := make([]validatedArchiveEntry, 0)
	fileCount := 0
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("inspecting archive: %w", err)
		}
		entry, err := normalizeArchiveEntry(header, options, bounds)
		if err != nil {
			return nil, err
		}
		if entry.relative != "." {
			fileCount++
			if fileCount > bounds.MaxFiles {
				return nil, fmt.Errorf("archive contains more than %d entries", bounds.MaxFiles)
			}
		}
		if entry.header.Typeflag == tar.TypeReg || entry.header.Typeflag == tar.TypeRegA {
			if _, err := io.Copy(io.Discard, tarReader); err != nil {
				return nil, fmt.Errorf("inspecting archive entry %q: %w", entry.relative, err)
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func normalizeArchiveEntry(header *tar.Header, options ExtractOptions,
	bounds ArchiveBounds) (validatedArchiveEntry, error) {
	name := header.Name
	if name == "" || strings.ContainsRune(name, 0) {
		return validatedArchiveEntry{}, fmt.Errorf("archive entry has an empty or invalid name")
	}
	if strings.HasPrefix(name, "/") || path.IsAbs(name) {
		return validatedArchiveEntry{}, fmt.Errorf("archive entry %q is absolute", name)
	}
	cleaned := path.Clean(name)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return validatedArchiveEntry{}, fmt.Errorf("archive entry %q escapes the destination", name)
	}
	if strings.Count(cleaned, "/")+1 > bounds.MaxDepth {
		return validatedArchiveEntry{}, fmt.Errorf("archive entry %q exceeds maximum depth %d", name, bounds.MaxDepth)
	}
	switch header.Typeflag {
	case tar.TypeReg, tar.TypeRegA:
		if header.Size < 0 || header.Size > bounds.MaxDecompressedBytes {
			return validatedArchiveEntry{}, fmt.Errorf("archive entry %q has an unsafe size %d", name, header.Size)
		}
	case tar.TypeDir, tar.TypeSymlink, tar.TypeLink:
	default:
		return validatedArchiveEntry{}, fmt.Errorf(
			"archive entry %q has unsupported special type %q",
			name,
			header.Typeflag,
		)
	}
	if header.Mode < 0 || header.Mode > 0o7777 {
		return validatedArchiveEntry{}, fmt.Errorf("archive entry %q has an invalid mode %o", name, header.Mode)
	}
	entry := validatedArchiveEntry{
		relative: cleaned,
		mode:     uint32(header.Mode) & 0o7777,
		header:   header,
	}
	if header.Typeflag == tar.TypeSymlink {
		if err := validateArchiveLink(cleaned, header.Linkname); err != nil {
			return validatedArchiveEntry{}, err
		}
	}
	if header.Typeflag == tar.TypeLink {
		if err := validateArchiveLink(cleaned, header.Linkname); err != nil {
			return validatedArchiveEntry{}, err
		}
		entry.linkTarget = path.Clean(header.Linkname)
	}
	return entry, nil
}

func validateArchiveLink(name, target string) error {
	if target == "" || strings.ContainsRune(target, 0) {
		return fmt.Errorf("archive entry %q has an invalid link target", name)
	}
	if strings.HasPrefix(target, "/") || path.IsAbs(target) {
		return fmt.Errorf("archive entry %q link target %q is absolute", name, target)
	}
	resolved := path.Clean(path.Join(path.Dir(name), target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("archive entry %q link target %q escapes the destination", name, target)
	}
	return nil
}

func archiveOwnership(header *tar.Header, options ExtractOptions, profile jailfile.Profile) Ownership {
	if options.Ownership != nil {
		return *options.Ownership
	}
	if !profile.IgnoreImplicitTarOwnership {
		return Ownership{UID: header.Uid, GID: header.Gid}
	}
	return Ownership{UID: 0, GID: 0}
}

func kindFromOptions(raw []byte) ArchiveKind {
	kind, _ := archiveHandler{}.Detect(bytes.NewReader(raw))
	if kind == ArchiveNone {
		return ArchiveTar
	}
	return kind
}

func readArchiveInput(archive io.Reader, options ExtractOptions) ([]byte, error) {
	profile := effectiveProfile(options.Mode, options.Profile)
	bounds := resolveBounds(options.Bounds, profile)
	if file, ok := archive.(*os.File); ok {
		info, statErr := file.Stat()
		if statErr == nil {
			if info.Size() > bounds.MaxArchiveBytes {
				return nil, fmt.Errorf("archive exceeds maximum compressed size %d bytes", bounds.MaxArchiveBytes)
			}
			offset, seekErr := file.Seek(0, io.SeekCurrent)
			if seekErr == nil && offset == 0 {
				if info.Size() == 0 {
					return nil, fmt.Errorf("archive is empty")
				}
				data := make([]byte, info.Size())
				if _, err := io.ReadFull(file, data); err != nil {
					return nil, fmt.Errorf("reading archive: %w", err)
				}
				return data, nil
			}
		}
	}
	data, err := io.ReadAll(io.LimitReader(archive, bounds.MaxArchiveBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading archive: %w", err)
	}
	if int64(len(data)) > bounds.MaxArchiveBytes {
		return nil, fmt.Errorf("archive exceeds maximum compressed size %d bytes", bounds.MaxArchiveBytes)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("archive is empty")
	}
	return data, nil
}

func decompressBytes(kind ArchiveKind, raw []byte, bounds ArchiveBounds) ([]byte, error) {
	var reader io.Reader
	var closeFn func() error
	switch kind {
	case ArchiveTar:
		if int64(len(raw)) > bounds.MaxDecompressedBytes {
			return nil, fmt.Errorf("archive decompressed size exceeds %d bytes", bounds.MaxDecompressedBytes)
		}
		return raw, nil
	case ArchiveGzip:
		gzipReader, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("corrupt gzip archive: %w", err)
		}
		reader = gzipReader
		closeFn = gzipReader.Close
	case ArchiveBzip2:
		reader = bzip2.NewReader(bytes.NewReader(raw))
	case ArchiveXZ, ArchiveZstd:
		return nil, fmt.Errorf("ADD %s archives are deferred to Phase 6", kind)
	default:
		return nil, fmt.Errorf("unsupported archive kind %q", kind)
	}
	bounded := &boundedDecompressedReader{reader: reader, limit: bounds.MaxDecompressedBytes}
	data, err := io.ReadAll(bounded)
	if closeFn != nil {
		closeErr := closeFn()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return nil, fmt.Errorf("inspecting archive: %w", err)
	}
	return data, nil
}

type boundedDecompressedReader struct {
	reader io.Reader
	limit  int64
	total  int64
}

func (r *boundedDecompressedReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)
	r.total += int64(count)
	if r.total > r.limit {
		return count, fmt.Errorf("archive decompressed size exceeds %d bytes", r.limit)
	}
	return count, err
}

func isTarHeader(header []byte) bool {
	return len(header) >= 512 && string(header[257:262]) == "ustar"
}

func createArchiveHardlink(ops *fileOps, root, target, linkTarget string, created *[]string) error {
	if err := ensureParentDirectories(ops, root, filepath.Dir(target), created); err != nil {
		return err
	}
	info, err := ops.lstat(target)
	if err == nil {
		if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("destination path %s is a directory", target)
		}
		if err := ops.remove(target); err != nil {
			return fmt.Errorf("replacing destination path %s: %w", target, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking destination path %s: %w", target, err)
	}
	if err := ops.link(linkTarget, target); err != nil {
		return fmt.Errorf("creating archive hard link %s: %w", target, err)
	}
	*created = append(*created, target)
	return nil
}

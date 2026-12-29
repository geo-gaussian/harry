package ops

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

type buildContextTempFile interface {
	io.Writer
	io.Closer
	Name() string
}

var createBuildContextTemp = func(dir, pattern string) (buildContextTempFile, error) {
	return os.CreateTemp(dir, pattern)
}

func decodeBuildManifest(reader io.Reader) (helper.BuildApplyManifest, error) {
	if reader == nil {
		return helper.BuildApplyManifest{}, protocol.ErrorDetail{
			Code: protocol.CodeBadFrame, Message: "build manifest stream is missing",
		}
	}
	raw, err := io.ReadAll(io.LimitReader(reader, maxBuildManifestBytes+1))
	if err != nil {
		return helper.BuildApplyManifest{}, fmt.Errorf("reading build manifest stream: %w", err)
	}
	if len(raw) > maxBuildManifestBytes {
		return helper.BuildApplyManifest{}, protocol.ErrorDetail{
			Code: protocol.CodeTooLarge, Message: "build manifest exceeds the streamed size limit",
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var manifest helper.BuildApplyManifest
	if err := decoder.Decode(&manifest); err != nil {
		code := protocol.CodeBadJSON
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			code = protocol.CodeUnknownField
		}
		return helper.BuildApplyManifest{}, protocol.ErrorDetail{
			Code: code, Message: "build manifest is invalid: " + err.Error(),
		}
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return helper.BuildApplyManifest{}, protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "build manifest contains trailing data",
		}
	}
	return manifest, nil
}

type buildEntryKey struct {
	Path       string
	Type       string
	Mode       uint32
	Size       int64
	Digest     string
	LinkTarget string
}

type streamBuildContextReader struct {
	sources  map[string][]build.ContextEntry
	fileIDs  map[buildEntryKey]uint32
	expected map[uint32]build.ContextEntry
	stream   helper.RequestStream
	cacheDir string
	cached   map[uint32]string
}

func newStreamBuildContextReader(
	manifest helper.BuildApplyManifest, stream helper.RequestStream, cacheDir string,
) (*streamBuildContextReader, error) {
	if stream == nil {
		return nil, protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "request stream is unavailable",
		}
	}
	reader := &streamBuildContextReader{
		sources: make(map[string][]build.ContextEntry), fileIDs: make(map[buildEntryKey]uint32),
		expected: make(map[uint32]build.ContextEntry), stream: stream, cacheDir: cacheDir,
		cached: make(map[uint32]string),
	}
	entryByID := make(map[uint32]buildEntryKey)
	for _, source := range manifest.Sources {
		entries := make([]build.ContextEntry, 0, len(source.Entries))
		for _, item := range source.Entries {
			entry, key, err := validateBuildApplyEntry(item)
			if err != nil {
				return nil, err
			}
			entries = append(entries, entry)
			if entry.Type == build.EntryFile {
				if previous, exists := reader.fileIDs[key]; exists && previous != item.FileID {
					return nil, invalidBuildArgument("build context file identity conflicts")
				}
				reader.fileIDs[key] = item.FileID
				if previous, exists := entryByID[item.FileID]; exists && previous != key {
					return nil, invalidBuildArgument("build context file id conflicts")
				}
				entryByID[item.FileID] = key
				reader.expected[item.FileID] = entry
			}
		}
		reader.sources[source.Source] = entries
	}
	return reader, nil
}

func validateBuildApplyEntry(
	item helper.BuildApplyEntry,
) (build.ContextEntry, buildEntryKey, error) {
	if err := validateBuildEntryPath(item.Path); err != nil {
		return build.ContextEntry{}, buildEntryKey{}, err
	}
	if item.Mode > 0o7777 || item.Size < 0 {
		return build.ContextEntry{}, buildEntryKey{}, invalidBuildArgument("build context entry metadata is invalid")
	}
	entry := build.ContextEntry{
		Path: item.Path, Type: build.ContextEntryType(item.Type), Mode: item.Mode,
		Size: item.Size, Digest: item.Digest, LinkTarget: item.LinkTarget,
	}
	if item.Path == "." && entry.Type != build.EntryDir {
		return build.ContextEntry{}, buildEntryKey{},
			protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "build context path is invalid"}
	}
	switch entry.Type {
	case build.EntryFile:
		if item.FileID == 0 || item.FileID > maxBuildContextFileID ||
			!buildDigestPattern.MatchString(item.Digest) {
			return build.ContextEntry{}, buildEntryKey{},
				invalidBuildArgument("build context file entry is invalid")
		}
	case build.EntryDir:
		if item.FileID != 0 || item.Size != 0 || item.Digest != "" || item.LinkTarget != "" {
			return build.ContextEntry{}, buildEntryKey{},
				invalidBuildArgument("build context directory entry is invalid")
		}
	case build.EntrySymlink:
		if item.FileID != 0 || item.Size != 0 || item.Digest != "" {
			return build.ContextEntry{}, buildEntryKey{},
				invalidBuildArgument("build context symlink entry is invalid")
		}
		if err := validateBuildEntryLink(item.Path, item.LinkTarget); err != nil {
			return build.ContextEntry{}, buildEntryKey{}, err
		}
	default:
		return build.ContextEntry{}, buildEntryKey{},
			invalidBuildArgument("build context entry type is invalid")
	}
	key := buildEntryKey{
		Path: item.Path, Type: item.Type, Mode: item.Mode, Size: item.Size,
		Digest: item.Digest, LinkTarget: item.LinkTarget,
	}
	return entry, key, nil
}

func validateBuildEntryPath(value string) error {
	if value == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 ||
		strings.HasPrefix(value, "/") || path.Clean(value) != value {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "build context path is invalid"}
	}
	if value == ".." || strings.HasPrefix(value, "../") {
		return protocol.ErrorDetail{Code: protocol.CodePathEscape, Message: "build context path escapes the context"}
	}
	return nil
}

func validateBuildEntryLink(entryPath, target string) error {
	if target == "" || strings.IndexFunc(target, unicode.IsControl) >= 0 ||
		strings.HasPrefix(target, "/") || path.IsAbs(target) {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "build context symlink target is invalid"}
	}
	resolved := path.Clean(path.Join(path.Dir(entryPath), target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return protocol.ErrorDetail{Code: protocol.CodePathEscape, Message: "build context symlink escapes the context"}
	}
	return nil
}

func (r *streamBuildContextReader) Resolve(
	sources, _ []string,
) ([]build.ContextEntry, error) {
	result := make([]build.ContextEntry, 0)
	for _, source := range sources {
		entries, ok := r.sources[source]
		if !ok {
			return nil, invalidBuildArgument("build context source was not streamed")
		}
		result = append(result, entries...)
	}
	return result, nil
}

func (r *streamBuildContextReader) Open(entry build.ContextEntry) (io.ReadCloser, error) {
	if entry.Type != build.EntryFile {
		return nil, fmt.Errorf("context entry %q is not a regular file", entry.Path)
	}
	key := buildEntryKey{
		Path: entry.Path, Type: string(entry.Type), Mode: entry.Mode, Size: entry.Size,
		Digest: entry.Digest, LinkTarget: entry.LinkTarget,
	}
	id, ok := r.fileIDs[key]
	if !ok {
		return nil, invalidBuildArgument("build context entry was not streamed")
	}
	if cached, exists := r.cached[id]; exists {
		return os.Open(cached)
	}
	cached, err := r.fetchFile(id, r.expected[id])
	if err != nil {
		return nil, err
	}
	r.cached[id] = cached
	return os.Open(cached)
}

func (r *streamBuildContextReader) fetchFile(id uint32, entry build.ContextEntry) (string, error) {
	file, err := createBuildContextTemp(r.cacheDir, "file-*")
	if err != nil {
		return "", fmt.Errorf("creating build context cache file: %w", err)
	}
	name := file.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = file.Close()
			_ = os.Remove(name)
		}
	}()
	stream := r.stream.Reader(id+1, protocol.ChannelData)
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(stream, entry.Size+1))
	closeErr := file.Close()
	if copyErr != nil {
		return "", fmt.Errorf("reading build context file %q: %w", entry.Path, copyErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("closing build context cache file: %w", closeErr)
	}
	if written != entry.Size {
		return "", invalidBuildArgument("build context file size does not match metadata")
	}
	digest := "sha256:" + fmt.Sprintf("%x", hasher.Sum(nil))
	if digest != entry.Digest {
		return "", invalidBuildArgument("build context file digest does not match metadata")
	}
	cleanup = false
	return name, nil
}

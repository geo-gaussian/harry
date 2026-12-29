package ops

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func TestBuildManifestDecodeAndContextReaderValidation(t *testing.T) {
	if _, err := decodeBuildManifest(nil); errorCodeOf(err) != protocol.CodeBadFrame {
		t.Fatalf("nil manifest = %v", err)
	}
	if _, err := decodeBuildManifest(failingReader{}); err == nil {
		t.Fatal("manifest reader error ignored")
	}
	_, err := decodeBuildManifest(bytes.NewReader(make([]byte, maxBuildManifestBytes+1)))
	if errorCodeOf(err) != protocol.CodeTooLarge {
		t.Fatalf("oversize manifest = %v", err)
	}
	for _, tc := range []struct {
		raw  string
		code protocol.ErrorCode
	}{
		{"{", protocol.CodeBadJSON},
		{`{"extra":true}`, protocol.CodeUnknownField},
		{`{} {}`, protocol.CodeInvalidArgument},
	} {
		if _, err := decodeBuildManifest(strings.NewReader(tc.raw)); errorCodeOf(err) != tc.code {
			t.Fatalf("manifest %q error = %v, want %s", tc.raw, err, tc.code)
		}
	}
	if _, err := decodeBuildManifest(strings.NewReader(`{"sources":[]}`)); err != nil {
		t.Fatalf("valid manifest error = %v", err)
	}
	stream := &buildFakeStream{data: map[uint32][]byte{}}
	_, err = newStreamBuildContextReader(helper.BuildApplyManifest{}, nil, t.TempDir())
	if errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("nil stream reader = %v", err)
	}
	validFile := helper.BuildApplyEntry{
		Path: "file", Type: string(build.EntryFile), Mode: 0o644, Size: 1,
		Digest: buildDigest([]byte("x")), FileID: 1,
	}
	manifest := helper.BuildApplyManifest{Sources: []helper.BuildApplySource{{
		Source: "src", Entries: []helper.BuildApplyEntry{
			validFile,
			{Path: "dir", Type: string(build.EntryDir), Mode: 0o755},
			{Path: "link", Type: string(build.EntrySymlink), Mode: 0o777, LinkTarget: "file"},
			validFile,
		},
	}}}
	reader, err := newStreamBuildContextReader(manifest, stream, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entries, err := reader.Resolve([]string{"src"}, nil)
	if err != nil || len(entries) != 4 {
		t.Fatalf("Resolve = %+v, %v", entries, err)
	}
	if _, err := reader.Resolve([]string{"missing"}, nil); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("missing source = %v", err)
	}
	if _, err := reader.Open(entries[1]); err == nil {
		t.Fatal("non-file Open succeeded")
	}
	if _, err := reader.Open(build.ContextEntry{
		Path: "other", Type: build.EntryFile, Mode: 0o644, Size: 1,
		Digest: buildDigest([]byte("x")),
	}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("unstreamed Open = %v", err)
	}

	invalidEntries := []helper.BuildApplyEntry{
		{Path: "", Type: string(build.EntryDir)},
		{Path: "/abs", Type: string(build.EntryDir)},
		{Path: "a/../b", Type: string(build.EntryDir)},
		{Path: "../escape", Type: string(build.EntryDir)},
		{Path: "a\nb", Type: string(build.EntryDir)},
		{Path: ".", Type: string(build.EntryFile), Size: 1, Digest: buildDigest([]byte("x")), FileID: 1},
		{Path: "file", Type: string(build.EntryFile), Mode: 0o644, Size: -1,
			Digest: buildDigest([]byte("x")), FileID: 1},
		{Path: "file", Type: string(build.EntryFile), Mode: 0o10000, Size: 1,
			Digest: buildDigest([]byte("x")), FileID: 1},
		{Path: "file", Type: string(build.EntryFile), Mode: 0o644, Size: 1, Digest: "bad", FileID: 1},
		{Path: "file", Type: string(build.EntryFile), Mode: 0o644, Size: 1,
			Digest: buildDigest([]byte("x")), FileID: 0},
		{Path: "file", Type: string(build.EntryFile), Mode: 0o644, Size: 1,
			Digest: buildDigest([]byte("x")), FileID: maxBuildContextFileID + 1},
		{Path: "dir", Type: string(build.EntryDir), FileID: 1},
		{Path: "link", Type: string(build.EntrySymlink), LinkTarget: ""},
		{Path: "link", Type: string(build.EntrySymlink), LinkTarget: "/abs"},
		{Path: "link", Type: string(build.EntrySymlink), LinkTarget: "../escape"},
		{Path: "link", Type: string(build.EntrySymlink), LinkTarget: "a\nb"},
		{Path: "link", Type: string(build.EntrySymlink), Size: 1, LinkTarget: "file"},
		{Path: "link", Type: string(build.EntrySymlink), Digest: "x", LinkTarget: "file"},
		{Path: "link", Type: string(build.EntrySymlink), LinkTarget: "file", FileID: 1},
		{Path: "x", Type: "unknown"},
	}
	for _, entry := range invalidEntries {
		if _, err := newStreamBuildContextReader(helper.BuildApplyManifest{
			Sources: []helper.BuildApplySource{{Source: "s", Entries: []helper.BuildApplyEntry{entry}}},
		}, stream, t.TempDir()); err == nil {
			t.Fatalf("invalid entry %+v accepted", entry)
		}
	}
	for _, entries := range [][]helper.BuildApplyEntry{
		{validFile, {Path: "file", Type: string(build.EntryFile), Mode: 0o644, Size: 1,
			Digest: buildDigest([]byte("x")), FileID: 2}},
		{validFile, {Path: "other", Type: string(build.EntryFile), Mode: 0o644, Size: 1,
			Digest: buildDigest([]byte("x")), FileID: 1}},
	} {
		if _, err := newStreamBuildContextReader(helper.BuildApplyManifest{
			Sources: []helper.BuildApplySource{{Source: "s", Entries: entries}},
		}, stream, t.TempDir()); errorCodeOf(err) != protocol.CodeInvalidArgument {
			t.Fatalf("conflicting entries error = %v", err)
		}
	}
}

type fakeBuildTempFile struct {
	bytes.Buffer
	name     string
	closeErr error
}

func (f *fakeBuildTempFile) Name() string { return f.name }
func (f *fakeBuildTempFile) Close() error { return f.closeErr }

func TestBuildContextReaderOpenAndFetchErrors(t *testing.T) {
	content := []byte("data")
	entry := helper.BuildApplyEntry{
		Path: "file", Type: string(build.EntryFile), Mode: 0o644,
		Size: int64(len(content)), Digest: buildDigest(content), FileID: 1,
	}
	manifest := helper.BuildApplyManifest{
		Sources: []helper.BuildApplySource{{Source: "src", Entries: []helper.BuildApplyEntry{entry}}},
	}
	stream := &buildFakeStream{data: map[uint32][]byte{
		buildManifestStream: mustBuildJSON(t, manifest), 2: content,
	}}
	cacheDir := t.TempDir()
	reader, err := newStreamBuildContextReader(manifest, stream, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := reader.Resolve([]string{"src"}, nil)
	first, err := reader.Open(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := io.ReadAll(first); string(data) != "data" {
		t.Fatalf("read = %q", data)
	}
	_ = first.Close()
	second, err := reader.Open(entries[0])
	if err != nil {
		t.Fatalf("cached open = %v", err)
	}
	_ = second.Close()

	oldCreate := createBuildContextTemp
	t.Cleanup(func() { createBuildContextTemp = oldCreate })
	createBuildContextTemp = func(string, string) (buildContextTempFile, error) {
		return nil, errors.New("create failed")
	}
	failingReader, _ := newStreamBuildContextReader(manifest, &buildFakeStream{data: map[uint32][]byte{
		buildManifestStream: mustBuildJSON(t, manifest), 2: content,
	}}, cacheDir)
	failEntries, _ := failingReader.Resolve([]string{"src"}, nil)
	if _, err := failingReader.Open(failEntries[0]); err == nil ||
		!strings.Contains(err.Error(), "create failed") {
		t.Fatalf("create temp error = %v", err)
	}
	createBuildContextTemp = func(string, string) (buildContextTempFile, error) {
		return &fakeBuildTempFile{name: filepath.Join(cacheDir, "unused"), closeErr: errors.New("close")}, nil
	}
	closeReader, _ := newStreamBuildContextReader(manifest, &buildFakeStream{
		data: map[uint32][]byte{buildManifestStream: mustBuildJSON(t, manifest), 2: content},
	}, cacheDir)
	closeEntries, _ := closeReader.Resolve([]string{"src"}, nil)
	if _, err := closeReader.Open(closeEntries[0]); err == nil ||
		!strings.Contains(err.Error(), "close") {
		t.Fatalf("close error = %v", err)
	}
	createBuildContextTemp = oldCreate

	badStreams := []io.Reader{
		failingReaderForBuild{},
		strings.NewReader("short"),
		strings.NewReader("toolong"),
		strings.NewReader("diff"),
	}
	for index, input := range badStreams {
		local, _ := newStreamBuildContextReader(manifest, &buildFakeStream{
			extra: map[uint32]io.Reader{2: input},
		}, cacheDir)
		localEntries, _ := local.Resolve([]string{"src"}, nil)
		if _, err := local.Open(localEntries[0]); err == nil {
			t.Fatalf("bad stream %d accepted", index)
		}
	}
	cachedPath := reader.cached[1]
	if err := os.Remove(cachedPath); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Open(entries[0]); err == nil {
		t.Fatal("missing cached file accepted")
	}
}

type failingReaderForBuild struct{}

func (failingReaderForBuild) Read([]byte) (int, error) { return 0, errors.New("stream read") }

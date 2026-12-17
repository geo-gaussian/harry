package build

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

type fakeInfo struct {
	name string
	mode os.FileMode
	size int64
	dir  bool
}

func (i fakeInfo) Name() string       { return i.name }
func (i fakeInfo) Size() int64        { return i.size }
func (i fakeInfo) Mode() os.FileMode  { return i.mode }
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) IsDir() bool        { return i.dir }
func (i fakeInfo) Sys() any           { return nil }

type failingReader struct {
	data     []byte
	readErr  error
	closeErr error
}

func (r *failingReader) Read(buffer []byte) (int, error) {
	if len(r.data) > 0 {
		count := copy(buffer, r.data)
		r.data = r.data[count:]
		return count, nil
	}
	if r.readErr != nil {
		return 0, r.readErr
	}
	return 0, io.EOF
}
func (r *failingReader) Close() error { return r.closeErr }

func TestNewContextReaderValidation(t *testing.T) {
	root := t.TempDir()
	reader, err := NewContextReader(root, jailfile.ModeDocker)
	if err != nil || reader.root != root || reader.mode != jailfile.ModeDocker || reader.ops == nil {
		t.Fatalf("NewContextReader = %+v, %v", reader, err)
	}
	for _, testCase := range []struct {
		root string
		mode jailfile.Mode
	}{
		{root: "", mode: jailfile.ModeDocker},
		{root: root, mode: "bad"},
	} {
		if _, err := NewContextReader(testCase.root, testCase.mode); err == nil {
			t.Errorf("NewContextReader(%q, %q) returned no error", testCase.root, testCase.mode)
		}
	}
}

func TestResolveContextTreeAndDigest(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "app", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "file.txt"), []byte("hello"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "sub", "skip.tmp"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "top.txt"), []byte("top"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, err := NewContextReader(root, jailfile.ModeDocker)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := reader.Resolve([]string{"app", "top.txt"}, []string{"*.tmp"})
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	paths := make([]string, len(entries))
	for index, entry := range entries {
		paths[index] = entry.Path
		if entry.Path == "app/file.txt" && (entry.Type != EntryFile || entry.Mode != 0o640 ||
			entry.Size != 5 || !strings.HasPrefix(entry.Digest, "sha256:")) {
			t.Errorf("file entry = %+v", entry)
		}
	}
	wantPaths := []string{"app", "app/file.txt", "app/sub", "top.txt"}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Errorf("paths = %v, want %v", paths, wantPaths)
	}
	if entries[0].Type != EntryDir || !strings.Contains(entries[0].Digest, "") && entries[0].Digest != "" {
		t.Errorf("dir entry = %+v", entries[0])
	}
	digest := ContentDigest(entries)
	reversed := append([]ContextEntry(nil), entries...)
	for left, right := 0, len(reversed)-1; left < right; left, right = left+1, right-1 {
		reversed[left], reversed[right] = reversed[right], reversed[left]
	}
	if ContentDigest(reversed) != digest || RawDigest([]byte("x")) == RawDigest([]byte("y")) {
		t.Error("digest is not deterministic")
	}
	changed := append([]ContextEntry(nil), entries...)
	changed[0].Mode = 0o700
	if ContentDigest(changed) == digest {
		t.Error("digest ignored a mode change")
	}
	changed = append([]ContextEntry(nil), entries...)
	changed[1].LinkTarget = "other"
	if ContentDigest(changed) == digest {
		t.Error("digest ignored a link target change")
	}
}

func TestResolveExcludesAndPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "skip.bin"), []byte("skip"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(root, jailfile.ModeDocker)
	entries, err := reader.Resolve([]string{"/dir/../dir", "."}, []string{"skip.bin", "dir/"})
	if err != nil {
		t.Fatalf("Resolve excluded error: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "." || entries[0].Type != EntryDir {
		t.Errorf("excluded entries = %+v", entries)
	}
	entries, err = reader.Resolve([]string{"../skip.bin"}, nil)
	if err != nil || len(entries) != 1 || entries[0].Path != "skip.bin" {
		t.Errorf("Docker normalization = %+v, %v", entries, err)
	}
	entries, err = reader.Resolve([]string{"skip.bin"}, []string{"skip.bin"})
	if err != nil || len(entries) != 0 {
		t.Errorf("excluded explicit source = %+v, %v", entries, err)
	}
	bsd, _ := NewContextReader(root, jailfile.ModeBSD)
	for _, source := range []string{"/abs", "../up", "a/../b"} {
		if _, err := bsd.Resolve([]string{source}, nil); err == nil || !strings.Contains(err.Error(), "BSD") {
			t.Errorf("BSD Resolve(%q) error = %v", source, err)
		}
	}
	for _, testCase := range []struct {
		name    string
		sources []string
		exclude []string
		want    string
	}{
		{name: "no sources", want: "source"},
		{name: "empty source", sources: []string{""}, want: "empty"},
		{name: "nul source", sources: []string{"a\x00b"}, want: "NUL"},
		{name: "bad exclude", sources: []string{"."}, exclude: []string{"["}, want: "pattern"},
		{name: "missing", sources: []string{"missing"}, want: "reading context path"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := reader.Resolve(testCase.sources, testCase.exclude); err == nil ||
				!strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("Resolve error = %v, want %q", err, testCase.want)
			}
		})
	}
}

func TestContextSymlinksAndSpecialFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires Unix permissions")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "target"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../target", filepath.Join(root, "dir", "relative-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside", filepath.Join(root, "dir", "escape-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/absolute", filepath.Join(root, "dir", "absolute-link")); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(root, jailfile.ModeDocker)
	entries, err := reader.Resolve([]string{"dir/relative-link"}, nil)
	if err != nil || len(entries) != 1 || entries[0].Type != EntrySymlink || entries[0].LinkTarget != "../target" {
		t.Fatalf("relative symlink = %+v, %v", entries, err)
	}
	for _, source := range []string{"dir/escape-link", "dir/absolute-link"} {
		if _, err := reader.Resolve([]string{source}, nil); err == nil || !strings.Contains(err.Error(), "context symlink") {
			t.Errorf("Resolve(%q) error = %v", source, err)
		}
	}

	// Inject special-file and operation failure branches.
	ops := defaultFileOps()
	ops.lstat = func(string) (os.FileInfo, error) { return fakeInfo{name: "fifo", mode: os.ModeNamedPipe}, nil }
	special := &DirectoryReader{root: root, mode: jailfile.ModeDocker, ops: ops}
	if _, err := special.Resolve([]string{"fifo"}, nil); err == nil || !strings.Contains(err.Error(), "special file") {
		t.Errorf("special file error = %v", err)
	}
	ops = defaultFileOps()
	ops.lstat = func(string) (os.FileInfo, error) {
		return fakeInfo{name: "link", mode: os.ModeSymlink}, nil
	}
	ops.readLink = func(string) (string, error) { return "", errors.New("readlink") }
	broken := &DirectoryReader{root: root, mode: jailfile.ModeDocker, ops: ops}
	if _, err := broken.Resolve([]string{"link"}, nil); err == nil || !strings.Contains(err.Error(), "readlink") {
		t.Errorf("readlink error = %v", err)
	}
	if err := validateContextLink(filepath.Join(root, "link"), "", root); err == nil {
		t.Error("empty symlink target accepted")
	}

	// Real directory entry causes readDir error on injected ops.
	ops = defaultFileOps()
	ops.readDir = func(string) ([]os.DirEntry, error) { return nil, errors.New("readdir") }
	badDir := &DirectoryReader{root: root, mode: jailfile.ModeDocker, ops: ops}
	if _, err := badDir.Resolve([]string{"dir"}, nil); err == nil || !strings.Contains(err.Error(), "readdir") {
		t.Errorf("readDir error = %v", err)
	}
}

func TestContextFileAndOpenErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(root, jailfile.ModeDocker)
	entries, err := reader.Resolve([]string{"file"}, nil)
	if err != nil || len(entries) != 1 {
		t.Fatalf("Resolve = %+v, %v", entries, err)
	}
	file, err := reader.Open(entries[0])
	if err != nil {
		t.Fatalf("Open error: %v", err)
	}
	data, _ := io.ReadAll(file)
	_ = file.Close()
	if string(data) != "data" {
		t.Errorf("Open read = %q", data)
	}
	if _, err := reader.Open(ContextEntry{Path: "file", Type: EntryDir}); err == nil {
		t.Error("Open accepted a directory")
	}
	if _, err := reader.Open(ContextEntry{Path: "../file", Type: EntryFile}); err == nil {
		t.Error("Open accepted an unsafe path")
	}
	// Nil ops fall back to defaults for Resolve and Open.
	fallback := &DirectoryReader{root: root, mode: jailfile.ModeDocker}
	if entries, err := fallback.Resolve([]string{"file"}, nil); err != nil || len(entries) != 1 {
		t.Fatalf("fallback Resolve = %+v, %v", entries, err)
	}
	if _, err := fallback.Open(entries[0]); err != nil {
		t.Fatalf("fallback Open error: %v", err)
	}

	ops := defaultFileOps()
	ops.lstat = func(string) (os.FileInfo, error) { return nil, errors.New("lstat") }
	failing := &DirectoryReader{root: root, mode: jailfile.ModeDocker, ops: ops}
	if _, err := failing.Resolve([]string{"file"}, nil); err == nil || !strings.Contains(err.Error(), "lstat") {
		t.Errorf("lstat error = %v", err)
	}
	ops = defaultFileOps()
	ops.open = func(string) (io.ReadCloser, error) { return nil, errors.New("open") }
	failing = &DirectoryReader{root: root, mode: jailfile.ModeDocker, ops: ops}
	if _, err := failing.Resolve([]string{"file"}, nil); err == nil || !strings.Contains(err.Error(), "open") {
		t.Errorf("open error = %v", err)
	}
	ops = defaultFileOps()
	ops.open = func(string) (io.ReadCloser, error) {
		return &failingReader{readErr: errors.New("read")}, nil
	}
	failing = &DirectoryReader{root: root, mode: jailfile.ModeDocker, ops: ops}
	if _, err := failing.Resolve([]string{"file"}, nil); err == nil || !strings.Contains(err.Error(), "read") {
		t.Errorf("read error = %v", err)
	}
	ops.open = func(string) (io.ReadCloser, error) {
		return &failingReader{closeErr: errors.New("close")}, nil
	}
	failing = &DirectoryReader{root: root, mode: jailfile.ModeDocker, ops: ops}
	if _, err := failing.Resolve([]string{"file"}, nil); err == nil || !strings.Contains(err.Error(), "close") {
		t.Errorf("close error = %v", err)
	}
	if got := unixMode(os.ModeSetuid | os.ModeSetgid | os.ModeSticky | 0o755); got != 0o7755 {
		t.Errorf("unixMode = %o, want 7755", got)
	}
}

func TestContextAdditionalFailures(t *testing.T) {
	root := t.TempDir()
	reader, _ := NewContextReader(root, jailfile.ModeDocker)
	entries, err := reader.Resolve([]string{".."}, nil)
	if err != nil || len(entries) != 1 || entries[0].Path != "." || entries[0].Type != EntryDir {
		t.Errorf("Docker parent normalization = %+v, %v", entries, err)
	}
	if err := os.Mkdir(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("../../escape", filepath.Join(root, "nested", "bad")); err != nil {
			t.Fatal(err)
		}
		if _, err := reader.Resolve([]string{"."}, nil); err == nil ||
			!strings.Contains(err.Error(), "context symlink") {
			t.Errorf("nested symlink error = %v", err)
		}
	}
}

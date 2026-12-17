package build

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

type fakeContextReader struct {
	bySource map[string][]ContextEntry
	err      error
	openErr  error
	open     func(ContextEntry) (io.ReadCloser, error)
	data     map[string]string
}

func (f *fakeContextReader) Resolve(sources, _ []string) ([]ContextEntry, error) {
	if f.err != nil {
		return nil, f.err
	}
	entries := make([]ContextEntry, 0)
	for _, source := range sources {
		entries = append(entries, f.bySource[source]...)
	}
	return entries, nil
}

func (f *fakeContextReader) Open(entry ContextEntry) (io.ReadCloser, error) {
	if f.open != nil {
		return f.open(entry)
	}
	if f.openErr != nil {
		return nil, f.openErr
	}
	return io.NopCloser(strings.NewReader(f.data[entry.Path])), nil
}

type failingCloseReader struct {
	data []byte
	err  error
}

func (r *failingCloseReader) Read(buffer []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	count := copy(buffer, r.data)
	r.data = r.data[count:]
	return count, nil
}
func (r *failingCloseReader) Close() error { return r.err }

func fileEntry(path, content string, mode uint32) ContextEntry {
	sum := sha256.Sum256([]byte(content))
	return ContextEntry{
		Path: path, Type: EntryFile, Mode: mode, Size: int64(len(content)),
		Digest: "sha256:" + hex.EncodeToString(sum[:]),
	}
}

type fakeArchiveHandler struct {
	kind        ArchiveKind
	detectErr   error
	validateErr error
	extractErr  error
	extracted   []string
}

func (h *fakeArchiveHandler) Detect(io.Reader) (ArchiveKind, error) {
	return h.kind, h.detectErr
}
func (h *fakeArchiveHandler) Validate(io.Reader, ExtractOptions) error { return h.validateErr }
func (h *fakeArchiveHandler) Extract(_ context.Context, _ io.Reader, destination string, _ ExtractOptions) error {
	h.extracted = append(h.extracted, destination)
	return h.extractErr
}

func TestApplyCopyContextTree(t *testing.T) {
	contextRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(contextRoot, "app", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "app", "main.txt"), []byte("main"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "app", "sub", "skip.tmp"), []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("main.txt", filepath.Join(contextRoot, "app", "link")); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := NewContextReader(contextRoot, jailfile.ModeDocker)
	if err != nil {
		t.Fatal(err)
	}
	passwd := []byte("app:x:1000:1001::/app:/bin/sh\n")
	group := []byte("staff:x:1000:\n")
	var owners []ownershipRecord
	options := ApplyOptions{
		Mode: jailfile.ModeDocker, Profile: jailfile.ProfileFor(jailfile.ModeDocker),
		DestinationRoot: t.TempDir(), Passwd: passwd, Group: group,
		ops: ownerTrackingOps(&owners),
	}
	instruction := jailfile.Instruction{
		Kind: "COPY", Args: []string{"app", "/app"},
		Modifiers: jailfile.Modifiers{Chown: "app:staff", Chmod: "u+x", Exclude: []string{"*.tmp"}},
	}
	result, err := ApplyCopy(context.Background(), reader, instruction, options)
	if err != nil {
		t.Fatalf("ApplyCopy error: %v", err)
	}
	entries, err := reader.Resolve([]string{"app"}, []string{"*.tmp"})
	if err != nil || result.Digest != ContentDigest(entries) {
		t.Errorf("result digest = %q, want %q (err %v)", result.Digest, ContentDigest(entries), err)
	}
	data, err := os.ReadFile(filepath.Join(options.DestinationRoot, "app", "main.txt"))
	if err != nil || string(data) != "main" {
		t.Fatalf("copied file = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(options.DestinationRoot, "app", "sub", "skip.tmp")); !os.IsNotExist(err) {
		t.Errorf("excluded file was copied: %v", err)
	}
	info, err := os.Lstat(filepath.Join(options.DestinationRoot, "app", "main.txt"))
	if err != nil || info.Mode().Perm() != 0o740 {
		t.Errorf("copied mode = %v, %v", info, err)
	}
	if runtime.GOOS != "windows" {
		link, err := os.Readlink(filepath.Join(options.DestinationRoot, "app", "link"))
		if err != nil || link != "main.txt" {
			t.Errorf("copied symlink = %q, %v", link, err)
		}
	}
	foundOwner := false
	for _, record := range owners {
		if strings.HasSuffix(record.path, "main.txt") && record.uid == 1000 && record.gid == 1000 {
			foundOwner = true
		}
	}
	if !foundOwner {
		t.Errorf("owners = %+v, want 1000:1000 on main.txt", owners)
	}

	// Changing an excluded file does not change the digest.
	firstDigest := result.Digest
	if err := os.WriteFile(filepath.Join(contextRoot, "app", "sub", "skip.tmp"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	options.DestinationRoot = t.TempDir()
	second, err := ApplyCopy(context.Background(), reader, instruction, options)
	if err != nil || second.Digest != firstDigest {
		t.Errorf("excluded file changed digest: %q vs %q (err %v)", second.Digest, firstDigest, err)
	}
}

func TestApplyCopySingleAndMultipleSources(t *testing.T) {
	contextRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(contextRoot, "one.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "two.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(contextRoot, "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "tree", "inner"), []byte("inner"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(contextRoot, jailfile.ModeDocker)
	root := t.TempDir()
	options := ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: root, ops: ownerTrackingOps(new([]ownershipRecord))}
	options.Warnings = new([]string)
	// Single file to a file path.
	result, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"one.txt", "/out"}}, options)
	if err != nil || result.Warnings == nil && options.Warnings == nil {
		t.Fatalf("single ApplyCopy error: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "out")); string(data) != "one" {
		t.Errorf("single file content = %q", data)
	}
	// Single file into an existing directory uses its basename.
	if err := os.Mkdir(filepath.Join(root, "existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"one.txt", "/existing"}}, options); err != nil {
		t.Fatalf("existing dir copy error: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "existing", "one.txt")); string(data) != "one" {
		t.Errorf("existing dir file = %q", data)
	}
	// Multiple sources copy basenames into a destination directory.
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"one.txt", "two.txt", "/multi"}}, options); err != nil {
		t.Fatalf("multi copy error: %v", err)
	}
	for _, name := range []string{"one.txt", "two.txt"} {
		if _, err := os.Stat(filepath.Join(root, "multi", name)); err != nil {
			t.Errorf("multi destination missing %s: %v", name, err)
		}
	}
	// Directory copy into an existing file replaces it with a directory.
	if err := os.WriteFile(filepath.Join(root, "replace"), []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"tree", "/replace"}}, options); err != nil {
		t.Fatalf("replace dir copy error: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "replace", "inner")); err != nil || string(data) != "inner" {
		t.Errorf("replaced dir content = %q, %v", data, err)
	}
	// Excluded explicit source succeeds without creating the destination.
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{
		Kind: "COPY", Args: []string{"one.txt", "/excluded"},
		Modifiers: jailfile.Modifiers{Exclude: []string{"one.txt"}},
	}, options); err != nil {
		t.Fatalf("excluded source error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "excluded")); !os.IsNotExist(err) {
		t.Errorf("excluded source created destination: %v", err)
	}
}

func TestApplyCopyDestinationSafety(t *testing.T) {
	contextRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(contextRoot, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(contextRoot, jailfile.ModeDocker)
	root := t.TempDir()
	options := ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: root, ops: ownerTrackingOps(new([]ownershipRecord))}
	outside := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/link/out"}}, options); err == nil ||
			!strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("symlink parent error = %v", err)
		}
		if _, err := os.Stat(filepath.Join(outside, "out")); !os.IsNotExist(err) {
			t.Error("copy followed a destination symlink")
		}
	}
	if err := os.WriteFile(filepath.Join(root, "parent"), []byte("p"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/parent/out"}}, options); err == nil ||
		!strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("file parent error = %v", err)
	}
}

func TestApplyCopyProfilesAndFakeReader(t *testing.T) {
	root := t.TempDir()
	reader := &fakeContextReader{
		bySource: map[string][]ContextEntry{
			"src": {
				{Path: "src", Type: EntryDir, Mode: 0o755},
				fileEntry("src/special", "data", 0o4755),
				{Path: "src/link", Type: EntrySymlink, Mode: 0o777, LinkTarget: "special"},
			},
		},
		data: map[string]string{"src/special": "data"},
	}
	var owners []ownershipRecord
	warnings := make([]string, 0)
	result, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"src", "/out"}}, ApplyOptions{
		Mode: jailfile.ModeBSD, Profile: jailfile.ProfileFor(jailfile.ModeBSD),
		DestinationRoot: root, Warnings: &warnings, ops: ownerTrackingOps(&owners),
	})
	if err != nil {
		t.Fatalf("BSD fake copy error: %v", err)
	}
	if len(result.Warnings) == 0 || len(warnings) == 0 || !strings.Contains(strings.Join(warnings, " "), "stripped implicit") {
		t.Errorf("BSD warnings = %v / %v", result.Warnings, warnings)
	}
	if info, _ := os.Lstat(filepath.Join(root, "out", "special")); info.Mode()&os.ModeSetuid != 0 {
		t.Errorf("BSD setuid not stripped: %v", info.Mode())
	}
}

func TestApplyCopyErrors(t *testing.T) {
	contextRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(contextRoot, "file"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(contextRoot, jailfile.ModeDocker)
	root := t.TempDir()
	base := ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: root, ops: ownerTrackingOps(new([]ownershipRecord))}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ApplyCopy(cancelled, reader, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, base); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v", err)
	}
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "ADD", Args: []string{"file", "/out"}}, base); err == nil {
		t.Error("ApplyCopy accepted ADD")
	}
	cases := []struct {
		name        string
		instruction jailfile.Instruction
		options     ApplyOptions
		contains    string
	}{
		{name: "too few args", instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"file"}}, options: base, contains: "at least one source"},
		{name: "bad chmod", instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}, Modifiers: jailfile.Modifiers{Chmod: "bad"}}, options: base, contains: "chmod"},
		{name: "bad exclude", instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}, Modifiers: jailfile.Modifiers{Exclude: []string{"["}}}, options: base, contains: "exclude"},
		{name: "unknown chown", instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}, Modifiers: jailfile.Modifiers{Chown: "missing"}}, options: base, contains: "chown"},
		{name: "missing root", instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, options: ApplyOptions{Mode: jailfile.ModeDocker}, contains: "empty"},
		{name: "relative dest", instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"file", "out"}}, options: base, contains: "absolute"},
		{name: "missing source", instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"missing", "/out"}}, options: base, contains: "reading context path"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := ApplyCopy(context.Background(), reader, testCase.instruction, testCase.options); err == nil ||
				!strings.Contains(err.Error(), testCase.contains) {
				t.Fatalf("ApplyCopy error = %v, want %q", err, testCase.contains)
			}
		})
	}
	// Missing destination root directory.
	missingDest := ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: filepath.Join(root, "missing-root")}
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, missingDest); err == nil {
		t.Error("missing destination root accepted")
	}
	// Fake reader branches.
	fake := &fakeContextReader{bySource: map[string][]ContextEntry{"file": {fileEntry("file", "data", 0o644)}}, err: errors.New("resolve")}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, base); err == nil {
		t.Error("resolve error ignored")
	}
	fake.err = nil
	fake.bySource["file"] = []ContextEntry{fileEntry("other", "data", 0o644)}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, base); err == nil {
		t.Error("missing root entry accepted")
	}
	fake.bySource["file"] = []ContextEntry{{Path: "file", Type: "weird"}}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, base); err == nil {
		t.Error("unsupported entry type accepted")
	}
	fake.bySource["file"] = []ContextEntry{fileEntry("file", "data", 0o644)}
	fake.open = func(ContextEntry) (io.ReadCloser, error) { return nil, errors.New("open") }
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, base); err == nil {
		t.Error("open error ignored")
	}
	fake.open = func(ContextEntry) (io.ReadCloser, error) {
		return &failingReader{data: []byte("data"), readErr: errors.New("read")}, nil
	}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, base); err == nil {
		t.Error("read error ignored")
	}
	fake.open = func(ContextEntry) (io.ReadCloser, error) {
		return &failingCloseReader{data: []byte("data"), err: errors.New("close")}, nil
	}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"file", "/out"}}, base); err == nil ||
		!strings.Contains(err.Error(), "close") {
		t.Errorf("close error = %v", err)
	}
	// Directory tree invalid/escaping child entries.
	fake.bySource["tree"] = []ContextEntry{
		{Path: "tree", Type: EntryDir, Mode: 0o755},
		{Path: "tree/../../escape", Type: EntryFile, Mode: 0o644},
	}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"tree", "/tree"}}, base); err == nil ||
		!strings.Contains(err.Error(), "escapes") {
		t.Errorf("tree escape error = %v", err)
	}
	fake.bySource["badroot"] = []ContextEntry{
		{Path: "badroot", Type: EntryDir, Mode: 0o755},
		{Path: "badroot", Type: EntryFile, Mode: 0o644},
	}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"badroot", "/bad"}}, base); err == nil {
		t.Error("invalid root entry accepted")
	}
}

func TestApplyAddFormatsAndModifiers(t *testing.T) {
	contextRoot := t.TempDir()
	tarData := makeTar(t, tarSpec{name: "dir", typeflag: tar.TypeDir, mode: 0o755},
		tarSpec{name: "dir/file.txt", body: "tar", mode: 0o644, uid: 1, gid: 2})
	if err := os.WriteFile(filepath.Join(contextRoot, "plain.txt"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "archive.tar"), tarData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "archive.tgz"), gzipData(t, tarData), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "archive.tbz"), bzip2Tar(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "archive.xz"), []byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(contextRoot, "treedir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "treedir", "nested.tar"), tarData, 0o644); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(contextRoot, jailfile.ModeDocker)
	root := t.TempDir()
	var owners []ownershipRecord
	warnings := make([]string, 0)
	options := ApplyOptions{
		Mode: jailfile.ModeDocker, DestinationRoot: root, ops: ownerTrackingOps(&owners),
		Warnings: &warnings,
	}
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{Kind: "ADD", Args: []string{"plain.txt", "/plain"}}, options); err != nil {
		t.Fatalf("plain ADD error: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "plain")); string(data) != "plain" {
		t.Errorf("plain ADD data = %q", data)
	}
	result, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{
		Kind: "ADD", Args: []string{"archive.tar", "/unpack"},
		Modifiers: jailfile.Modifiers{Chown: "7:8", Chmod: "755"},
	}, options)
	if err != nil || result.Digest == "" {
		t.Fatalf("tar ADD error: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "unpack", "dir", "file.txt")); string(data) != "tar" {
		t.Errorf("tar extracted data = %q", data)
	}
	foundExplicit := false
	for _, record := range owners {
		if strings.HasSuffix(record.path, "file.txt") && record.uid == 7 && record.gid == 8 {
			foundExplicit = true
		}
	}
	if !foundExplicit {
		t.Errorf("explicit chown not applied: %+v", owners)
	}
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{Kind: "ADD", Args: []string{"archive.tgz", "/gzip"}}, options); err != nil {
		t.Fatalf("gzip ADD error: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "gzip", "dir", "file.txt")); string(data) != "tar" {
		t.Errorf("gzip extracted data = %q", data)
	}
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{Kind: "ADD", Args: []string{"archive.tbz", "/bzip"}}, options); err != nil {
		t.Fatalf("bzip2 ADD error: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "bzip", "hello.txt")); string(data) != "hi\n" {
		t.Errorf("bzip2 extracted data = %q", data)
	}
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{Kind: "ADD", Args: []string{"treedir", "/tree"}}, options); err != nil {
		t.Fatalf("directory ADD error: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "tree", "nested.tar")); string(data) != string(tarData) {
		t.Error("directory ADD transformed a nested tar file")
	}
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{Kind: "ADD", Args: []string{"archive.xz", "/xz"}}, options); err == nil ||
		!strings.Contains(err.Error(), "Phase 6") {
		t.Errorf("xz ADD error = %v", err)
	}
	// Multiple ADD sources merge into one destination directory.
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{
		Kind: "ADD", Args: []string{"plain.txt", "archive.tar", "/multi"},
	}, options); err != nil {
		t.Fatalf("multiple ADD error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "multi", "plain.txt")); err != nil {
		t.Errorf("multiple ADD plain missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "multi", "dir", "file.txt")); err != nil {
		t.Errorf("multiple ADD archive missing: %v", err)
	}
}

func TestApplyAddErrorsAndHandlerBranches(t *testing.T) {
	contextRoot := t.TempDir()
	tarData := makeTar(t, tarSpec{name: "file", body: "data"})
	if err := os.WriteFile(filepath.Join(contextRoot, "archive.tar"), tarData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "corrupt.tgz"), []byte{0x1f, 0x8b, 0, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextRoot, "plain"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, _ := NewContextReader(contextRoot, jailfile.ModeDocker)
	root := t.TempDir()
	base := ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: root, ops: ownerTrackingOps(new([]ownershipRecord))}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ApplyAdd(cancelled, reader, jailfile.Instruction{Kind: "ADD", Args: []string{"plain", "/x"}}, base); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ADD error = %v", err)
	}
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{Kind: "COPY", Args: []string{"plain", "/x"}}, base); err == nil {
		t.Error("ApplyAdd accepted COPY")
	}
	if _, err := ApplyAdd(context.Background(), reader, jailfile.Instruction{Kind: "ADD", Args: []string{"corrupt.tgz", "/bad"}}, base); err == nil {
		t.Error("corrupt archive accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "bad")); !os.IsNotExist(err) {
		t.Errorf("failed ADD left destination behind: %v", err)
	}
	// Compressed archive bound and fake handler branches.
	fake := &fakeContextReader{
		bySource: map[string][]ContextEntry{"archive": {fileEntry("archive", "0123456789", 0o644)}},
		data:     map[string]string{"archive": "0123456789"},
	}
	options := base
	options.Bounds = ArchiveBounds{MaxArchiveBytes: 2}
	options.Handler = &fakeArchiveHandler{kind: ArchiveTar}
	if _, err := ApplyAdd(context.Background(), fake, jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, options); err == nil ||
		!strings.Contains(err.Error(), "compressed size") {
		t.Errorf("compressed bound error = %v", err)
	}
	for _, testCase := range []struct {
		name     string
		handler  *fakeArchiveHandler
		contains string
	}{
		{name: "detect", handler: &fakeArchiveHandler{detectErr: errors.New("detect")}, contains: "detect"},
		{name: "validate", handler: &fakeArchiveHandler{kind: ArchiveTar, validateErr: errors.New("validate")}, contains: "validate"},
		{name: "extract", handler: &fakeArchiveHandler{kind: ArchiveTar, extractErr: errors.New("extract")}, contains: "extract"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			opts := base
			opts.Handler = testCase.handler
			opts.DestinationRoot = t.TempDir()
			if _, err := ApplyAdd(context.Background(), fake, jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, opts); err == nil ||
				!strings.Contains(err.Error(), testCase.contains) {
				t.Fatalf("handler error = %v", err)
			}
		})
	}
	// Read/open/close errors for archive input.
	fake.open = func(ContextEntry) (io.ReadCloser, error) { return nil, errors.New("open") }
	if _, err := ApplyAdd(context.Background(), fake, jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}},
		ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: t.TempDir(), Handler: &fakeArchiveHandler{kind: ArchiveTar}}); err == nil {
		t.Error("archive open error ignored")
	}
	fake.open = func(ContextEntry) (io.ReadCloser, error) {
		return &failingReader{readErr: errors.New("read")}, nil
	}
	if _, err := ApplyAdd(context.Background(), fake, jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}},
		ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: t.TempDir(), Handler: &fakeArchiveHandler{kind: ArchiveTar}}); err == nil {
		t.Error("archive read error ignored")
	}
	fake.open = func(ContextEntry) (io.ReadCloser, error) {
		return &failingCloseReader{err: errors.New("close")}, nil
	}
	if _, err := ApplyAdd(context.Background(), fake, jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}},
		ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: t.TempDir(), Handler: &fakeArchiveHandler{kind: ArchiveTar}}); err == nil {
		t.Error("archive close error ignored")
	}
	// ADD directory copy leaves success and warning handling exercised.
	fake.bySource["tree"] = []ContextEntry{{Path: "tree", Type: EntryDir, Mode: 0o755}}
	fake.open = nil
	fake.data = map[string]string{}
	fake.bySource["tree"][0].Mode = 0o755
	opts := base
	opts.DestinationRoot = t.TempDir()
	opts.Warnings = new([]string)
	opts.Handler = &fakeArchiveHandler{kind: ArchiveNone}
	if _, err := ApplyAdd(context.Background(), fake, jailfile.Instruction{Kind: "ADD", Args: []string{"tree", "/tree"}}, opts); err != nil {
		t.Fatalf("empty tree ADD error: %v", err)
	}
}

func TestCopyAdditionalFailureBranches(t *testing.T) {
	// Normalization failure after a fake reader returns entries.
	fake := &fakeContextReader{
		bySource: map[string][]ContextEntry{"../bad": {fileEntry("../bad", "x", 0o644)}},
		data:     map[string]string{"../bad": "x"},
	}
	root := t.TempDir()
	options := ApplyOptions{Mode: jailfile.ModeBSD, DestinationRoot: root, ops: ownerTrackingOps(new([]ownershipRecord))}
	if _, err := ApplyCopy(context.Background(), fake, jailfile.Instruction{Kind: "COPY", Args: []string{"../bad", "/out"}}, options); err == nil {
		t.Error("BSD normalization error was ignored")
	}
	// Archive destination directory failure via an existing destination symlink.
	blocked := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(blocked, "out")); err != nil {
		t.Fatal(err)
	}
	archiveFake := &fakeContextReader{
		bySource: map[string][]ContextEntry{"archive": {fileEntry("archive", "data", 0o644)}},
		data:     map[string]string{"archive": "data"},
	}
	if _, err := ApplyAdd(context.Background(), archiveFake, jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, ApplyOptions{
		Mode: jailfile.ModeDocker, DestinationRoot: blocked, Handler: &fakeArchiveHandler{kind: ArchiveTar},
		ops: ownerTrackingOps(new([]ownershipRecord)),
	}); err == nil {
		t.Error("archive destination failure was ignored")
	}
	// Directory source destination directory failure.
	treeFake := &fakeContextReader{bySource: map[string][]ContextEntry{
		"tree": {{Path: "tree", Type: EntryDir, Mode: 0o755}},
	}}
	if _, err := ApplyCopy(context.Background(), treeFake, jailfile.Instruction{Kind: "COPY", Args: []string{"tree", "/out"}}, ApplyOptions{
		Mode: jailfile.ModeDocker, DestinationRoot: blocked, ops: ownerTrackingOps(new([]ownershipRecord)),
	}); err == nil {
		t.Error("directory destination failure was ignored")
	}
	// Multiple file sources destination directory failure.
	multiFake := &fakeContextReader{bySource: map[string][]ContextEntry{
		"a": {fileEntry("a", "a", 0o644)},
		"b": {fileEntry("b", "b", 0o644)},
	}}
	if _, err := ApplyCopy(context.Background(), multiFake, jailfile.Instruction{Kind: "COPY", Args: []string{"a", "b", "/out"}}, ApplyOptions{
		Mode: jailfile.ModeDocker, DestinationRoot: blocked, ops: ownerTrackingOps(new([]ownershipRecord)),
	}); err == nil {
		t.Error("multiple destination failure was ignored")
	}
	// Child directory conflict with symlink in the tree copy path.
	if runtime.GOOS != "windows" {
		symlinkRoot := t.TempDir()
		if err := os.Mkdir(filepath.Join(symlinkRoot, "out"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("elsewhere", filepath.Join(symlinkRoot, "out", "sub")); err != nil {
			t.Fatal(err)
		}
		childDirFake := &fakeContextReader{bySource: map[string][]ContextEntry{
			"tree": {
				{Path: "tree", Type: EntryDir, Mode: 0o755},
				{Path: "tree/sub", Type: EntryDir, Mode: 0o755},
			},
		}}
		if _, err := ApplyCopy(context.Background(), childDirFake, jailfile.Instruction{Kind: "COPY", Args: []string{"tree", "/out"}}, ApplyOptions{
			Mode: jailfile.ModeDocker, DestinationRoot: symlinkRoot, ops: ownerTrackingOps(new([]ownershipRecord)),
		}); err == nil {
			t.Error("child symlink conflict was ignored")
		}
	}
	// Child file open failure inside a tree.
	childFileFake := &fakeContextReader{
		bySource: map[string][]ContextEntry{
			"tree": {
				{Path: "tree", Type: EntryDir, Mode: 0o755},
				fileEntry("tree/file", "x", 0o644),
			},
		},
		openErr: errors.New("open child"),
	}
	if _, err := ApplyCopy(context.Background(), childFileFake, jailfile.Instruction{Kind: "COPY", Args: []string{"tree", "/tree"}}, ApplyOptions{
		Mode: jailfile.ModeDocker, DestinationRoot: t.TempDir(), ops: ownerTrackingOps(new([]ownershipRecord)),
	}); err == nil {
		t.Error("child open failure was ignored")
	}
	// Directory metadata failure inside a tree.
	metaRoot := t.TempDir()
	metaOps := ownerTrackingOps(new([]ownershipRecord))
	metaOps.chmod = func(path string, _ os.FileMode) error {
		if strings.HasSuffix(path, string(filepath.Separator)+"tree") {
			return errors.New("tree chmod")
		}
		return nil
	}
	metaFake := &fakeContextReader{
		bySource: map[string][]ContextEntry{
			"tree": {
				{Path: "tree", Type: EntryDir, Mode: 0o755},
				fileEntry("tree/file", "x", 0o644),
			},
		},
		data: map[string]string{"tree/file": "x"},
	}
	if _, err := ApplyCopy(context.Background(), metaFake, jailfile.Instruction{Kind: "COPY", Args: []string{"tree", "/tree"}}, ApplyOptions{
		Mode: jailfile.ModeDocker, DestinationRoot: metaRoot, ops: metaOps,
	}); err == nil {
		t.Error("tree metadata failure was ignored")
	}
	// Symlink creation failure for a single source.
	symlinkFake := &fakeContextReader{bySource: map[string][]ContextEntry{
		"link": {{Path: "link", Type: EntrySymlink, Mode: 0o777, LinkTarget: "target"}},
	}}
	symlinkOps := ownerTrackingOps(new([]ownershipRecord))
	symlinkOps.symlink = func(string, string) error { return errors.New("symlink") }
	if _, err := ApplyCopy(context.Background(), symlinkFake, jailfile.Instruction{Kind: "COPY", Args: []string{"link", "/out"}}, ApplyOptions{
		Mode: jailfile.ModeDocker, DestinationRoot: t.TempDir(), ops: symlinkOps,
	}); err == nil {
		t.Error("single symlink failure was ignored")
	}
	// readBoundedContextFile open failure.
	if _, err := readBoundedContextFile(&fakeContextReader{openErr: errors.New("open")},
		fileEntry("archive", "x", 0o644), 10); err == nil {
		t.Error("archive bounded open failure was ignored")
	}
}

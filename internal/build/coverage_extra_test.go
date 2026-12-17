package build

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

func TestAbsolutePathFailureBranches(t *testing.T) {
	old := absolutePath
	absolutePath = func(string) (string, error) { return "", errors.New("abs failed") }
	defer func() { absolutePath = old }()
	if _, err := NewContextReader("relative", jailfile.ModeDocker); err == nil {
		t.Error("NewContextReader accepted an unresolvable relative root")
	}
	if _, err := resolveDestination("relative", "/app"); err == nil {
		t.Error("resolveDestination accepted an unresolvable relative root")
	}
	tarData := makeTar(t, tarSpec{name: "file", body: "x"})
	if err := NewArchiveHandler().Extract(context.Background(), bytes.NewReader(tarData), "relative",
		ExtractOptions{Mode: jailfile.ModeDocker}); err == nil {
		t.Error("Extract accepted an unresolvable relative destination")
	}
	reader := &DirectoryReader{root: t.TempDir(), mode: jailfile.ModeDocker, ops: defaultFileOps()}
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{
		Kind: "COPY", Args: []string{"file", "/out"},
	}, ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: "relative",
		ops: ownerTrackingOps(new([]ownershipRecord))}); err == nil {
		t.Error("ApplyCopy accepted an unresolvable image root")
	}
}

func TestArchiveExtractAdditionalFailures(t *testing.T) {
	handler := NewArchiveHandler()
	options := ExtractOptions{Mode: jailfile.ModeDocker}
	if err := handler.Extract(context.Background(), bytes.NewReader([]byte{0x1f, 0x8b, 0x00, 0x00}),
		t.TempDir(), options); err == nil {
		t.Error("corrupt gzip Extract returned no error")
	}
	// Directory metadata failure.
	dirTar := makeTar(t, tarSpec{name: "dir", typeflag: tar.TypeDir, mode: 0o755})
	ops := ownerTrackingOps(new([]ownershipRecord))
	ops.chmod = func(path string, _ os.FileMode) error {
		if strings.HasSuffix(path, "dir") {
			return errors.New("dir chmod")
		}
		return nil
	}
	if err := handler.Extract(context.Background(), bytes.NewReader(dirTar), t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ops}); err == nil ||
		!strings.Contains(err.Error(), "dir chmod") {
		t.Errorf("directory metadata error = %v", err)
	}
	// Hardlink metadata failure.
	hardTar := makeTar(t, tarSpec{name: "file", body: "x"}, tarSpec{name: "hard", typeflag: tar.TypeLink, linkname: "file"})
	ops = ownerTrackingOps(new([]ownershipRecord))
	ops.chown = func(path string, _, _ int) error {
		if strings.HasSuffix(path, "hard") {
			return errors.New("hard chown")
		}
		return nil
	}
	if err := handler.Extract(context.Background(), bytes.NewReader(hardTar), t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ops}); err == nil ||
		!strings.Contains(err.Error(), "hard chown") {
		t.Errorf("hardlink metadata error = %v", err)
	}
	// Gzip decompressed size bound hits boundedDecompressedReader.Read.
	gz := gzipData(t, makeTar(t, tarSpec{name: "file", body: strings.Repeat("x", 200)}))
	err := handler.Validate(bytes.NewReader(gz), ExtractOptions{
		Mode: jailfile.ModeDocker, Bounds: ArchiveBounds{MaxArchiveBytes: 1 << 20, MaxDecompressedBytes: 32},
	})
	if err == nil || !strings.Contains(err.Error(), "decompressed size") {
		t.Errorf("gzip decompressed bound error = %v", err)
	}
	// Truncated tar body fails during inspection stream copy.
	tarData := makeTar(t, tarSpec{name: "file", body: strings.Repeat("x", 600)})
	if err := handler.Validate(bytes.NewReader(tarData[:515]), options); err == nil ||
		!strings.Contains(err.Error(), "inspecting archive") {
		t.Errorf("truncated tar error = %v", err)
	}
}

func TestExtractArchiveEntriesDirectFailures(t *testing.T) {
	options := ExtractOptions{Mode: jailfile.ModeDocker}
	root := t.TempDir()
	created := make([]string, 0)
	tasks := make([]metadataTask, 0)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := extractArchiveEntries(cancelled, tar.NewReader(bytes.NewReader(nil)), options, root,
		defaultFileOps(), jailfile.ProfileFor(jailfile.ModeDocker), &tasks, &created); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled extractArchiveEntries error = %v", err)
	}
	invalid := bytes.Repeat([]byte("x"), 512)
	if err := extractArchiveEntries(context.Background(), tar.NewReader(bytes.NewReader(invalid)), options, root,
		defaultFileOps(), jailfile.ProfileFor(jailfile.ModeDocker), &tasks, &created); err == nil ||
		!strings.Contains(err.Error(), "reading archive entry") {
		t.Errorf("invalid tar entry error = %v", err)
	}
	deepTar := makeTar(t, tarSpec{name: "a/b", body: "x"})
	deepOptions := options
	deepOptions.Bounds = ArchiveBounds{MaxDepth: 1}
	if err := extractArchiveEntries(context.Background(), tar.NewReader(bytes.NewReader(deepTar)), deepOptions, root,
		defaultFileOps(), jailfile.ProfileFor(jailfile.ModeDocker), &tasks, &created); err == nil {
		t.Error("invalid normalized entry accepted")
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

func TestDestinationAdditionalFailureBranches(t *testing.T) {
	root := t.TempDir()
	ops := defaultFileOps()
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "symlink")
		if err := os.Symlink(root, link); err != nil {
			t.Fatal(err)
		}
		if err := ensureExistingDirectory(ops, link); err == nil ||
			!strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("ensureExistingDirectory symlink error = %v", err)
		}
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := make([]string, 0)
	if err := ensureDestinationDirectory(ops, root, filepath.Join(file, "child"), &created); err == nil {
		t.Error("ensureDestinationDirectory parent error was ignored")
	}
	conditional := defaultFileOps()
	conditional.lstat = func(name string) (os.FileInfo, error) {
		if strings.HasSuffix(name, "target") {
			return nil, errors.New("lstat target")
		}
		return os.Lstat(name)
	}
	if err := ensureDestinationDirectory(conditional, root, filepath.Join(root, "target"), &created); err == nil {
		t.Error("ensureDestinationDirectory lstat error was ignored")
	}
	if err := prepareDestinationFile(conditional, root, filepath.Join(root, "target"), &created); err == nil {
		t.Error("prepareDestinationFile lstat error was ignored")
	}
	if err := createDestinationSymlink(conditional, root, filepath.Join(root, "target"), "target", &created); err == nil {
		t.Error("createDestinationSymlink lstat error was ignored")
	}
}

func TestModifiersAdditionalReferenceCases(t *testing.T) {
	for _, testCase := range []struct {
		expr string
		want uint32
	}{
		{expr: "u=o", want: 0o040},
		{expr: "u=g", want: 0o440},
	} {
		got, err := ApplyChmod(0o640, false, testCase.expr)
		if err != nil || got != testCase.want {
			t.Errorf("ApplyChmod(%q) = %o, %v; want %o", testCase.expr, got, err, testCase.want)
		}
	}
}

func TestCreateArchiveHardlinkConditionalErrors(t *testing.T) {
	root := t.TempDir()
	ops := defaultFileOps()
	ops.lstat = func(name string) (os.FileInfo, error) {
		if strings.HasSuffix(name, "target") {
			return fakeInfo{name: "old", mode: 0o644}, nil
		}
		return os.Lstat(name)
	}
	ops.remove = func(string) error { return errors.New("remove") }
	if err := createArchiveHardlink(ops, root, filepath.Join(root, "target"), filepath.Join(root, "source"), new([]string)); err == nil {
		t.Error("hardlink remove failure was ignored")
	}
	conditional := defaultFileOps()
	conditional.lstat = func(name string) (os.FileInfo, error) {
		if strings.HasSuffix(name, "target") {
			return nil, errors.New("lstat target")
		}
		return os.Lstat(name)
	}
	if err := createArchiveHardlink(conditional, root, filepath.Join(root, "target"), filepath.Join(root, "source"), new([]string)); err == nil {
		t.Error("hardlink lstat failure was ignored")
	}
}

var _ = io.Discard

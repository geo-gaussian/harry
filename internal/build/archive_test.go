package build

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jailfile"
)

const testBzip2Tar = "QlpoOTFBWSZTWfsLbNQAAG77gMmQAADAAV2AAIBiZJ5ACAggAFQ0oxMjExMTBoJKamjQ0aAGjJX3EZCCD0IRGcryUcII" +
	"EODtiejxWOEcMQ+QItRNSuBK0z5vgY0Z6NriIgNi7kinChIfYW2agA=="

type tarSpec struct {
	name     string
	typeflag byte
	mode     int64
	uid      int
	gid      int
	body     string
	linkname string
}

func makeTar(t *testing.T, specs ...tarSpec) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	for _, spec := range specs {
		typeflag := spec.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := spec.mode
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{
			Name: spec.name, Typeflag: typeflag, Mode: mode, Uid: spec.uid, Gid: spec.gid,
			Size: int64(len(spec.body)), Linkname: spec.linkname,
		}
		if typeflag != tar.TypeReg {
			header.Size = 0
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatalf("write tar header %q: %v", spec.name, err)
		}
		if typeflag == tar.TypeReg {
			if _, err := writer.Write([]byte(spec.body)); err != nil {
				t.Fatalf("write tar body %q: %v", spec.name, err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	return buffer.Bytes()
}

func gzipData(t *testing.T, data []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func bzip2Tar(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(testBzip2Tar)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type ownershipRecord struct {
	path string
	uid  int
	gid  int
	link bool
}

func ownerTrackingOps(records *[]ownershipRecord) *fileOps {
	ops := defaultFileOps()
	ops.chown = func(path string, uid, gid int) error {
		*records = append(*records, ownershipRecord{path: path, uid: uid, gid: gid})
		return nil
	}
	ops.lchown = func(path string, uid, gid int) error {
		*records = append(*records, ownershipRecord{path: path, uid: uid, gid: gid, link: true})
		return nil
	}
	return ops
}

func TestReadArchiveInputFileFastPath(t *testing.T) {
	tarData := makeTar(t, tarSpec{name: "file", body: "payload"})
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.tar")
	if err := os.WriteFile(path, tarData, 0o600); err != nil {
		t.Fatal(err)
	}
	options := ExtractOptions{Mode: jailfile.ModeDocker}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := readArchiveInput(file, options)
	_ = file.Close()
	if err != nil || !bytes.Equal(data, tarData) {
		t.Errorf("file readArchiveInput = %x, %v", data, err)
	}
	oversized := options
	oversized.Bounds = ArchiveBounds{MaxArchiveBytes: 8}
	file, err = os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readArchiveInput(file, oversized); err == nil || !strings.Contains(err.Error(), "compressed size") {
		t.Errorf("oversized file error = %v", err)
	}
	_ = file.Close()
	emptyPath := filepath.Join(dir, "empty")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err = os.Open(emptyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readArchiveInput(file, options); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty file error = %v", err)
	}
	_ = file.Close()
	dirFile, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readArchiveInput(dirFile, ExtractOptions{Mode: jailfile.ModeDocker,
		Bounds: ArchiveBounds{MaxArchiveBytes: 1 << 20}}); err == nil || !strings.Contains(err.Error(), "reading archive") {
		t.Errorf("directory archive error = %v", err)
	}
	_ = dirFile.Close()
	offsetPath := filepath.Join(dir, "offset.tar")
	if err := os.WriteFile(offsetPath, append([]byte{'x'}, tarData...), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err = os.Open(offsetPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	data, err = readArchiveInput(file, options)
	_ = file.Close()
	if err != nil || !bytes.Equal(data, tarData) {
		t.Errorf("offset readArchiveInput = %x, %v", data, err)
	}
	closedPath := filepath.Join(dir, "closed.tar")
	if err := os.WriteFile(closedPath, tarData, 0o600); err != nil {
		t.Fatal(err)
	}
	closed, err := os.Open(closedPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	if _, err := readArchiveInput(closed, options); err == nil {
		t.Error("closed archive file returned no error")
	}
}

func TestArchiveDetect(t *testing.T) {
	handler := NewArchiveHandler()
	tarData := makeTar(t, tarSpec{name: "file", body: "hi"})
	cases := []struct {
		name string
		data []byte
		want ArchiveKind
	}{
		{name: "tar", data: tarData, want: ArchiveTar},
		{name: "gzip", data: gzipData(t, tarData), want: ArchiveGzip},
		{name: "bzip2", data: bzip2Tar(t), want: ArchiveBzip2},
		{name: "xz", data: []byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}, want: ArchiveXZ},
		{name: "zstd", data: []byte{0x28, 0xb5, 0x2f, 0xfd}, want: ArchiveZstd},
		{name: "plain", data: []byte("plain"), want: ArchiveNone},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := handler.Detect(bytes.NewReader(testCase.data))
			if err != nil || got != testCase.want {
				t.Errorf("Detect = %q, %v; want %q", got, err, testCase.want)
			}
		})
	}
	if _, err := handler.Detect(&failingReader{readErr: errors.New("read failed")}); err == nil {
		t.Error("Detect returned no error for a read failure")
	}
}

func TestArchiveValidateAndExtractSupportedFormats(t *testing.T) {
	handler := NewArchiveHandler()
	tarData := makeTar(t,
		tarSpec{name: ".", typeflag: tar.TypeDir, mode: 0o755},
		tarSpec{name: "dir", typeflag: tar.TypeDir, mode: 0o750},
		tarSpec{name: "dir/file.txt", body: "hello", mode: 0o640, uid: 123, gid: 456},
		tarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "dir/file.txt", mode: 0o777},
		tarSpec{name: "hard", typeflag: tar.TypeLink, linkname: "dir/file.txt", mode: 0o640},
	)
	formats := []struct {
		name string
		data []byte
	}{
		{name: "tar", data: tarData},
		{name: "gzip", data: gzipData(t, tarData)},
	}
	for _, format := range formats {
		t.Run(format.name, func(t *testing.T) {
			var owners []ownershipRecord
			warnings := make([]string, 0)
			options := ExtractOptions{
				Mode: jailfile.ModeDocker, Warnings: &warnings, ops: ownerTrackingOps(&owners),
			}
			if err := handler.Validate(bytes.NewReader(format.data), options); err != nil {
				t.Fatalf("Validate error: %v", err)
			}
			destination := t.TempDir()
			if err := handler.Extract(context.Background(), bytes.NewReader(format.data), destination, options); err != nil {
				t.Fatalf("Extract error: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(destination, "dir", "file.txt"))
			if err != nil || string(data) != "hello" {
				t.Fatalf("extracted file = %q, %v", data, err)
			}
			info, err := os.Lstat(filepath.Join(destination, "dir"))
			if err != nil || info.Mode().Perm() != 0o750 {
				t.Errorf("directory mode = %v, %v", info, err)
			}
			link, err := os.Readlink(filepath.Join(destination, "link"))
			if err != nil || link != "dir/file.txt" {
				t.Errorf("symlink = %q, %v", link, err)
			}
			hardInfo, err := os.Lstat(filepath.Join(destination, "hard"))
			if err != nil || hardInfo.Size() != 5 {
				t.Errorf("hardlink = %v, %v", hardInfo, err)
			}
			fileInfo, _ := os.Lstat(filepath.Join(destination, "dir", "file.txt"))
			if !os.SameFile(hardInfo, fileInfo) {
				t.Error("hardlink does not share the target inode")
			}
			if len(owners) == 0 || owners[0].uid != 123 || owners[0].gid != 456 {
				t.Errorf("Docker implicit ownership = %+v", owners)
			}
		})
	}
}

func TestArchiveExtractProfilesAndModifiers(t *testing.T) {
	handler := NewArchiveHandler()
	tarData := makeTar(t, tarSpec{name: "file", body: "x", mode: 0o4755, uid: 100, gid: 200})

	var bsdOwners []ownershipRecord
	warnings := make([]string, 0)
	bsdOptions := ExtractOptions{
		Mode: jailfile.ModeBSD, Warnings: &warnings, ops: ownerTrackingOps(&bsdOwners),
	}
	bsdDest := t.TempDir()
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), bsdDest, bsdOptions); err != nil {
		t.Fatalf("BSD Extract error: %v", err)
	}
	if len(bsdOwners) != 1 || bsdOwners[0].uid != 0 || bsdOwners[0].gid != 0 {
		t.Errorf("BSD ownership = %+v", bsdOwners)
	}
	info, _ := os.Lstat(filepath.Join(bsdDest, "file"))
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 ||
		!strings.Contains(strings.Join(warnings, " "), "stripped implicit") {
		t.Errorf("BSD mode/warnings = %v / %v", info.Mode(), warnings)
	}

	var explicitOwners []ownershipRecord
	explicitWarnings := make([]string, 0)
	explicitOptions := ExtractOptions{
		Mode: jailfile.ModeBSD, Ownership: &Ownership{UID: 7, GID: 8},
		Chmod: "4755", Warnings: &explicitWarnings, ops: ownerTrackingOps(&explicitOwners),
	}
	explicitDest := t.TempDir()
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), explicitDest, explicitOptions); err != nil {
		t.Fatalf("explicit Extract error: %v", err)
	}
	if len(explicitOwners) != 1 || explicitOwners[0].uid != 7 || explicitOwners[0].gid != 8 {
		t.Errorf("explicit ownership = %+v", explicitOwners)
	}
	info, _ = os.Lstat(filepath.Join(explicitDest, "file"))
	if info.Mode()&os.ModeSetuid == 0 || !strings.Contains(strings.Join(explicitWarnings, " "), "honoured explicit") {
		t.Errorf("explicit mode/warnings = %v / %v", info.Mode(), explicitWarnings)
	}
	// The bzip2 fixture is a single regular file at UID/GID 0.
	bzipDest := t.TempDir()
	if err := handler.Extract(context.Background(), bytes.NewReader(bzip2Tar(t)), bzipDest, ExtractOptions{
		Mode: jailfile.ModeDocker, ops: ownerTrackingOps(new([]ownershipRecord)),
	}); err != nil {
		t.Fatalf("bzip2 Extract error: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(bzipDest, "hello.txt")); err != nil || string(data) != "hi\n" {
		t.Errorf("bzip2 fixture file = %q, %v", data, err)
	}
}

func TestArchiveValidationRejectsUnsafeContent(t *testing.T) {
	handler := NewArchiveHandler()
	cases := []struct {
		name     string
		data     []byte
		bounds   ArchiveBounds
		contains string
	}{
		{name: "traversal", data: makeTar(t, tarSpec{name: "../evil"}), contains: "escapes"},
		{name: "absolute", data: makeTar(t, tarSpec{name: "/evil"}), contains: "absolute"},
		{name: "special", data: makeTar(t, tarSpec{name: "fifo", typeflag: tar.TypeFifo}), contains: "special"},
		{
			name:     "symlink escape",
			data:     makeTar(t, tarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "../../evil"}),
			contains: "escapes",
		},
		{
			name:     "symlink absolute",
			data:     makeTar(t, tarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "/evil"}),
			contains: "absolute",
		},
		{
			name:     "hardlink escape",
			data:     makeTar(t, tarSpec{name: "hard", typeflag: tar.TypeLink, linkname: "../evil"}),
			contains: "escapes",
		},
		{name: "too many files", data: makeTar(t, tarSpec{name: "a", body: "a"}, tarSpec{name: "b", body: "b"}),
			bounds: ArchiveBounds{MaxFiles: 1}, contains: "more than 1"},
		{name: "too deep", data: makeTar(t, tarSpec{name: "a/b/c/file", body: "x"}),
			bounds: ArchiveBounds{MaxDepth: 2}, contains: "depth"},
		{name: "compressed size", data: makeTar(t, tarSpec{name: "file", body: strings.Repeat("x", 100)}),
			bounds: ArchiveBounds{MaxArchiveBytes: 16}, contains: "compressed size"},
		{name: "decompressed size", data: makeTar(t, tarSpec{name: "file", body: "x"}),
			bounds: ArchiveBounds{MaxArchiveBytes: 1 << 20, MaxDecompressedBytes: 512}, contains: "decompressed size"},
		{name: "corrupt gzip", data: []byte{0x1f, 0x8b, 0x00, 0x00}, contains: "gzip"},
		{name: "corrupt bzip2", data: []byte("BZh9garbage"), contains: "archive"},
		{name: "xz uncompressed support", data: []byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}, contains: "Phase 6"},
		{name: "zstd uncompressed support", data: []byte{0x28, 0xb5, 0x2f, 0xfd}, contains: "Phase 6"},
		{name: "empty", data: nil, contains: "empty"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := handler.Validate(bytes.NewReader(testCase.data), ExtractOptions{
				Mode: jailfile.ModeDocker, Bounds: testCase.bounds,
			})
			if err == nil || !strings.Contains(err.Error(), testCase.contains) {
				t.Fatalf("Validate error = %v, want %q", err, testCase.contains)
			}
		})
	}
	if err := handler.Validate(&failingReader{readErr: errors.New("read failed")}, ExtractOptions{
		Mode: jailfile.ModeDocker,
	}); err == nil || !strings.Contains(err.Error(), "read failed") {
		t.Errorf("Validate read error = %v", err)
	}
}

func TestNormalizeArchiveEntryRejectsMalformedHeaders(t *testing.T) {
	options := ExtractOptions{Mode: jailfile.ModeDocker}
	bounds := resolveBounds(ArchiveBounds{}, jailfile.ProfileFor(jailfile.ModeDocker))
	headers := []*tar.Header{
		{Name: ""},
		{Name: "bad\x00name"},
		{Name: "/absolute"},
		{Name: "../escape"},
		{Name: "a/b/c/d", Typeflag: tar.TypeDir},
		{Name: "file", Typeflag: tar.TypeReg, Mode: -1},
		{Name: "file", Typeflag: tar.TypeReg, Mode: 0o10000},
		{Name: "file", Typeflag: tar.TypeReg, Size: -1},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: ""},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/abs"},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../../escape"},
		{Name: "hard", Typeflag: tar.TypeLink, Linkname: "../escape"},
		{Name: "special", Typeflag: tar.TypeChar},
	}
	bounds.MaxDepth = 2
	for _, header := range headers {
		if _, err := normalizeArchiveEntry(header, options, bounds); err == nil {
			t.Errorf("normalizeArchiveEntry accepted %+v", header)
		}
	}
	if _, err := decompressBytes("unknown", []byte("x"), bounds); err == nil {
		t.Error("decompressBytes accepted an unknown kind")
	}
	if _, err := decompressBytes(ArchiveXZ, []byte("x"), bounds); err == nil ||
		!strings.Contains(err.Error(), "Phase 6") {
		t.Errorf("decompressBytes xz error = %v", err)
	}
	if _, err := decompressBytes(ArchiveGzip, []byte{0x1f, 0x8b}, bounds); err == nil {
		t.Error("decompressBytes accepted corrupt gzip")
	}
}

func TestArchiveExtractErrorsAndCleanup(t *testing.T) {
	handler := NewArchiveHandler()
	tarData := makeTar(t,
		tarSpec{name: "first", body: "one"},
		tarSpec{name: "dir", typeflag: tar.TypeDir, mode: 0o755},
		tarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "first"},
		tarSpec{name: "hard", typeflag: tar.TypeLink, linkname: "first"},
	)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := handler.Extract(cancelled, bytes.NewReader(tarData), t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled Extract error = %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), missing,
		ExtractOptions{Mode: jailfile.ModeDocker}); err == nil {
		t.Error("Extract accepted a missing destination")
	}
	if err := handler.Extract(context.Background(), &failingReader{readErr: errors.New("read")}, t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker}); err == nil {
		t.Error("Extract accepted a read failure")
	}
	// Write failure cleans created paths.
	destination := t.TempDir()
	ops := defaultFileOps()
	ops.create = func(string, os.FileMode) (io.WriteCloser, error) { return nil, errors.New("create") }
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), destination,
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ops}); err == nil ||
		!strings.Contains(err.Error(), "create") {
		t.Errorf("Extract create error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, "first")); !os.IsNotExist(err) {
		t.Errorf("failed extraction left first file behind: %v", err)
	}
	// Ownership failure cleans up and reports the path.
	ops = defaultFileOps()
	ops.chown = func(string, int, int) error { return errors.New("chown") }
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ops}); err == nil ||
		!strings.Contains(err.Error(), "chown") {
		t.Errorf("Extract chown error = %v", err)
	}
	// Symlink creation/lchown and hardlink failures.
	ops = ownerTrackingOps(new([]ownershipRecord))
	ops.symlink = func(string, string) error { return errors.New("symlink") }
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ops}); err == nil ||
		!strings.Contains(err.Error(), "symlink") {
		t.Errorf("Extract symlink error = %v", err)
	}
	ops = ownerTrackingOps(new([]ownershipRecord))
	ops.lchown = func(string, int, int) error { return errors.New("lchown") }
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ops}); err == nil ||
		!strings.Contains(err.Error(), "lchown") {
		t.Errorf("Extract lchown error = %v", err)
	}
	ops = ownerTrackingOps(new([]ownershipRecord))
	ops.link = func(string, string) error { return errors.New("link") }
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), t.TempDir(),
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ops}); err == nil ||
		!strings.Contains(err.Error(), "link") {
		t.Errorf("Extract link error = %v", err)
	}
	// A directory conflict with an existing symlink is rejected.
	conflict := t.TempDir()
	if err := os.Symlink("elsewhere", filepath.Join(conflict, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := handler.Extract(context.Background(), bytes.NewReader(tarData), conflict,
		ExtractOptions{Mode: jailfile.ModeDocker, ops: ownerTrackingOps(new([]ownershipRecord))}); err == nil {
		t.Error("Extract accepted a symlink destination directory")
	}
}

func TestValidateEmptyTarAndPlainInput(t *testing.T) {
	handler := NewArchiveHandler()
	var empty bytes.Buffer
	writer := tar.NewWriter(&empty)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := handler.Validate(bytes.NewReader(empty.Bytes()), ExtractOptions{Mode: jailfile.ModeDocker}); err != nil {
		t.Fatalf("empty tar validation error: %v", err)
	}
	if err := handler.Validate(bytes.NewReader([]byte("plain")), ExtractOptions{Mode: jailfile.ModeDocker}); err == nil {
		t.Error("plain bytes passed archive validation")
	}
}

func TestCreateArchiveHardlinkErrors(t *testing.T) {
	destination := t.TempDir()
	if err := os.Mkdir(filepath.Join(destination, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	ops := defaultFileOps()
	if err := createArchiveHardlink(ops, destination, filepath.Join(destination, "dir"),
		filepath.Join(destination, "target"), new([]string)); err == nil {
		t.Error("hardlink over a directory was accepted")
	}
	ops = defaultFileOps()
	ops.lstat = func(string) (os.FileInfo, error) { return nil, errors.New("lstat") }
	if err := createArchiveHardlink(ops, destination, filepath.Join(destination, "target"),
		filepath.Join(destination, "source"), new([]string)); err == nil {
		t.Error("hardlink lstat error was ignored")
	}
	ops = defaultFileOps()
	ops.lstat = func(string) (os.FileInfo, error) { return fakeInfo{name: "old", mode: 0o644}, nil }
	ops.remove = func(string) error { return errors.New("remove") }
	if err := createArchiveHardlink(ops, destination, filepath.Join(destination, "target"),
		filepath.Join(destination, "source"), new([]string)); err == nil {
		t.Error("hardlink remove error was ignored")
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
	hardTar := makeTar(
		t,
		tarSpec{name: "file", body: "x"},
		tarSpec{name: "hard", typeflag: tar.TypeLink, linkname: "file"},
	)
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
	if err := createArchiveHardlink(ops, root, filepath.Join(root, "target"),
		filepath.Join(root, "source"), new([]string)); err == nil {
		t.Error("hardlink remove failure was ignored")
	}
	conditional := defaultFileOps()
	conditional.lstat = func(name string) (os.FileInfo, error) {
		if strings.HasSuffix(name, "target") {
			return nil, errors.New("lstat target")
		}
		return os.Lstat(name)
	}
	if err := createArchiveHardlink(conditional, root, filepath.Join(root, "target"),
		filepath.Join(root, "source"), new([]string)); err == nil {
		t.Error("hardlink lstat failure was ignored")
	}
}

package jailimage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
)

const testImportBzip2 = "QlpoOTFBWSZTWfsLbNQAAG77gMmQAADAAV2AAIBiZJ5ACAggAFQ0oxMjExMTBoJKamjQ0aAGjJX3EZCCD0IRGcry" +
	"UcIIEODtiejxWOEcMQ+QItRNSuBK0z5vgY0Z6NriIgNi7kinChIfYW2agA=="

type importTarSpec struct {
	name     string
	typeflag byte
	mode     int64
	uid      int
	gid      int
	body     string
	linkname string
}

type importArchiveHandler struct {
	build.ArchiveHandler
	validateErr error
	extractErr  error
	ownership   *build.Ownership
}

func (h importArchiveHandler) Validate(archive io.Reader, options build.ExtractOptions) error {
	if h.validateErr != nil {
		return h.validateErr
	}
	return h.ArchiveHandler.Validate(archive, options)
}

func (h importArchiveHandler) Extract(ctx context.Context, archive io.Reader, destination string,
	options build.ExtractOptions) error {
	if h.extractErr != nil {
		return h.extractErr
	}
	if h.ownership != nil {
		options.Ownership = h.ownership
	}
	return h.ArchiveHandler.Extract(ctx, archive, destination, options)
}

type importBypassValidationHandler struct {
	build.ArchiveHandler
}

func (h importBypassValidationHandler) Validate(io.Reader, build.ExtractOptions) error { return nil }

func currentTestOwner(t *testing.T) (int, int) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "owner-*")
	if err != nil {
		t.Fatal(err)
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	return exportOwner(info)
}

func makeImportTar(t *testing.T, specs ...importTarSpec) []byte {
	t.Helper()
	currentUID, currentGID := currentTestOwner(t)
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	for _, spec := range specs {
		typeflag := spec.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := spec.mode
		if mode == 0 {
			if typeflag == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		uid, gid := spec.uid, spec.gid
		if uid == 0 {
			uid = currentUID
		}
		if gid == 0 {
			gid = currentGID
		}
		size := int64(len(spec.body))
		if typeflag != tar.TypeReg {
			size = 0
		}
		header := &tar.Header{
			Name: spec.name, Typeflag: typeflag, Mode: mode, Uid: uid, Gid: gid,
			Size: size, Linkname: spec.linkname,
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

func gzipImportData(t *testing.T, data []byte) []byte {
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

func bzip2ImportFixture(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(testImportBzip2)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func installImportMounts(t *testing.T, fixture *commitFixture, tweak func(string, string)) {
	t.Helper()
	root := t.TempDir()
	fixture.datasets.ensureHook = func(name string) {
		prefix := "tank/harry/layers/"
		component := strings.TrimPrefix(name, prefix)
		if !strings.HasPrefix(name, prefix) || component == "" || strings.Contains(component, "/") {
			return
		}
		dir := filepath.Join(root, component)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create import mountpoint: %v", err)
		}
		fixture.datasets.mountpoints[name] = dir
		if tweak != nil {
			tweak(name, dir)
		}
	}
}

func newImportFixture(t *testing.T, configure func(*commitFixture)) *commitFixture {
	t.Helper()
	fixture := newCommitFixture(t, nil)
	installImportMounts(t, fixture, nil)
	if configure != nil {
		configure(fixture)
	}
	return fixture
}

func importLayerExpectation(t *testing.T, raw []byte, config jail.ImageConfig) (string, string) {
	t.Helper()
	configJSON, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := build.LayerIdentity(build.LayerInput{
		Parent: jail.ScratchParent, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{
			Kind: "IMPORT",
			Args: []string{build.RawDigest(raw), build.RawDigest(configJSON)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := build.LayerDataset("tank/harry", identity)
	if err != nil {
		t.Fatal(err)
	}
	return identity, dataset
}

type closeFailImportTemp struct {
	*os.File
}

func (f closeFailImportTemp) Close() error {
	_ = f.File.Close()
	return errBoom
}

func TestReadImportArchiveBranches(t *testing.T) {
	ctx := context.Background()
	fixture := newImportFixture(t, nil)
	raw := makeImportTar(t, importTarSpec{name: "file", body: "data"})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	cases := []struct {
		name      string
		ctx       context.Context
		options   ImportOptions
		configure func(*commitFixture)
		contains  string
		want      error
	}{
		{name: "blank source", options: ImportOptions{Source: " "}, want: ErrInvalidOptions},
		{
			name:     "https url",
			options:  ImportOptions{Source: "https://example.invalid/a"},
			want:     ErrInvalidOptions,
			contains: "Phase 5",
		},
		{
			name:     "git url",
			options:  ImportOptions{Source: "git@example.invalid:a"},
			want:     ErrInvalidOptions,
			contains: "Phase 5",
		},
		{name: "stdin nil", options: ImportOptions{Source: "-"}, want: ErrInvalidOptions},
		{
			name:    "stdin cancelled",
			ctx:     cancelled,
			options: ImportOptions{Source: "-", Stdin: bytes.NewReader(raw)},
			want:    context.Canceled,
		},
		{
			name:    "stdin temp error",
			options: ImportOptions{Source: "-", Stdin: bytes.NewReader(raw)},
			configure: func(f *commitFixture) {
				f.ops.createTemp = func(string, string) (importTempFile, error) { return nil, errBoom }
			},
			want:     errBoom,
			contains: "creating temporary import archive",
		},
		{
			name:     "stdin read error",
			options:  ImportOptions{Source: "-", Stdin: failingReader{failRead: true}},
			want:     errBoom,
			contains: "reading import archive",
		},
		{
			name:    "stdin close error",
			options: ImportOptions{Source: "-", Stdin: bytes.NewReader(raw)},
			configure: func(f *commitFixture) {
				f.ops.createTemp = func(dir, pattern string) (importTempFile, error) {
					file, err := os.CreateTemp(dir, pattern)
					if err != nil {
						return nil, err
					}
					return closeFailImportTemp{File: file}, nil
				}
			},
			want:     errBoom,
			contains: "closing import archive",
		},
		{name: "file open error", options: ImportOptions{Source: "/missing/archive.tar"}, want: ErrSourceUnavailable},
		{name: "file read error", options: ImportOptions{Source: "archive.tar"}, configure: func(f *commitFixture) {
			f.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failRead: true}, nil }
		}, want: errBoom, contains: "reading import archive"},
		{name: "file close error", options: ImportOptions{Source: "archive.tar"}, configure: func(f *commitFixture) {
			f.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failClose: true}, nil }
		}, want: errBoom, contains: "closing import archive"},
		{name: "file both errors", options: ImportOptions{Source: "archive.tar"}, configure: func(f *commitFixture) {
			f.ops.open = func(string) (io.ReadCloser, error) {
				return failingReader{failRead: true, failClose: true}, nil
			}
		}, want: errBoom, contains: "reading import archive"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			local := newImportFixture(t, testCase.configure)
			ctx := testCase.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			_, err := local.ops.readImportArchive(ctx, testCase.options)
			if err == nil {
				t.Fatal("readImportArchive returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Errorf("readImportArchive error = %v, want %v", err, testCase.want)
			}
			if testCase.contains != "" && !strings.Contains(err.Error(), testCase.contains) {
				t.Errorf("readImportArchive error = %v, want %q", err, testCase.contains)
			}
		})
	}
	archive, err := fixture.ops.readImportArchive(ctx, ImportOptions{Source: "-", Stdin: bytes.NewReader(raw)})
	if err != nil || !archive.temporary || archive.digest != build.RawDigest(raw) || archive.size != int64(len(raw)) {
		t.Fatalf("stdin readImportArchive = %+v, %v", archive, err)
	}
	if data, err := os.ReadFile(archive.path); err != nil || !bytes.Equal(data, raw) {
		t.Errorf("temporary import archive = %x, %v", data, err)
	}
	if err := fixture.ops.cleanupImportArchive(archive); err != nil {
		t.Errorf("cleanupImportArchive error: %v", err)
	}
	if _, err := os.Stat(archive.path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary import archive remains (err=%v)", err)
	}
	if err := fixture.ops.cleanupImportArchive(archive); err != nil {
		t.Errorf("second cleanupImportArchive error: %v", err)
	}
	path := filepath.Join(t.TempDir(), "archive.tar")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	archive, err = fixture.ops.readImportArchive(ctx, ImportOptions{Source: path})
	if err != nil || archive.temporary || archive.path != path ||
		archive.digest != build.RawDigest(raw) || archive.size != int64(len(raw)) {
		t.Errorf("file readImportArchive = %+v, %v", archive, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("local import archive was removed: %v", err)
	}
	cleanupFailure := newImportFixture(t, func(f *commitFixture) {
		f.ops.removeFile = func(string) error { return errBoom }
	})
	if err := cleanupFailure.ops.cleanupImportArchive(importArchive{path: "/tmp/temp-import"}); !errors.Is(err, errBoom) {
		t.Errorf("cleanupImportArchive error = %v", err)
	}
}

func TestImportReadFileBranches(t *testing.T) {
	ctx := context.Background()
	fixture := newImportFixture(t, nil)
	path := filepath.Join(t.TempDir(), "archive.tar")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := importArchive{path: path}
	if err := fixture.ops.readImportFile(importArchive{path: path + ".missing"},
		func(io.Reader) error { return nil }); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("open error = %v", err)
	}
	if err := fixture.ops.readImportFile(archive, func(io.Reader) error { return errBoom }); !errors.Is(err, errBoom) {
		t.Errorf("read callback error = %v", err)
	}
	closeFailure := newImportFixture(t, func(f *commitFixture) {
		f.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failClose: true}, nil }
	})
	if err := closeFailure.ops.readImportFile(archive, func(io.Reader) error { return nil }); !errors.Is(err, errBoom) ||
		!strings.Contains(err.Error(), "closing import archive") {
		t.Errorf("close error = %v", err)
	}
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestImportCleanupErrorJoined(t *testing.T) {
	fixture := newImportFixture(t, nil)
	captured := ""
	fixture.ops.removeFile = func(name string) error {
		captured = name
		return errBoom
	}
	_, err := fixture.ops.Import(context.Background(), ImportOptions{
		Source: "-", Stdin: bytes.NewReader([]byte("plain")), DatasetRoot: "tank/harry",
	})
	if !errors.Is(err, ErrInvalidOptions) || !errors.Is(err, errBoom) ||
		!strings.Contains(err.Error(), "removing temporary import archive") {
		t.Errorf("Import cleanup error = %v", err)
	}
	if captured != "" {
		_ = os.Remove(captured)
	}
}

func TestImportReadHelpersAndArchiveDatabases(t *testing.T) {
	old := importBounds
	importBounds = build.ArchiveBounds{MaxArchiveBytes: 2, MaxDecompressedBytes: 1 << 20, MaxFiles: 100, MaxDepth: 10}
	t.Cleanup(func() { importBounds = old })
	fixture := newImportFixture(t, nil)
	if _, err := fixture.ops.readImportArchive(context.Background(), ImportOptions{
		Source: "-", Stdin: bytes.NewReader([]byte("abc")),
	}); !errors.Is(err, ErrInvalidOptions) || !strings.Contains(err.Error(), "maximum compressed size") {
		t.Errorf("readImportArchive bound error = %v", err)
	}
	importBounds = old

	tarData := makeImportTar(t,
		importTarSpec{name: "skip", typeflag: tar.TypeDir},
		importTarSpec{name: "./etc/passwd", body: "app:x:1:2::/:/bin/sh\n"},
		importTarSpec{name: "etc/group", body: "staff:x:2:\n"},
		importTarSpec{name: "unrelated", body: "x"},
	)
	for _, testCase := range []struct {
		name string
		data []byte
	}{
		{name: "tar", data: tarData},
		{name: "gzip", data: gzipImportData(t, tarData)},
		{name: "bzip2", data: bzip2ImportFixture(t)},
	} {
		t.Run("databases "+testCase.name, func(t *testing.T) {
			passwd, group, err := archiveDatabases(bytes.NewReader(testCase.data))
			if err != nil {
				t.Fatalf("archiveDatabases error: %v", err)
			}
			if testCase.name == "bzip2" {
				if len(passwd) != 0 || len(group) != 0 {
					t.Errorf("unexpected bzip2 databases = %q / %q", passwd, group)
				}
				return
			}
			if string(passwd) != "app:x:1:2::/:/bin/sh\n" || string(group) != "staff:x:2:\n" {
				t.Errorf("databases = %q / %q", passwd, group)
			}
		})
	}
	if _, _, err := archiveDatabases(bytes.NewReader([]byte{0x1f, 0x8b, 0x00})); err == nil ||
		!strings.Contains(err.Error(), "gzip") {
		t.Errorf("corrupt gzip database error = %v", err)
	}
	if _, _, err := archiveDatabases(bytes.NewReader([]byte("not a tar"))); err == nil ||
		!strings.Contains(err.Error(), "reading archive") {
		t.Errorf("corrupt tar database error = %v", err)
	}
	truncated := makeImportTar(t, importTarSpec{name: "etc/passwd", body: strings.Repeat("x", 200)})
	if _, _, err := archiveDatabases(bytes.NewReader(truncated[:600])); err == nil ||
		!strings.Contains(err.Error(), "passwd") {
		t.Errorf("truncated passwd database error = %v", err)
	}
	truncatedGroup := makeImportTar(t, importTarSpec{name: "etc/group", body: strings.Repeat("x", 200)})
	if _, _, err := archiveDatabases(bytes.NewReader(truncatedGroup[:600])); err == nil ||
		!strings.Contains(err.Error(), "group") {
		t.Errorf("truncated group database error = %v", err)
	}
}

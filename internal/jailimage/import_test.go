package jailimage

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestImportCreatesSingleLayerImageAndExtractsFiles(t *testing.T) {
	raw := makeImportTar(t,
		importTarSpec{name: "etc", typeflag: tar.TypeDir},
		importTarSpec{name: "etc/passwd", body: "app:x:1000:1001::/home/app:/bin/sh\n"},
		importTarSpec{name: "etc/group", body: "staff:x:1001:\n"},
		importTarSpec{name: "bin", typeflag: tar.TypeDir},
		importTarSpec{name: "bin/tool", body: "hello", mode: 0o755},
		importTarSpec{name: "bin/alias", typeflag: tar.TypeSymlink, linkname: "tool"},
	)
	fixture := newImportFixture(t, nil)
	ctx := context.Background()
	record, err := fixture.ops.Import(ctx, ImportOptions{
		Source: "-", Stdin: bytes.NewReader(raw), Tag: "imported:v1", DatasetRoot: "tank/harry",
		Message: "release SECRET=topsecret https://user:pass@example.invalid/x",
		Changes: []string{"USER app", "ENV APP=1", "LABEL tier=web", "WORKDIR /app", "STOPSIGNAL SIGTERM"},
	})
	if err != nil {
		t.Fatalf("Import error: %v", err)
	}
	uid, gid := 1000, 1001
	expectedConfig := jail.ImageConfig{
		User: "app", UserID: &uid, GroupID: &gid, WorkDir: "/app",
		Env: map[string]string{"APP": "1"}, Labels: map[string]string{"tier": "web"},
		StopSignal: "SIGTERM",
	}
	layerID, dataset := importLayerExpectation(t, raw, expectedConfig)
	if record.Identity != "imported:v1@"+layerID || record.Repository != "imported" || record.Tag != "v1" ||
		record.Digest != layerID || record.Kind != jail.ImageBuilt ||
		record.BaseImage != jail.ScratchParent || len(record.Layers) != 1 || record.Layers[0] != layerID ||
		record.Dataset != dataset || record.Snapshot != build.LayerSnapshotName ||
		record.SizeBytes != int64(len(raw)) || record.EncodingVersion != encode.Version ||
		record.CreatedAt.IsZero() || record.Config.User != "app" || record.Config.UserID == nil ||
		*record.Config.UserID != 1000 || *record.Config.GroupID != 1001 ||
		record.Config.Env["APP"] != "1" || record.Config.Labels["tier"] != "web" ||
		record.Config.WorkDir != "/app" || record.Config.StopSignal != "SIGTERM" {
		t.Fatalf("imported record = %+v", record)
	}
	if !fixture.datasets.datasets[dataset] || !fixture.datasets.snapshots[dataset+"@"+build.LayerSnapshotName] {
		t.Fatalf("layer dataset state = %+v / %+v", fixture.datasets.datasets, fixture.datasets.snapshots)
	}
	for _, property := range []struct{ key, want string }{
		{"harry:layer", layerID}, {"harry:parent", jail.ScratchParent}, {"harry:mode", "docker"},
	} {
		if got := fixture.datasets.properties[dataset+"|"+property.key]; got != property.want {
			t.Errorf("property %s = %q, want %q", property.key, got, property.want)
		}
	}
	root := fixture.datasets.mountpoints[dataset]
	if data, err := os.ReadFile(filepath.Join(root, "bin", "tool")); err != nil || string(data) != "hello" {
		t.Errorf("extracted file = %q, %v", data, err)
	}
	if info, err := os.Lstat(filepath.Join(root, "bin", "tool")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("extracted mode = %v, %v", info, err)
	}
	if link, err := os.Readlink(filepath.Join(root, "bin", "alias")); err != nil || link != "tool" {
		t.Errorf("extracted symlink = %q, %v", link, err)
	}
	images, err := fixture.store.LoadImages(ctx)
	if err != nil || len(images.Images) != 2 || len(images.Layers) != 1 {
		t.Fatalf("images state = %+v, %v", images, err)
	}
	layer := images.Layers[0]
	if layer.Identity != layerID || layer.Parent != jail.ScratchParent || layer.Mode != "docker" ||
		layer.Dataset != dataset || layer.Snapshot != build.LayerSnapshotName ||
		strings.Contains(layer.Instruction, "topsecret") || strings.Contains(layer.Instruction, "user:pass") ||
		!strings.Contains(layer.Instruction, "SECRET=***") || !strings.Contains(layer.Instruction, "https://***@") {
		t.Errorf("import layer = %+v", layer)
	}
	if len(fixture.store.events) != 1 || fixture.store.events[0].Action != "image.import" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess || fixture.store.events[0].Subject != record.Identity {
		t.Errorf("events = %+v", fixture.store.events)
	}

	// A duplicate import reuses the immutable layer and replaces the same tag.
	beforeEnsure := countCalls(fixture.datasets.calls, "ensure:"+dataset)
	beforeExtract := len(fixture.datasets.mountpoints)
	second, err := fixture.ops.Import(ctx, ImportOptions{
		Source: "-", Stdin: bytes.NewReader(raw), Tag: "imported:v1", DatasetRoot: "tank/harry",
		Message: "release SECRET=topsecret https://user:pass@example.invalid/x",
		Changes: []string{"USER app", "ENV APP=1", "LABEL tier=web", "WORKDIR /app", "STOPSIGNAL SIGTERM"},
	})
	if err != nil || second.Identity != record.Identity {
		t.Fatalf("duplicate Import = %+v, %v", second, err)
	}
	if countCalls(fixture.datasets.calls, "ensure:"+dataset) != beforeEnsure ||
		len(fixture.datasets.mountpoints) != beforeExtract {
		t.Errorf("duplicate import recreated layer: %+v", fixture.datasets.calls)
	}
	images, _ = fixture.store.LoadImages(ctx)
	if len(images.Images) != 2 || len(images.Layers) != 1 {
		t.Errorf("duplicate import state = %+v", images)
	}
}

func TestImportGzipBzip2AndLocalFile(t *testing.T) {
	tarData := makeImportTar(t, importTarSpec{name: "hello.txt", body: "hello\n", mode: 0o640})
	cases := []struct {
		name     string
		data     []byte
		file     bool
		handler  build.ArchiveHandler
		wantBody string
	}{
		{name: "gzip file", data: gzipImportData(t, tarData), file: true, wantBody: "hello\n"},
		{name: "uncompressed stdin", data: tarData, wantBody: "hello\n"},
		{name: "bzip2 stdin", data: bzip2ImportFixture(t), wantBody: "hi\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			ownerUID, ownerGID := currentTestOwner(t)
			handler := testCase.handler
			if testCase.name == "bzip2 stdin" {
				handler = importArchiveHandler{
					ArchiveHandler: build.NewArchiveHandler(),
					ownership:      &build.Ownership{UID: ownerUID, GID: ownerGID},
				}
			}
			fixture := newImportFixture(t, func(f *commitFixture) {
				if handler != nil {
					f.ops.archives = handler
				}
			})
			source := "-"
			var stdin io.Reader
			if testCase.file {
				path := filepath.Join(dir, "archive.tar.gz")
				if err := os.WriteFile(path, testCase.data, 0o600); err != nil {
					t.Fatal(err)
				}
				source = path
			} else {
				stdin = bytes.NewReader(testCase.data)
			}
			record, err := fixture.ops.Import(context.Background(), ImportOptions{
				Source: source, Stdin: stdin, DatasetRoot: "tank/harry",
			})
			if err != nil {
				t.Fatalf("Import error: %v", err)
			}
			layerID, dataset := importLayerExpectation(t, testCase.data, jail.ImageConfig{})
			if record.Identity != "imported:latest@"+layerID || record.Repository != "imported" ||
				record.Tag != "latest" || record.Digest != layerID || record.Dataset != dataset {
				t.Fatalf("record = %+v", record)
			}
			name := "hello.txt"
			if strings.Contains(testCase.name, "bzip2") {
				name = "hello.txt"
			}
			root := fixture.datasets.mountpoints[dataset]
			data, err := os.ReadFile(filepath.Join(root, name))
			if err != nil || string(data) != testCase.wantBody {
				t.Errorf("extracted content = %q, %v", data, err)
			}
		})
	}
}

func TestImportValidationErrorsLeaveNoResidue(t *testing.T) {
	validTar := makeImportTar(t, importTarSpec{name: "file", body: "data"})
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	baseImages := func(f *commitFixture) int {
		images, err := f.store.LoadImages(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return len(images.Images)
	}
	cases := []struct {
		name      string
		ctx       context.Context
		options   ImportOptions
		configure func(*commitFixture)
		prepare   func(*testing.T, *commitFixture)
		want      error
		contains  string
	}{
		{
			name:    "cancelled",
			ctx:     cancelled,
			options: ImportOptions{Source: "-", Stdin: bytes.NewReader(validTar), DatasetRoot: "tank/harry"},
			want:    context.Canceled,
		},
		{
			name:    "no dataset root",
			options: ImportOptions{Source: "-", Stdin: bytes.NewReader(validTar)},
			want:    ErrInvalidOptions,
		},
		{
			name: "invalid tag",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader(validTar),
				DatasetRoot: "tank/harry",
				Tag:         "bad@digest",
			},
			want: ErrInvalidOptions,
		},
		{
			name:    "bad tag",
			options: ImportOptions{Source: "-", Stdin: bytes.NewReader(validTar), DatasetRoot: "tank/harry", Tag: "Bad Tag"},
			want:    ErrInvalidOptions,
		},
		{
			name: "file mutating change",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader(validTar),
				DatasetRoot: "tank/harry",
				Changes:     []string{"RUN echo hi"},
			},
			want: ErrInvalidOptions,
		},
		{name: "blank source", options: ImportOptions{Source: " ", DatasetRoot: "tank/harry"}, want: ErrInvalidOptions},
		{
			name:     "remote https",
			options:  ImportOptions{Source: "https://example.invalid/a.tar", DatasetRoot: "tank/harry"},
			want:     ErrInvalidOptions,
			contains: "Phase 5",
		},
		{
			name:     "remote git",
			options:  ImportOptions{Source: "git@example.invalid:a.tar", DatasetRoot: "tank/harry"},
			want:     ErrInvalidOptions,
			contains: "Phase 5",
		},
		{
			name:    "stdin unavailable",
			options: ImportOptions{Source: "-", DatasetRoot: "tank/harry"},
			want:    ErrInvalidOptions,
		},
		{
			name:    "missing file",
			options: ImportOptions{Source: "/missing/import.tar", DatasetRoot: "tank/harry"},
			want:    ErrSourceUnavailable,
		},
		{name: "file read error", configure: func(f *commitFixture) {
			f.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failRead: true}, nil }
		}, options: ImportOptions{Source: "archive.tar", DatasetRoot: "tank/harry"}, contains: "reading import archive"},
		{name: "file close error", configure: func(f *commitFixture) {
			f.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failClose: true}, nil }
		}, options: ImportOptions{Source: "archive.tar", DatasetRoot: "tank/harry"}, want: errBoom},
		{name: "file read and close error", configure: func(f *commitFixture) {
			f.ops.open = func(string) (io.ReadCloser, error) {
				return failingReader{failRead: true, failClose: true}, nil
			}
		}, options: ImportOptions{Source: "archive.tar", DatasetRoot: "tank/harry"}, want: errBoom},
		{
			name:     "plain archive",
			options:  ImportOptions{Source: "-", Stdin: bytes.NewReader([]byte("plain")), DatasetRoot: "tank/harry"},
			want:     ErrInvalidOptions,
			contains: "invalid archive",
		},
		{
			name:     "empty archive",
			options:  ImportOptions{Source: "-", Stdin: bytes.NewReader(nil), DatasetRoot: "tank/harry"},
			want:     ErrInvalidOptions,
			contains: "invalid archive",
		},
		{
			name: "traversal",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader(makeImportTar(t, importTarSpec{name: "../evil", body: "x"})),
				DatasetRoot: "tank/harry",
			},
			want:     ErrInvalidOptions,
			contains: "escapes",
		},
		{
			name: "absolute path",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader(makeImportTar(t, importTarSpec{name: "/evil", body: "x"})),
				DatasetRoot: "tank/harry",
			},
			want:     ErrInvalidOptions,
			contains: "absolute",
		},
		{
			name: "special file",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader(makeImportTar(t, importTarSpec{name: "fifo", typeflag: tar.TypeFifo})),
				DatasetRoot: "tank/harry",
			},
			want:     ErrInvalidOptions,
			contains: "special",
		},
		{
			name: "absolute symlink",
			options: ImportOptions{
				Source: "-",
				Stdin: bytes.NewReader(
					makeImportTar(t, importTarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}),
				),
				DatasetRoot: "tank/harry",
			},
			want:     ErrInvalidOptions,
			contains: "absolute",
		},
		{
			name: "escaping symlink",
			options: ImportOptions{
				Source: "-",
				Stdin: bytes.NewReader(
					makeImportTar(t, importTarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "../../evil"}),
				),
				DatasetRoot: "tank/harry",
			},
			want:     ErrInvalidOptions,
			contains: "escapes",
		},
		{
			name:     "corrupt gzip",
			options:  ImportOptions{Source: "-", Stdin: bytes.NewReader([]byte{0x1f, 0x8b, 0x00}), DatasetRoot: "tank/harry"},
			want:     ErrInvalidOptions,
			contains: "gzip",
		},
		{
			name: "xz deferred",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader([]byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}),
				DatasetRoot: "tank/harry",
			},
			want:     ErrInvalidOptions,
			contains: "Phase 6",
		},
		{
			name: "zstd deferred",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader([]byte{0x28, 0xb5, 0x2f, 0xfd}),
				DatasetRoot: "tank/harry",
			},
			want:     ErrInvalidOptions,
			contains: "Phase 6",
		},
		{
			name:     "truncated archive",
			options:  ImportOptions{Source: "-", Stdin: bytes.NewReader(validTar[:515]), DatasetRoot: "tank/harry"},
			want:     ErrInvalidOptions,
			contains: "invalid archive",
		},
		{
			name: "missing passwd",
			options: ImportOptions{
				Source:      "-",
				Stdin:       bytes.NewReader(makeImportTar(t, importTarSpec{name: "file", body: "x"})),
				DatasetRoot: "tank/harry",
				Changes:     []string{"USER app"},
			},
			want:     ErrInvalidOptions,
			contains: "etc/passwd",
		},
		{
			name: "missing group",
			options: ImportOptions{
				Source: "-",
				Stdin: bytes.NewReader(
					makeImportTar(t, importTarSpec{name: "etc/passwd", body: "app:x:1:1::/:/bin/sh\n"}),
				),
				DatasetRoot: "tank/harry",
				Changes:     []string{"USER app"},
			},
			want:     ErrInvalidOptions,
			contains: "etc/group",
		},
		{name: "unknown user", options: ImportOptions{Source: "-", Stdin: bytes.NewReader(makeImportTar(
			t,
			importTarSpec{name: "etc/passwd", body: "other:x:1:1::/:/bin/sh\n"},
			importTarSpec{
				name: "etc/group",
				body: "staff:x:1:\n",
			},
		)), DatasetRoot: "tank/harry", Changes: []string{"USER app"}},
			want: ErrInvalidOptions, contains: "resolving image USER"},
		{name: "database read error", configure: func(f *commitFixture) {
			f.ops.archives = importArchiveHandler{ArchiveHandler: build.NewArchiveHandler()}
		}, options: ImportOptions{Source: "-", Stdin: bytes.NewReader([]byte{0x1f, 0x8b, 0x00}),
			DatasetRoot: "tank/harry", Changes: []string{"USER app"}},
			want: ErrInvalidOptions, contains: "archive user databases"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newImportFixture(t, testCase.configure)
			if testCase.name == "database read error" {
				// Ignore real archive validation to reach the database reader.
				fixture.ops.archives = importArchiveHandler{
					ArchiveHandler: importBypassValidationHandler{ArchiveHandler: build.NewArchiveHandler()},
				}
			}
			ctx := testCase.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			before := len(fixture.datasets.datasets)
			_, err := fixture.ops.Import(ctx, testCase.options)
			if err == nil {
				t.Fatal("Import returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Errorf("Import error = %v, want %v", err, testCase.want)
			}
			if testCase.contains != "" && !strings.Contains(err.Error(), testCase.contains) {
				t.Errorf("Import error = %v, want %q", err, testCase.contains)
			}
			if len(fixture.datasets.datasets) != before || len(fixture.store.events) != 0 ||
				baseImages(fixture) != 1 {
				t.Errorf("validation failure residue: datasets=%+v events=%+v",
					fixture.datasets.datasets, fixture.store.events)
			}
		})
	}
}

func TestImportArchiveBounds(t *testing.T) {
	old := importBounds
	defer func() { importBounds = old }()
	validTar := makeImportTar(t, importTarSpec{name: "file", body: "data"})
	compressed := old
	compressed.MaxArchiveBytes = 16
	importBounds = compressed
	fixture := newImportFixture(t, nil)
	if _, err := fixture.ops.Import(context.Background(), ImportOptions{
		Source: "-", Stdin: bytes.NewReader(validTar), DatasetRoot: "tank/harry",
	}); !errors.Is(err, ErrInvalidOptions) || !strings.Contains(err.Error(), "maximum compressed size") {
		t.Errorf("compressed bound error = %v", err)
	}
	decompressed := old
	decompressed.MaxDecompressedBytes = 32
	importBounds = decompressed
	fixture = newImportFixture(t, nil)
	archive := gzipImportData(t, makeImportTar(t, importTarSpec{name: "file", body: strings.Repeat("x", 200)}))
	if _, err := fixture.ops.Import(context.Background(), ImportOptions{
		Source: "-", Stdin: bytes.NewReader(archive), DatasetRoot: "tank/harry",
	}); !errors.Is(err, ErrInvalidOptions) || !strings.Contains(err.Error(), "decompressed size") {
		t.Errorf("decompressed bound error = %v", err)
	}
}

func TestImportResourceAndPublicationFailuresCleanUp(t *testing.T) {
	validTar := makeImportTar(t, importTarSpec{name: "file", body: "data"})
	emptyConfig := jail.ImageConfig{}
	layerID, layerDataset := importLayerExpectation(t, validTar, emptyConfig)
	_ = layerID
	wrapMounts := func(f *commitFixture, change func(fixture *commitFixture, name string)) {
		previous := f.datasets.ensureHook
		f.datasets.ensureHook = func(name string) {
			if previous != nil {
				previous(name)
			}
			change(f, name)
		}
	}
	cases := []struct {
		name      string
		configure func(*commitFixture)
		want      error
		contains  string
		cleanup   bool
	}{
		{name: "load images error", configure: func(f *commitFixture) { f.store.loadImagesErr = errBoom }, want: errBoom},
		{name: "layer root ensure error", configure: func(f *commitFixture) {
			f.datasets.ensureErr = errBoom
		}, want: errBoom, cleanup: true},
		{name: "layer ensure error", configure: func(f *commitFixture) {
			f.datasets.ensureErrAt, f.datasets.ensureErr = layerDataset, errBoom
		}, want: errBoom, cleanup: true},
		{name: "existing unrecorded dataset", configure: func(f *commitFixture) {
			f.datasets.datasets[layerDataset] = true
		}, want: ErrLayerConflict, cleanup: false},
		{name: "mounted property error", configure: func(f *commitFixture) {
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if dataset == layerDataset && key == "mounted" {
					return "", errBoom
				}
				return "", nil
			}
		}, want: errBoom, cleanup: true},
		{name: "mount error", configure: func(f *commitFixture) {
			wrapMounts(f, func(fixture *commitFixture, name string) {
				if name == layerDataset {
					fixture.datasets.mounted[name] = "no"
				}
			})
			f.datasets.mountErr = errBoom
		}, want: errBoom, cleanup: true},
		{name: "mount verify error", configure: func(f *commitFixture) {
			wrapMounts(f, func(fixture *commitFixture, name string) {
				if name == layerDataset {
					fixture.datasets.mounted[name] = "no"
				}
			})
			calls := 0
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if dataset == layerDataset && key == "mounted" {
					calls++
					if calls == 1 {
						return "no", nil
					}
					return "", errBoom
				}
				return "", nil
			}
		}, want: errBoom, cleanup: true},
		{name: "layer stays unmounted", configure: func(f *commitFixture) {
			wrapMounts(f, func(fixture *commitFixture, name string) {
				if name == layerDataset {
					fixture.datasets.mounted[name] = "no"
				}
			})
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if dataset == layerDataset && key == "mounted" {
					return "no", nil
				}
				return "", nil
			}
		}, want: ErrSourceUnavailable, cleanup: true},
		{name: "mountpoint error", configure: func(f *commitFixture) {
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if dataset == layerDataset && key == "mountpoint" {
					return "", errBoom
				}
				return "", nil
			}
		}, want: errBoom, cleanup: true},
		{name: "bad mountpoint", configure: func(f *commitFixture) {
			wrapMounts(f, func(fixture *commitFixture, name string) {
				if name == layerDataset {
					fixture.datasets.mountpoints[name] = "none"
				}
			})
		}, want: ErrSourceUnavailable, cleanup: true},
		{name: "extract error", configure: func(f *commitFixture) {
			f.ops.archives = importArchiveHandler{
				ArchiveHandler: build.NewArchiveHandler(), extractErr: errBoom,
			}
		}, want: errBoom, contains: "extracting import archive", cleanup: true},
		{name: "property error", configure: func(f *commitFixture) {
			f.datasets.setPropertyErrAt, f.datasets.setPropertyErr = "harry:parent", errBoom
		}, want: errBoom, cleanup: true},
		{name: "snapshot error", configure: func(f *commitFixture) {
			f.datasets.snapshotErr = errBoom
		}, want: errBoom, cleanup: true},
		{name: "register lock error", configure: func(f *commitFixture) {
			f.store.lockErr = errBoom
		}, want: errBoom, contains: "locking state", cleanup: true},
		{name: "register load images error", configure: func(f *commitFixture) {
			f.store.loadImagesErr, f.store.loadImagesErrAt = errBoom, 2
		}, want: errBoom, cleanup: true},
		{name: "register save images error", configure: func(f *commitFixture) {
			f.store.saveImagesErr = errBoom
		}, want: errBoom, cleanup: true},
		{name: "register event error restores state", configure: func(f *commitFixture) {
			f.store.appendErr = errors.New("event failed")
		}, contains: "event failed", cleanup: true},
		{name: "register event and restore error", configure: func(f *commitFixture) {
			f.store.appendErr = errors.New("event failed")
			f.store.saveImagesHook = func(call int, _ state.ImagesFile) error {
				if call == 3 {
					return errors.New("restore failed")
				}
				return nil
			}
		}, contains: "restore failed"},
		{name: "cleanup destroy error", configure: func(f *commitFixture) {
			f.ops.archives = importArchiveHandler{
				ArchiveHandler: build.NewArchiveHandler(), extractErr: errors.New("extract failed"),
			}
			f.datasets.destroyErr = errors.New("destroy failed")
		}, contains: "destroy failed", cleanup: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newImportFixture(t, testCase.configure)
			_, err := fixture.ops.Import(context.Background(), ImportOptions{
				Source: "-", Stdin: bytes.NewReader(validTar), DatasetRoot: "tank/harry",
			})
			if err == nil {
				t.Fatal("Import returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Errorf("Import error = %v, want %v", err, testCase.want)
			}
			if testCase.contains != "" && !strings.Contains(err.Error(), testCase.contains) {
				t.Errorf("Import error = %v, want %q", err, testCase.contains)
			}
			if testCase.name == "extract error" && !errors.Is(err, errBoom) &&
				!strings.Contains(err.Error(), "extract failed") {
				t.Errorf("extract error = %v", err)
			}
			if testCase.name != "register event and restore error" && testCase.name != "load images error" {
				images, loadErr := fixture.store.LoadImages(context.Background())
				if loadErr != nil || len(images.Images) != 1 || len(images.Layers) != 0 {
					t.Errorf("images not unchanged: %+v, %v", images, loadErr)
				}
			}
			if testCase.name == "extract error" || testCase.name == "cleanup destroy error" {
				if len(fixture.store.events) == 0 ||
					fixture.store.events[len(fixture.store.events)-1].Action != "image.import" ||
					fixture.store.events[len(fixture.store.events)-1].Outcome != state.OutcomeFailure {
					t.Errorf("failure event = %+v", fixture.store.events)
				}
			}
			if testCase.cleanup && testCase.name != "cleanup destroy error" &&
				testCase.name != "layer root ensure error" && testCase.name != "layer ensure error" &&
				testCase.name != "existing unrecorded dataset" && testCase.name != "load images error" &&
				fixture.datasets.datasets[layerDataset] {
				t.Errorf("import layer residue remained: %+v", fixture.datasets.datasets)
			}
			if testCase.name == "existing unrecorded dataset" && !fixture.datasets.datasets[layerDataset] {
				t.Error("pre-existing dataset was destroyed")
			}
		})
	}
}

func TestImportLayerReuseFailureBranches(t *testing.T) {
	raw := makeImportTar(t, importTarSpec{name: "file", body: "data"})
	newInstalled := func(t *testing.T) *commitFixture {
		t.Helper()
		fixture := newImportFixture(t, nil)
		if _, err := fixture.ops.Import(context.Background(), ImportOptions{
			Source: "-", Stdin: bytes.NewReader(raw), Tag: "demo:v1", DatasetRoot: "tank/harry",
		}); err != nil {
			t.Fatal(err)
		}
		return fixture
	}
	fixture := newInstalled(t)
	_, dataset := importLayerExpectation(t, raw, jail.ImageConfig{})
	delete(fixture.datasets.snapshots, dataset+"@"+build.LayerSnapshotName)
	if _, err := fixture.ops.Import(context.Background(), ImportOptions{
		Source: "-", Stdin: bytes.NewReader(raw), Tag: "demo:v2", DatasetRoot: "tank/harry",
	}); !errors.Is(err, ErrSourceUnavailable) {
		t.Errorf("missing layer snapshot error = %v", err)
	}
	fixture = newInstalled(t)
	fixture.datasets.snapshotExistsErr = errBoom
	if _, err := fixture.ops.Import(context.Background(), ImportOptions{
		Source: "-", Stdin: bytes.NewReader(raw), Tag: "demo:v2", DatasetRoot: "tank/harry",
	}); !errors.Is(err, errBoom) {
		t.Errorf("snapshot check error = %v", err)
	}
	fixture = newInstalled(t)
	fixture.store.saveImagesErr = errBoom
	if _, err := fixture.ops.Import(context.Background(), ImportOptions{
		Source: "-", Stdin: bytes.NewReader(raw), Tag: "demo:v2", DatasetRoot: "tank/harry",
	}); !errors.Is(err, errBoom) {
		t.Errorf("reuse register error = %v", err)
	}
	images, err := fixture.store.LoadImages(context.Background())
	if err != nil || len(images.Images) != 2 || len(images.Layers) != 1 {
		t.Errorf("reuse failure state = %+v, %v", images, err)
	}
	events := fixture.store.events
	if len(events) < 2 || events[len(events)-1].Outcome != state.OutcomeFailure ||
		events[len(events)-1].Action != "image.import" {
		t.Errorf("reuse failure event = %+v", events)
	}
}

func TestImportMultipleArchivesKeepDistinctLayers(t *testing.T) {
	fixture := newImportFixture(t, nil)
	for index, raw := range [][]byte{
		makeImportTar(t, importTarSpec{name: "a", body: "one"}),
		makeImportTar(t, importTarSpec{name: "b", body: "two"}),
	} {
		tag := []string{"one:latest", "two:latest"}[index]
		if _, err := fixture.ops.Import(context.Background(), ImportOptions{
			Source: "-", Stdin: bytes.NewReader(raw), Tag: tag, DatasetRoot: "tank/harry",
		}); err != nil {
			t.Fatalf("Import %d error: %v", index, err)
		}
	}
	images, err := fixture.store.LoadImages(context.Background())
	if err != nil || len(images.Images) != 3 || len(images.Layers) != 2 {
		t.Fatalf("multi-import state = %+v, %v", images, err)
	}
}

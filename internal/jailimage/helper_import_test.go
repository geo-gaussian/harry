package jailimage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func helperImportedRecord(fixture *commitFixture) (jail.Image, jail.Layer) {
	identity := "sha256:" + strings.Repeat("c", 64)
	dataset := fixture.datasetRoot + "/layers/" + strings.TrimPrefix(identity, "sha256:")
	created := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	layer := jail.Layer{
		Identity: identity, Parent: jail.ScratchParent, Mode: "docker",
		Instruction: "IMPORT", Dataset: dataset, Snapshot: "layer", CreatedAt: created,
	}
	image := jail.Image{
		Identity: "imported:latest@" + identity, Repository: "imported", Tag: "latest",
		Digest: identity, Kind: jail.ImageBuilt, BaseImage: jail.ScratchParent,
		Layers: []string{identity}, Config: jail.ImageConfig{}, Dataset: dataset,
		Snapshot: "layer", EncodingVersion: 1, CreatedAt: created,
	}
	return image, layer
}

type closeErrorReader struct {
	data     []byte
	closeErr error
}

func (r *closeErrorReader) Read(buffer []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	count := copy(buffer, r.data)
	r.data = r.data[count:]
	return count, nil
}

func (r *closeErrorReader) Close() error { return r.closeErr }

func TestHelperServiceImport(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	remote := &fakeJailImageRemote{}
	imported, layer := helperImportedRecord(fixture)
	remote.importResult = HelperLayerResult{Image: imported, Layer: layer}
	service := newHelperImageService(t, fixture, remote)
	result, err := service.Import(ctx, ImportOptions{
		Source: "-", Stdin: strings.NewReader("archive"), DatasetRoot: "tank/harry",
		Tag: "imported:latest", Message: "message", Changes: []string{"ENV APP=1"},
	})
	if err != nil {
		t.Fatalf("Import error: %v", err)
	}
	if result.Identity != imported.Identity || string(remote.importInput) != "archive" ||
		remote.importRequest.Tag != "imported:latest" || remote.importRequest.Message != "message" ||
		strings.Join(remote.importRequest.Changes, ",") != "ENV APP=1" ||
		len(fixture.store.events) != 1 || fixture.store.events[0].Action != "image.import" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess {
		t.Fatalf("result=%+v remote=%+v events=%+v", result, remote, fixture.store.events)
	}

	archivePath := filepath.Join(t.TempDir(), "archive.tar")
	if err := os.WriteFile(archivePath, []byte("file-archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	secondImage := imported
	secondImage.Repository, secondImage.Tag = "imported", "v2"
	secondImage.Identity = "imported:v2@" + imported.Digest
	remote.importResult = HelperLayerResult{Image: secondImage, Layer: layer, LayerExists: true}
	if _, err := service.Import(ctx, ImportOptions{
		Source: archivePath, DatasetRoot: "tank/harry", Tag: "imported:v2",
	}); err != nil {
		t.Fatalf("file Import error: %v", err)
	}
	if string(remote.importInput) != "file-archive" {
		t.Fatalf("file input = %q", remote.importInput)
	}

	oldOpen := openImportArchive
	defer func() { openImportArchive = oldOpen }()
	openImportArchive = func(string) (io.ReadCloser, error) {
		return &closeErrorReader{data: []byte("streamed"), closeErr: errors.New("close failed")}, nil
	}
	remote.importResult = HelperLayerResult{}
	if _, err := service.Import(ctx, ImportOptions{
		Source: "archive.tar", DatasetRoot: "tank/harry",
	}); err == nil || !strings.Contains(err.Error(), "close failed") ||
		!strings.Contains(err.Error(), "closing import archive") {
		t.Fatalf("close failure = %v", err)
	}
	openImportArchive = func(string) (io.ReadCloser, error) { return nil, errors.New("open failed") }
	if _, err := service.Import(ctx, ImportOptions{
		Source: "archive.tar", DatasetRoot: "tank/harry",
	}); !errors.Is(err, ErrSourceUnavailable) || !strings.Contains(err.Error(), "open failed") {
		t.Fatalf("open failure = %v", err)
	}
	openImportArchive = oldOpen

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	validation := []struct {
		name    string
		ctx     context.Context
		options ImportOptions
		want    error
	}{
		{name: "cancelled", ctx: cancelled, options: ImportOptions{
			Source: "-", Stdin: strings.NewReader("x"), DatasetRoot: "tank/harry",
		}, want: context.Canceled},
		{name: "dataset root", options: ImportOptions{Source: "-",
			Stdin: strings.NewReader("x")}, want: ErrInvalidOptions},
		{name: "source", options: ImportOptions{DatasetRoot: "tank/harry"}, want: ErrInvalidOptions},
		{name: "remote url", options: ImportOptions{
			Source: "https://example.test/archive.tar", DatasetRoot: "tank/harry",
		}, want: ErrInvalidOptions},
		{name: "git", options: ImportOptions{
			Source: "git@example.test:repo", DatasetRoot: "tank/harry",
		}, want: ErrInvalidOptions},
		{name: "stdin missing", options: ImportOptions{
			Source: "-", DatasetRoot: "tank/harry",
		}, want: ErrInvalidOptions},
		{name: "missing file", options: ImportOptions{
			Source: filepath.Join(t.TempDir(), "missing.tar"), DatasetRoot: "tank/harry",
		}, want: ErrSourceUnavailable},
	}
	for _, tc := range validation {
		t.Run(tc.name, func(t *testing.T) {
			local := newCommitFixture(t, nil)
			localRemote := &fakeJailImageRemote{importResult: remote.importResult}
			testCtx := ctx
			if tc.ctx != nil {
				testCtx = tc.ctx
			}
			_, err := newHelperImageService(t, local, localRemote).Import(testCtx, tc.options)
			if err == nil || !errors.Is(err, tc.want) {
				t.Fatalf("Import error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHelperServiceImportFailuresAndCleanup(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	fixture := newCommitFixture(t, nil)
	imported, layer := helperImportedRecord(fixture)
	for _, tc := range []struct {
		name      string
		configure func(*commitFixture, *fakeJailImageRemote)
		options   ImportOptions
		check     func(*testing.T, *commitFixture, *fakeJailImageRemote, error)
	}{
		{
			name:    "remote failure fallback subject",
			options: ImportOptions{Source: "-", Stdin: strings.NewReader("x"), DatasetRoot: "tank/harry"},
			configure: func(_ *commitFixture, r *fakeJailImageRemote) {
				r.importErr = boom
			},
			check: func(t *testing.T, fixture *commitFixture, _ *fakeJailImageRemote, err error) {
				if !errors.Is(err, boom) || len(fixture.store.events) != 1 ||
					fixture.store.events[0].Outcome != state.OutcomeFailure ||
					fixture.store.events[0].Subject != "imported:latest" {
					t.Errorf("fallback failure = %v events=%+v", err, fixture.store.events)
				}
			},
		},
		{
			name: "remote failure cleanup",
			options: ImportOptions{Source: "-", Stdin: strings.NewReader("x"), DatasetRoot: "tank/harry",
				Tag: "imported:latest"},
			configure: func(_ *commitFixture, r *fakeJailImageRemote) {
				r.importResult = HelperLayerResult{Image: imported, Layer: layer}
				r.importErr = boom
				r.removeErr = errors.New("remove failed")
			},
			check: func(t *testing.T, _ *commitFixture, r *fakeJailImageRemote, err error) {
				if !errors.Is(err, boom) || !strings.Contains(err.Error(), "remove failed") ||
					r.removeCalls != 1 || r.removeIdentity != imported.Identity ||
					strings.Join(r.removeDatasets, ",") != layer.Dataset {
					t.Errorf("cleanup failure = %v remote=%+v", err, r)
				}
			},
		},
		{
			name: "register failure cleanup",
			options: ImportOptions{Source: "-", Stdin: strings.NewReader("x"), DatasetRoot: "tank/harry",
				Tag: "imported:latest"},
			configure: func(f *commitFixture, r *fakeJailImageRemote) {
				r.importResult = HelperLayerResult{Image: imported, Layer: layer}
				f.store.saveImagesErr = errors.New("save failed")
				r.removeErr = errors.New("remove failed")
			},
			check: func(t *testing.T, f *commitFixture, r *fakeJailImageRemote, err error) {
				if !strings.Contains(err.Error(), "save failed") ||
					!strings.Contains(err.Error(), "remove failed") ||
					r.removeCalls != 1 || len(f.store.events) != 1 ||
					f.store.events[0].Outcome != state.OutcomeFailure {
					t.Errorf("register cleanup = %v remote=%+v events=%+v", err, r, f.store.events)
				}
			},
		},
		{
			name: "register event failure",
			options: ImportOptions{Source: "-", Stdin: strings.NewReader("x"), DatasetRoot: "tank/harry",
				Tag: "imported:latest"},
			configure: func(f *commitFixture, r *fakeJailImageRemote) {
				r.importResult = HelperLayerResult{Image: imported, Layer: layer}
				f.store.appendErr = errors.New("event failed")
			},
			check: func(t *testing.T, _ *commitFixture, r *fakeJailImageRemote, err error) {
				if !strings.Contains(err.Error(), "event failed") || r.removeCalls != 1 {
					t.Errorf("event failure = %v removals=%d", err, r.removeCalls)
				}
			},
		},
		{
			name: "register failure existing layer",
			options: ImportOptions{Source: "-", Stdin: strings.NewReader("x"), DatasetRoot: "tank/harry",
				Tag: "imported:latest"},
			configure: func(f *commitFixture, r *fakeJailImageRemote) {
				r.importResult = HelperLayerResult{Image: imported, Layer: layer, LayerExists: true}
				f.store.saveImagesErr = errors.New("save failed")
			},
			check: func(t *testing.T, _ *commitFixture, r *fakeJailImageRemote, err error) {
				if !strings.Contains(err.Error(), "save failed") || r.removeCalls != 0 {
					t.Errorf("existing layer failure = %v removals=%d", err, r.removeCalls)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := newCommitFixture(t, nil)
			localRemote := &fakeJailImageRemote{}
			if tc.configure != nil {
				tc.configure(local, localRemote)
			}
			_, err := newHelperImageService(t, local, localRemote).Import(ctx, tc.options)
			if err == nil {
				t.Fatal("Import returned no error")
			}
			tc.check(t, local, localRemote, err)
		})
	}
	_ = fixture
}

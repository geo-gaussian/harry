package jailimage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

type fakeJailImageRemote struct {
	commitRequest HelperCommitRequest
	commitResult  HelperLayerResult
	commitErr     error
	commitCalls   int

	diffRequest HelperDiffRequest
	diffEntries []DiffEntry
	diffErr     error
	diffCalls   int

	exportRequest HelperExportRequest
	exportData    []byte
	exportErr     error
	exportCalls   int

	importRequest HelperImportRequest
	importInput   []byte
	importResult  HelperLayerResult
	importErr     error
	importCalls   int

	removeCalls    int
	removeIdentity string
	removeDatasets []string
	removeErr      error
}

func (r *fakeJailImageRemote) ImageCommit(
	_ context.Context, request HelperCommitRequest,
) (HelperLayerResult, error) {
	r.commitCalls++
	r.commitRequest = request
	return r.commitResult, r.commitErr
}

func (r *fakeJailImageRemote) ImageDiff(
	_ context.Context, request HelperDiffRequest,
) ([]DiffEntry, error) {
	r.diffCalls++
	r.diffRequest = request
	return r.diffEntries, r.diffErr
}

func (r *fakeJailImageRemote) ImageExport(
	_ context.Context, request HelperExportRequest, w io.Writer,
) error {
	r.exportCalls++
	r.exportRequest = request
	if r.exportErr != nil {
		return r.exportErr
	}
	_, err := w.Write(r.exportData)
	return err
}

func (r *fakeJailImageRemote) ImageImport(
	_ context.Context, request HelperImportRequest, archive io.Reader,
) (HelperLayerResult, error) {
	r.importCalls++
	r.importRequest = request
	if archive != nil {
		data, err := io.ReadAll(archive)
		if err != nil {
			return HelperLayerResult{}, err
		}
		r.importInput = data
	}
	return r.importResult, r.importErr
}

func (r *fakeJailImageRemote) ImageRemove(
	_ context.Context, identity string, datasets []string,
) error {
	r.removeCalls++
	r.removeIdentity = identity
	r.removeDatasets = append([]string(nil), datasets...)
	return r.removeErr
}

func helperBuiltRecord(fixture *commitFixture) (jail.Image, jail.Layer) {
	identity := "sha256:" + strings.Repeat("b", 64)
	dataset := fixture.datasetRoot + "/layers/" + strings.TrimPrefix(identity, "sha256:")
	created := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	layer := jail.Layer{
		Identity: identity, Parent: fixture.base.Digest, Mode: "docker",
		Instruction: "COMMIT demo", Dataset: dataset, Snapshot: "layer", CreatedAt: created,
	}
	image := jail.Image{
		Identity: "demo:latest@" + identity, Repository: "demo", Tag: "latest",
		Digest: identity, Kind: jail.ImageBuilt, BaseImage: fixture.base.Digest,
		Layers: []string{identity}, Config: jail.ImageConfig{}, Dataset: dataset,
		Snapshot: "layer", EncodingVersion: 1, CreatedAt: created,
	}
	return image, layer
}

func newHelperImageService(t *testing.T, fixture *commitFixture, remote HelperRemote) *HelperService {
	t.Helper()
	service, err := NewHelperService(fixture.store, remote)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestHelperServiceCommitSuccessAndErrors(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	remote := &fakeJailImageRemote{}
	built, layer := helperBuiltRecord(fixture)
	remote.commitResult = HelperLayerResult{Image: built, Layer: layer}
	service := newHelperImageService(t, fixture, remote)
	options := CommitOptions{
		Jail: "demo", Tag: "demo:latest", Author: "Jane", Message: "message",
		Changes: []string{"ENV APP=1"}, Pause: true, DatasetRoot: "tank/harry",
	}
	result, err := service.Commit(ctx, options)
	if err != nil {
		t.Fatalf("Commit error: %v", err)
	}
	if result.Identity != built.Identity || remote.commitCalls != 1 ||
		remote.commitRequest.Jail.ID != fixture.record.ID ||
		remote.commitRequest.Base.Identity != fixture.base.Identity ||
		remote.commitRequest.Tag != options.Tag || remote.commitRequest.Author != options.Author ||
		remote.commitRequest.Message != options.Message ||
		strings.Join(remote.commitRequest.Changes, ",") != "ENV APP=1" ||
		!remote.commitRequest.Pause || remote.commitRequest.DatasetRoot != "tank/harry" {
		t.Fatalf("result = %+v request = %+v", result, remote.commitRequest)
	}
	images, err := fixture.store.LoadImages(ctx)
	if err != nil || len(images.Images) != 2 || len(images.Layers) != 1 {
		t.Fatalf("images = %+v, %v", images, err)
	}
	if len(fixture.store.events) != 1 || fixture.store.events[0].Action != "image.commit" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess ||
		fixture.store.events[0].Subject != built.Identity {
		t.Fatalf("events = %+v", fixture.store.events)
	}

	for _, tc := range []struct {
		name      string
		ctx       context.Context
		configure func(*commitFixture, *HelperService, *fakeJailImageRemote)
		options   CommitOptions
		check     func(*testing.T, *commitFixture, *fakeJailImageRemote, error)
	}{
		{
			name: "cancelled",
			ctx: func() context.Context {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				return cancelled
			}(),
			options: options,
			check: func(t *testing.T, _ *commitFixture, _ *fakeJailImageRemote, err error) {
				if !errors.Is(err, context.Canceled) {
					t.Errorf("cancelled error = %v", err)
				}
			},
		},
		{
			name:    "blank jail",
			options: CommitOptions{DatasetRoot: "tank/harry"},
			check: func(t *testing.T, _ *commitFixture, _ *fakeJailImageRemote, err error) {
				if !errors.Is(err, ErrInvalidOptions) {
					t.Errorf("blank jail error = %v", err)
				}
			},
		},
		{
			name:    "blank dataset root",
			options: CommitOptions{Jail: "demo"},
			check: func(t *testing.T, _ *commitFixture, _ *fakeJailImageRemote, err error) {
				if !errors.Is(err, ErrInvalidOptions) {
					t.Errorf("blank dataset error = %v", err)
				}
			},
		},
		{
			name:    "load jails",
			options: options,
			check: func(t *testing.T, fixture *commitFixture, _ *fakeJailImageRemote, err error) {
				if !errors.Is(err, errBoom) {
					t.Errorf("load jails error = %v", err)
				}
				fixture.store.loadJailsErr = errBoom
			},
		},
		{
			name:    "remote failure",
			options: options,
			configure: func(_ *commitFixture, _ *HelperService, remote *fakeJailImageRemote) {
				remote.commitErr = errBoom
			},
			check: func(t *testing.T, fixture *commitFixture, _ *fakeJailImageRemote, err error) {
				if !errors.Is(err, errBoom) || len(fixture.store.events) != 1 ||
					fixture.store.events[0].Outcome != state.OutcomeFailure {
					t.Errorf("remote failure = %v events=%+v", err, fixture.store.events)
				}
			},
		},
		{
			name:    "remote failure event error",
			options: options,
			configure: func(fixture *commitFixture, _ *HelperService, remote *fakeJailImageRemote) {
				remote.commitErr = errBoom
				fixture.store.appendErr = errors.New("event failed")
			},
			check: func(t *testing.T, _ *commitFixture, _ *fakeJailImageRemote, err error) {
				if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "event failed") {
					t.Errorf("event join error = %v", err)
				}
			},
		},
		{
			name:    "register failure cleanup",
			options: options,
			configure: func(fixture *commitFixture, _ *HelperService, remote *fakeJailImageRemote) {
				fixture.store.saveImagesErr = errors.New("save failed")
				remote.removeErr = errors.New("remove failed")
			},
			check: func(t *testing.T, fixture *commitFixture, remote *fakeJailImageRemote, err error) {
				if !strings.Contains(err.Error(), "save failed") ||
					!strings.Contains(err.Error(), "remove failed") ||
					remote.removeCalls != 1 || remote.removeIdentity != built.Identity ||
					strings.Join(remote.removeDatasets, ",") != layer.Dataset {
					t.Errorf("register failure = %v remote=%+v", err, remote)
				}
				fixture.store.saveImagesErr = nil
			},
		},
		{
			name:    "register failure event error",
			options: options,
			configure: func(fixture *commitFixture, _ *HelperService, _ *fakeJailImageRemote) {
				fixture.store.saveImagesErr = errors.New("save failed")
				fixture.store.appendErr = errors.New("event failed")
			},
			check: func(t *testing.T, _ *commitFixture, _ *fakeJailImageRemote, err error) {
				if !strings.Contains(err.Error(), "save failed") ||
					!strings.Contains(err.Error(), "event failed") {
					t.Errorf("register event failure = %v", err)
				}
			},
		},
		{
			name:    "register failure existing layer",
			options: options,
			configure: func(fixture *commitFixture, _ *HelperService, remote *fakeJailImageRemote) {
				remote.commitResult.LayerExists = true
				remote.commitResult.Layer = jail.Layer{}
				fixture.store.saveImagesErr = errors.New("save failed")
			},
			check: func(t *testing.T, _ *commitFixture, remote *fakeJailImageRemote, err error) {
				if !strings.Contains(err.Error(), "save failed") || remote.removeCalls != 0 {
					t.Errorf("existing layer failure = %v removals=%d", err, remote.removeCalls)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := newCommitFixture(t, nil)
			localRemote := &fakeJailImageRemote{}
			localRemote.commitResult = HelperLayerResult{Image: built, Layer: layer}
			localService := newHelperImageService(t, local, localRemote)
			if tc.name == "load jails" {
				local.store.loadJailsErr = errBoom
			}
			if tc.configure != nil {
				tc.configure(local, localService, localRemote)
			}
			testCtx := ctx
			if tc.ctx != nil {
				testCtx = tc.ctx
			}
			_, err := localService.Commit(testCtx, tc.options)
			if err == nil {
				t.Fatal("Commit returned no error")
			}
			tc.check(t, local, localRemote, err)
		})
	}
}

func TestHelperServiceDiffResolvesRecordsAndErrors(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	remote := &fakeJailImageRemote{
		diffEntries: []DiffEntry{{Path: "/a", Kind: DiffAdded}},
	}
	service := newHelperImageService(t, fixture, remote)
	entries, err := service.Diff(ctx, "demo")
	if err != nil || len(entries) != 1 || entries[0].Path != "/a" ||
		remote.diffRequest.Jail.ID != fixture.record.ID ||
		remote.diffRequest.Base.Identity != fixture.base.Identity {
		t.Fatalf("Diff = %+v, %v request=%+v", entries, err, remote.diffRequest)
	}
	for _, withDigest := range []bool{false, true} {
		local := newCommitFixture(t, nil)
		local.record.Image = jail.ImageRef{Repository: local.base.Repository, Tag: local.base.Tag}
		if withDigest {
			local.record.Image.Digest = local.base.Digest
		}
		if err := local.store.SaveJails(ctx, state.JailsFile{
			SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{local.record},
		}); err != nil {
			t.Fatal(err)
		}
		localRemote := &fakeJailImageRemote{}
		if _, err := newHelperImageService(t, local, localRemote).Diff(ctx, "demo"); err != nil {
			t.Fatalf("digest=%v Diff error: %v", withDigest, err)
		}
	}

	boom := errors.New("boom")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	cases := []struct {
		name      string
		ctx       context.Context
		ref       string
		configure func(*commitFixture, *fakeJailImageRemote)
		want      error
	}{
		{name: "cancelled", ctx: cancelled, ref: "demo", want: context.Canceled},
		{name: "load jails", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			f.store.loadJailsErr = boom
		}, want: boom},
		{name: "blank ref", ref: " ", want: ErrInvalidOptions},
		{name: "ambiguous", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			f.store.loadJailsFile = &state.JailsFile{
				SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record, f.record},
			}
		}, want: ErrInvalidOptions},
		{name: "acceptable ref", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			f.record.Image = jail.ImageRef{}
			_ = f.store.SaveJails(ctx, state.JailsFile{
				SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
			})
		}, want: ErrSourceUnavailable},
		{name: "load images", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			f.store.loadImagesErr = boom
		}, want: boom},
		{name: "missing image", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			f.record.Image.Identity = "missing:latest"
			_ = f.store.SaveJails(ctx, state.JailsFile{
				SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
			})
		}, want: ErrSourceUnavailable},
		{name: "base dataset", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			base := f.base
			base.Dataset, base.Snapshot = "", ""
			_ = f.store.SaveImages(ctx, state.ImagesFile{
				SchemaVersion: state.ImagesSchemaVersion, Images: []jail.Image{base},
			})
		}, want: ErrSourceUnavailable},
		{name: "base digest", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			base := f.base
			base.Digest = ""
			_ = f.store.SaveImages(ctx, state.ImagesFile{
				SchemaVersion: state.ImagesSchemaVersion, Images: []jail.Image{base},
			})
		}, want: ErrSourceUnavailable},
		{name: "jail dataset", ref: "demo", configure: func(f *commitFixture, _ *fakeJailImageRemote) {
			f.record.Dataset = ""
			_ = f.store.SaveJails(ctx, state.JailsFile{
				SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
			})
		}, want: ErrSourceUnavailable},
		{name: "remote failure", ref: "demo", configure: func(_ *commitFixture, r *fakeJailImageRemote) {
			r.diffErr = boom
		}, want: boom},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := newCommitFixture(t, nil)
			localRemote := &fakeJailImageRemote{}
			if tc.configure != nil {
				tc.configure(local, localRemote)
			}
			testCtx := ctx
			if tc.ctx != nil {
				testCtx = tc.ctx
			}
			_, err := newHelperImageService(t, local, localRemote).Diff(testCtx, tc.ref)
			if err == nil || !errors.Is(err, tc.want) {
				t.Fatalf("Diff error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHelperServiceExport(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	remote := &fakeJailImageRemote{exportData: []byte("archive-bytes")}
	service := newHelperImageService(t, fixture, remote)
	var output bytes.Buffer
	if err := service.Export(ctx, "demo", &output); err != nil {
		t.Fatalf("Export error: %v", err)
	}
	if output.String() != "archive-bytes" || remote.exportRequest.Jail.ID != fixture.record.ID ||
		len(fixture.store.events) != 1 || fixture.store.events[0].Action != "image.export" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess {
		t.Fatalf("output=%q request=%+v events=%+v", output.String(), remote.exportRequest,
			fixture.store.events)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	cases := []struct {
		name      string
		ctx       context.Context
		jail      string
		writer    io.Writer
		configure func(*commitFixture, *fakeJailImageRemote)
		want      error
		contains  string
	}{
		{name: "cancelled", ctx: cancelled, jail: "demo", writer: io.Discard, want: context.Canceled},
		{name: "nil writer", jail: "demo", want: ErrInvalidOptions},
		{name: "load jails", jail: "demo", writer: io.Discard,
			configure: func(f *commitFixture, _ *fakeJailImageRemote) { f.store.loadJailsErr = errBoom },
			want:      errBoom},
		{name: "missing jail", jail: "missing", writer: io.Discard, want: ErrJailNotFound},
		{name: "remote failure", jail: "demo", writer: io.Discard,
			configure: func(_ *commitFixture, r *fakeJailImageRemote) { r.exportErr = errBoom },
			want:      errBoom},
		{name: "failure event error", jail: "demo", writer: io.Discard,
			configure: func(f *commitFixture, r *fakeJailImageRemote) {
				r.exportErr = errBoom
				f.store.appendErr = errors.New("event failed")
			}, want: errBoom, contains: "event failed"},
		{name: "success event error", jail: "demo", writer: io.Discard,
			configure: func(f *commitFixture, _ *fakeJailImageRemote) { f.store.appendErr = errBoom },
			want:      errBoom},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := newCommitFixture(t, nil)
			localRemote := &fakeJailImageRemote{exportData: []byte("ok")}
			if tc.configure != nil {
				tc.configure(local, localRemote)
			}
			testCtx := ctx
			if tc.ctx != nil {
				testCtx = tc.ctx
			}
			err := newHelperImageService(t, local, localRemote).Export(testCtx, tc.jail, tc.writer)
			if err == nil || !errors.Is(err, tc.want) {
				t.Fatalf("Export error = %v, want %v", err, tc.want)
			}
			if tc.contains != "" && !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("Export error = %v, missing %q", err, tc.contains)
			}
		})
	}
}

func TestNewHelperServiceValidation(t *testing.T) {
	if _, err := NewHelperService(nil, &fakeJailImageRemote{}); err == nil {
		t.Fatal("nil store accepted")
	}
	if _, err := NewHelperService(state.New(t.TempDir()), nil); err == nil {
		t.Fatal("nil remote accepted")
	}
	fixture := newCommitFixture(t, nil)
	if service := newHelperImageService(t, fixture, &fakeJailImageRemote{}); service == nil {
		t.Fatal("valid helper service is nil")
	}
}

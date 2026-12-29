package image

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

type fakeMaterializer struct {
	record      jail.Image
	materialErr error
	removeErr   error
	requests    []MaterializeRequest
	archive     []byte
	removed     []string
	removeCalls int
}

func (f *fakeMaterializer) Materialize(
	_ context.Context, request MaterializeRequest, archivePath string,
) (jail.Image, error) {
	f.requests = append(f.requests, request)
	data, err := os.ReadFile(archivePath)
	if err != nil {
		return jail.Image{}, err
	}
	f.archive = data
	return f.record, f.materialErr
}

func (f *fakeMaterializer) Remove(_ context.Context, identity string, datasets []string) error {
	f.removeCalls++
	f.removed = append(f.removed, identity)
	f.removed = append(f.removed, datasets...)
	return f.removeErr
}

func materializeRequestFor(archive []byte) MaterializeRequest {
	digest := sha256.Sum256(archive)
	checksum := "sha256:" + hex.EncodeToString(digest[:])
	return MaterializeRequest{
		DatasetRoot: "zroot/harry", Identity: "freebsd:14.5-RELEASE@" + checksum,
		Repository: "freebsd", Tag: "14.5-RELEASE", Digest: checksum,
		SourceURL:    "https://download.freebsd.org/releases/amd64/amd64/14.5-RELEASE/base.txz",
		Architecture: "amd64", Release: "14.5-RELEASE-p5",
	}
}

func TestNewPullerWithMaterializerAndRemotePull(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive-bytes"))
	request := materializeRequestFor(fixture.archive)
	record := jail.Image{
		Identity: request.Identity, Repository: "freebsd", Tag: "14.5-RELEASE",
		Digest: request.Digest, Checksum: request.Digest, Kind: jail.ImagePulled,
		Dataset: "zroot/harry/images/remote", Snapshot: SnapshotName,
	}
	materializer := &fakeMaterializer{record: record}
	puller := NewPullerWithMaterializer(fixture.store, materializer)
	if puller.materializer != materializer || puller.extractor == nil {
		t.Fatal("NewPullerWithMaterializer did not retain the materializer")
	}
	puller.now = fixture.puller.now
	puller.createTemp = fixture.puller.createTemp
	puller.stat = fixture.puller.stat
	puller.newDownloader, puller.httpClient = fixture.puller.newDownloader, fixture.puller.httpClient
	puller.encodeIdentity = fixture.puller.encodeIdentity
	got, err := puller.Pull(context.Background(), "freebsd:14.5-RELEASE-p5", fixture.options)
	if err != nil {
		t.Fatalf("Pull error: %v", err)
	}
	if got.Identity != record.Identity || len(fixture.store.saved.Images) != 1 ||
		fixture.store.saved.Images[0].Identity != record.Identity {
		t.Fatalf("Pull = %+v, saved = %+v", got, fixture.store.saved)
	}
	if len(materializer.requests) != 1 || !bytes.Equal(materializer.archive, fixture.archive) {
		t.Fatalf("materializer requests = %+v archive = %q", materializer.requests, materializer.archive)
	}
	gotRequest := materializer.requests[0]
	if gotRequest.DatasetRoot != request.DatasetRoot || gotRequest.Identity != request.Identity ||
		gotRequest.Repository != request.Repository || gotRequest.Tag != request.Tag ||
		gotRequest.Digest != request.Digest || gotRequest.Architecture != request.Architecture ||
		gotRequest.Release != request.Release || !strings.HasPrefix(gotRequest.SourceURL, fixture.server.URL) ||
		len(fixture.datasets.calls) != 0 {
		t.Fatalf("request = %+v zfs calls = %v", gotRequest, fixture.datasets.calls)
	}

	fixture = newPullFixture(t, []byte("archive-bytes"))
	fixture.puller.materializer = &fakeMaterializer{materialErr: errors.New("materialize failed")}
	if _, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE-p5",
		fixture.options); err == nil || err.Error() != "materialize failed" {
		t.Fatalf("materialize failure = %v", err)
	}

	fixture = newPullFixture(t, []byte("archive-bytes"))
	saveFailure := &fakeMaterializer{record: record}
	fixture.puller.materializer = saveFailure
	fixture.store.saveErr = errors.New("save failed")
	if _, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE-p5",
		fixture.options); !errors.Is(err, fixture.store.saveErr) || saveFailure.removeCalls != 1 {
		t.Fatalf("save failure = %v removals = %d", err, saveFailure.removeCalls)
	}
	if strings.Join(saveFailure.removed, ",") != record.Identity+","+record.Dataset {
		t.Fatalf("removal arguments = %v", saveFailure.removed)
	}

	fixture = newPullFixture(t, []byte("archive-bytes"))
	cleanupFailure := &fakeMaterializer{record: record, removeErr: errors.New("remove failed")}
	fixture.puller.materializer = cleanupFailure
	fixture.store.saveErr = errors.New("save failed")
	if _, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE-p5",
		fixture.options); !errors.Is(err, cleanupFailure.removeErr) ||
		!strings.Contains(err.Error(), "removing partial dataset") {
		t.Fatalf("cleanup join error = %v", err)
	}
}

type failingTempFile struct {
	name     string
	closeErr error
}

func (f *failingTempFile) Name() string { return f.name }
func (f *failingTempFile) Close() error { return f.closeErr }

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

type failingSpoolFile struct {
	io.Writer
	closeErr error
}

func (f failingSpoolFile) Close() error { return f.closeErr }

func TestMaterializeStreamAndArchive(t *testing.T) {
	archive := []byte("verified archive")
	request := materializeRequestFor(archive)
	fixture := newPullFixture(t, archive)
	got, err := fixture.puller.MaterializeStream(
		context.Background(), request, bytes.NewReader(archive), "",
	)
	if err != nil {
		t.Fatalf("MaterializeStream error: %v", err)
	}
	if got.Identity != request.Identity || got.Digest != request.Digest ||
		got.Repository != "freebsd" || got.Tag != "14.5-RELEASE" ||
		got.Architecture != "amd64" || got.Release != "14.5-RELEASE-p5" ||
		!strings.HasPrefix(got.Dataset, "zroot/harry/images/") ||
		got.SizeBytes != int64(len(archive)) || fixture.extractor.calls != 1 {
		t.Fatalf("MaterializeStream = %+v calls = %d", got, fixture.extractor.calls)
	}
	assertNoTempFiles(t, fixture.options.DataDir)

	archivePath := filepath.Join(t.TempDir(), "base.txz")
	if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.puller.MaterializeArchive(context.Background(), request, archivePath); err != nil {
		t.Fatalf("MaterializeArchive error: %v", err)
	}
}

func TestMaterializeStreamErrors(t *testing.T) {
	archive := []byte("archive")
	request := materializeRequestFor(archive)
	fixture := newPullFixture(t, archive)
	if _, err := fixture.puller.MaterializeStream(
		context.Background(), request, nil, fixture.options.DataDir,
	); !errors.Is(err, ErrInvalidMaterialize) {
		t.Fatalf("nil archive error = %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fixture.puller.MaterializeStream(
		cancelled, request, bytes.NewReader(archive), fixture.options.DataDir,
	); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stream = %v", err)
	}
	boom := errors.New("boom")
	fixture.puller.createTemp = func(string, string) (tempFile, error) { return nil, boom }
	if _, err := fixture.puller.MaterializeStream(
		context.Background(), request, bytes.NewReader(archive), fixture.options.DataDir,
	); !errors.Is(err, boom) {
		t.Fatalf("create temp error = %v", err)
	}
	fixture.puller.createTemp = func(string, string) (tempFile, error) {
		return &failingTempFile{name: filepath.Join(t.TempDir(), "closed"), closeErr: boom}, nil
	}
	if _, err := fixture.puller.MaterializeStream(
		context.Background(), request, bytes.NewReader(archive), fixture.options.DataDir,
	); !errors.Is(err, boom) {
		t.Fatalf("close temp error = %v", err)
	}
	fixture.puller.createTemp = func(string, string) (tempFile, error) {
		return &failingTempFile{name: filepath.Join(t.TempDir(), "archive")}, nil
	}
	oldSpool := materializeSpoolFile
	defer func() { materializeSpoolFile = oldSpool }()
	materializeSpoolFile = func(string) (io.WriteCloser, error) { return nil, boom }
	if _, err := fixture.puller.MaterializeStream(
		context.Background(), request, bytes.NewReader(archive), fixture.options.DataDir,
	); !errors.Is(err, boom) {
		t.Fatalf("open spool error = %v", err)
	}
	materializeSpoolFile = func(string) (io.WriteCloser, error) {
		return failingSpoolFile{Writer: io.Discard, closeErr: boom}, nil
	}
	if _, err := fixture.puller.MaterializeStream(
		context.Background(), request, bytes.NewReader(archive), fixture.options.DataDir,
	); !errors.Is(err, boom) || !strings.Contains(err.Error(), "closing temporary archive") {
		t.Fatalf("close spool error = %v", err)
	}
	materializeSpoolFile = func(string) (io.WriteCloser, error) {
		return failingSpoolFile{Writer: io.Discard}, nil
	}
	if _, err := fixture.puller.MaterializeStream(
		context.Background(), request, failingReader{err: boom}, fixture.options.DataDir,
	); !errors.Is(err, boom) || !strings.Contains(err.Error(), "reading archive stream") {
		t.Fatalf("read stream error = %v", err)
	}
	materializeSpoolFile = oldSpool
	fixture.puller.createTemp = func(dir, _ string) (tempFile, error) {
		file, err := os.CreateTemp(dir, "archive")
		if err != nil {
			return nil, err
		}
		name := file.Name()
		return &failingTempFile{name: name}, file.Close()
	}
	fixture.puller.stat = func(string) (os.FileInfo, error) { return nil, boom }
	if _, err := fixture.puller.MaterializeStream(
		context.Background(), request, bytes.NewReader(archive), fixture.options.DataDir,
	); !errors.Is(err, boom) {
		t.Fatalf("stat error = %v", err)
	}
}

func TestMaterializeArchiveValidationErrors(t *testing.T) {
	archive := []byte("archive")
	valid := materializeRequestFor(archive)
	archivePath := filepath.Join(t.TempDir(), "base.txz")
	if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := newPullFixture(t, archive)
	if _, err := fixture.puller.MaterializeArchive(context.Background(), valid, archivePath); err != nil {
		t.Fatalf("base request failed: %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fixture.puller.MaterializeArchive(cancelled, valid, archivePath); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("cancelled archive = %v", err)
	}
	invalid := []struct {
		name   string
		mutate func(*MaterializeRequest)
		want   error
	}{
		{"empty root", func(r *MaterializeRequest) { r.DatasetRoot = " " }, ErrInvalidMaterialize},
		{"bad identity", func(r *MaterializeRequest) { r.Identity = "bad ref" }, ErrInvalidMaterialize},
		{"missing digest", func(r *MaterializeRequest) { r.Digest = "" }, ErrInvalidMaterialize},
		{"repository mismatch", func(r *MaterializeRequest) { r.Repository = "other" }, ErrInvalidMaterialize},
		{"tag mismatch", func(r *MaterializeRequest) { r.Tag = "other" }, ErrInvalidMaterialize},
		{"unsupported repository", func(r *MaterializeRequest) {
			digest := strings.TrimPrefix(r.Digest, "sha256:")
			r.Repository, r.Identity = "custom", "custom:14.5-RELEASE@sha256:"+digest
		}, ErrUnsupportedRepository},
		{"unsupported release", func(r *MaterializeRequest) {
			digest := strings.TrimPrefix(r.Digest, "sha256:")
			r.Tag, r.Identity = "latest", "freebsd:latest@sha256:"+digest
		}, ErrUnsupportedRelease},
		{"architecture", func(r *MaterializeRequest) { r.Architecture = "riscv64" }, ErrUnsupportedArchitecture},
		{"release", func(r *MaterializeRequest) { r.Release = "../14.5" }, ErrInvalidMaterialize},
		{"source url", func(r *MaterializeRequest) { r.SourceURL = "http://example.test" }, ErrInvalidMaterialize},
		{"malformed source url", func(r *MaterializeRequest) { r.SourceURL = "://" }, ErrInvalidMaterialize},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			request := valid
			tc.mutate(&request)
			_, err := fixture.puller.MaterializeArchive(context.Background(), request, archivePath)
			if err == nil {
				t.Fatal("invalid request accepted")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	badChecksum := filepath.Join(t.TempDir(), "bad.txz")
	if err := os.WriteFile(badChecksum, []byte("different"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.puller.MaterializeArchive(
		context.Background(), valid, badChecksum,
	); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("checksum mismatch = %v", err)
	}
	boom := errors.New("boom")
	fixture.puller.stat = func(string) (os.FileInfo, error) { return nil, boom }
	if _, err := fixture.puller.MaterializeArchive(context.Background(), valid, archivePath); !errors.Is(
		err, boom,
	) {
		t.Fatalf("stat failure = %v", err)
	}
	fixture.puller.stat = os.Stat
	fixture.puller.encodeIdentity = func(string) (string, error) { return "", boom }
	if _, err := fixture.puller.MaterializeArchive(context.Background(), valid, archivePath); !errors.Is(
		err, boom,
	) {
		t.Fatalf("encode failure = %v", err)
	}
}

package image

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/encode"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

type fakePullStore struct {
	images        state.ImagesFile
	jails         state.JailsFile
	lockCalls     int
	lockErrAt     int
	lockErr       error
	loadImages    func(int) (state.ImagesFile, error)
	loadImagesErr error
	loadJailsErr  error
	saveErr       error
	saved         state.ImagesFile
}

var _ state.Store = (*fakePullStore)(nil)

func (f *fakePullStore) Lock(context.Context) (state.Unlock, error) {
	f.lockCalls++
	if f.lockErr != nil && (f.lockErrAt == 0 || f.lockErrAt == f.lockCalls) {
		return nil, f.lockErr
	}
	return func() error { return nil }, nil
}

func (f *fakePullStore) LoadImages(context.Context) (state.ImagesFile, error) {
	if f.loadImages != nil {
		return f.loadImages(f.lockCalls)
	}
	if f.loadImagesErr != nil {
		return state.ImagesFile{}, f.loadImagesErr
	}
	return state.ImagesFile{
		SchemaVersion: state.SchemaVersion,
		Images:        append([]jail.Image(nil), f.images.Images...),
	}, nil
}

func (f *fakePullStore) SaveImages(_ context.Context, file state.ImagesFile) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = file
	return nil
}

func (f *fakePullStore) LoadJails(context.Context) (state.JailsFile, error) {
	if f.loadJailsErr != nil {
		return state.JailsFile{}, f.loadJailsErr
	}
	return f.jails, nil
}

func (f *fakePullStore) SaveJails(context.Context, state.JailsFile) error { return nil }
func (f *fakePullStore) LoadPorts(context.Context) (state.PortsFile, error) {
	return state.PortsFile{}, nil
}
func (f *fakePullStore) SavePorts(context.Context, state.PortsFile) error { return nil }
func (f *fakePullStore) AppendEvent(context.Context, state.Event) error   { return nil }

type fakePullZFS struct {
	exists       bool
	existsErr    error
	ensure       bool
	ensureErr    error
	destroyErr   error
	getErrAt     string
	getErr       error
	mounted      string
	mountpoint   string
	setErrAt     string
	setErr       error
	snapshotErr  error
	calls        []string
	destroyed    []string
	properties   map[string]string
	snapshotName string
}

var _ zfs.Manager = (*fakePullZFS)(nil)

func (f *fakePullZFS) EnsureDataset(_ context.Context, name string) (bool, error) {
	f.calls = append(f.calls, "ensure "+name)
	return f.ensure, f.ensureErr
}

func (f *fakePullZFS) Exists(_ context.Context, name string) (bool, error) {
	f.calls = append(f.calls, "exists "+name)
	return f.exists, f.existsErr
}

func (f *fakePullZFS) List(context.Context) ([]string, error) { return nil, nil }

func (f *fakePullZFS) Snapshot(_ context.Context, dataset, snapshot string) error {
	f.calls = append(f.calls, "snapshot "+dataset+"@"+snapshot)
	f.snapshotName = snapshot
	return f.snapshotErr
}

func (f *fakePullZFS) Clone(context.Context, string, string) error { return nil }
func (f *fakePullZFS) Mount(context.Context, string) error         { return nil }
func (f *fakePullZFS) Unmount(context.Context, string, bool) error { return nil }

func (f *fakePullZFS) Destroy(_ context.Context, dataset string, recursive bool) error {
	f.calls = append(f.calls, "destroy "+dataset)
	f.destroyed = append(f.destroyed, dataset)
	return f.destroyErr
}

func (f *fakePullZFS) Rename(context.Context, string, string) error { return nil }

func (f *fakePullZFS) GetProperty(_ context.Context, dataset, key string) (string, error) {
	f.calls = append(f.calls, "get "+key)
	if f.getErrAt == key {
		return "", f.getErr
	}
	switch key {
	case "mounted":
		if f.mounted == "" {
			return "yes", nil
		}
		return f.mounted, nil
	case "mountpoint":
		return f.mountpoint, nil
	default:
		return "", nil
	}
}

func (f *fakePullZFS) SetProperty(_ context.Context, dataset, key, value string) error {
	f.calls = append(f.calls, "set "+key+"="+value)
	if f.properties == nil {
		f.properties = map[string]string{}
	}
	f.properties[key] = value
	if f.setErrAt == key {
		return f.setErr
	}
	return nil
}

type fakePullExtractor struct {
	err     error
	archive string
	dest    string
	calls   int
}

func (f *fakePullExtractor) Extract(_ context.Context, archive, dest string) error {
	f.calls++
	f.archive = archive
	f.dest = dest
	return f.err
}

type fakePullDownloader struct {
	data  []byte
	err   error
	calls int
	url   string
	dest  string
}

func (f *fakePullDownloader) Download(_ context.Context, url, dest string) error {
	f.calls++
	f.url = url
	f.dest = dest
	if f.err != nil {
		return f.err
	}
	return os.WriteFile(dest, f.data, 0o600)
}

type fakeTempFile struct {
	name     string
	closeErr error
}

func (f *fakeTempFile) Name() string { return f.name }
func (f *fakeTempFile) Close() error { return f.closeErr }

type pullFixture struct {
	puller     *Puller
	datasets   *fakePullZFS
	store      *fakePullStore
	extractor  *fakePullExtractor
	downloader *fakePullDownloader
	server     *httptest.Server
	archive    []byte
	options    PullOptions
}

func newPullFixture(t *testing.T, archive []byte) *pullFixture {
	t.Helper()

	digest := sha256.Sum256(archive)
	manifest := fmt.Sprintf("base.txz\t%s\t30760\tbase\t\"Base system (MANDATORY)\"\ton\n", hex.EncodeToString(digest[:]))
	return newPullFixtureWithManifest(t, archive, manifest)
}

func newPullFixtureWithManifest(t *testing.T, archive []byte, manifest string) *pullFixture {
	t.Helper()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/MANIFEST"):
			_, _ = io.WriteString(w, manifest)
		case strings.HasSuffix(r.URL.Path, "/base.txz"):
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	datasets := &fakePullZFS{
		ensure:     true,
		mounted:    "yes",
		mountpoint: t.TempDir(),
	}
	store := &fakePullStore{}
	extractor := &fakePullExtractor{}
	downloader := &fakePullDownloader{data: archive}
	puller := NewPuller(datasets, store, server.Client(), extractor)
	puller.newDownloader = func(*http.Client, io.Writer) archiveDownloader {
		return downloader
	}
	puller.now = func() time.Time {
		return time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	}

	return &pullFixture{
		puller:     puller,
		datasets:   datasets,
		store:      store,
		extractor:  extractor,
		downloader: downloader,
		server:     server,
		archive:    archive,
		options: PullOptions{
			Mirror:       server.URL,
			DatasetRoot:  "zroot/azkaban",
			DataDir:      t.TempDir(),
			Architecture: "amd64",
		},
	}
}

func TestNewPullerDefaults(t *testing.T) {
	puller := NewPuller(nil, nil, nil, nil)
	if puller.httpClient == nil || puller.httpClient.Timeout != DefaultDownloadTimeout {
		t.Errorf("http client = %+v, want the bounded default", puller.httpClient)
	}
	if puller.extractor == nil {
		t.Error("extractor is nil")
	}
	if puller.newDownloader == nil || puller.encodeIdentity == nil || puller.createTemp == nil || puller.stat == nil || puller.now == nil {
		t.Error("a pull seam is nil")
	}
	if _, ok := puller.newDownloader(http.DefaultClient, io.Discard).(*Downloader); !ok {
		t.Error("newDownloader does not return a Downloader")
	}
}

func TestPullRegistersAnImage(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive-bytes"))

	image, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE-p5", fixture.options)
	if err != nil {
		t.Fatalf("Pull error: %v", err)
	}

	digest := sha256.Sum256(fixture.archive)
	checksum := "sha256:" + hex.EncodeToString(digest[:])
	if image.Identity != "freebsd:14.5-RELEASE@"+checksum {
		t.Errorf("Identity = %q", image.Identity)
	}
	if image.Repository != "freebsd" || image.Tag != "14.5-RELEASE" {
		t.Errorf("repository/tag = %q/%q", image.Repository, image.Tag)
	}
	if image.Digest != checksum || image.Checksum != checksum {
		t.Errorf("digest/checksum = %q/%q, want %q", image.Digest, image.Checksum, checksum)
	}
	if image.SizeBytes != int64(len(fixture.archive)) {
		t.Errorf("SizeBytes = %d, want %d", image.SizeBytes, len(fixture.archive))
	}
	if image.Architecture != "amd64" || image.Release != "14.5-RELEASE-p5" {
		t.Errorf("architecture/release = %q/%q", image.Architecture, image.Release)
	}
	if image.EncodingVersion != encode.Version || image.Snapshot != SnapshotName {
		t.Errorf("encoding/snapshot = %d/%q", image.EncodingVersion, image.Snapshot)
	}
	if !image.CreatedAt.Equal(fixture.puller.now()) {
		t.Errorf("CreatedAt = %v, want %v", image.CreatedAt, fixture.puller.now())
	}
	if !strings.HasPrefix(image.SourceURL, fixture.server.URL) || !strings.HasSuffix(image.SourceURL, "/amd64/amd64/14.5-RELEASE/base.txz") {
		t.Errorf("SourceURL = %q", image.SourceURL)
	}

	encoded, err := encode.Encode(image.Identity)
	if err != nil {
		t.Fatalf("Encode error: %v", err)
	}
	if image.Dataset != "zroot/azkaban/potions/"+encoded {
		t.Errorf("Dataset = %q", image.Dataset)
	}

	if len(fixture.store.saved.Images) != 1 || fixture.store.saved.Images[0].Identity != image.Identity {
		t.Errorf("saved images = %+v", fixture.store.saved.Images)
	}
	if fixture.extractor.calls != 1 || fixture.extractor.dest != fixture.datasets.mountpoint {
		t.Errorf("extractor calls = %d, dest = %q", fixture.extractor.calls, fixture.extractor.dest)
	}
	if fixture.downloader.calls != 1 {
		t.Errorf("downloader calls = %d, want 1", fixture.downloader.calls)
	}
	if fixture.datasets.properties["harry-potter:identity"] != image.Identity {
		t.Errorf("identity property = %q", fixture.datasets.properties["harry-potter:identity"])
	}
	if fixture.datasets.properties["harry-potter:encoding"] != "1" {
		t.Errorf("encoding property = %q", fixture.datasets.properties["harry-potter:encoding"])
	}
	if fixture.datasets.snapshotName != SnapshotName {
		t.Errorf("snapshot = %q, want %q", fixture.datasets.snapshotName, SnapshotName)
	}
	if len(fixture.datasets.destroyed) != 0 {
		t.Errorf("destroyed = %v, want none", fixture.datasets.destroyed)
	}

	wantCalls := []string{
		"exists " + image.Dataset,
		"ensure " + image.Dataset,
		"get mounted",
		"get mountpoint",
		"set harry-potter:identity=" + image.Identity,
		"set harry-potter:encoding=1",
		"snapshot " + image.Dataset + "@" + SnapshotName,
	}
	if strings.Join(fixture.datasets.calls, "\n") != strings.Join(wantCalls, "\n") {
		t.Errorf("zfs calls =\n%s\nwant\n%s", strings.Join(fixture.datasets.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	assertNoTempFiles(t, fixture.options.DataDir)
}

func TestPullUsesTheDefaultArchitectureAndProgress(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	fixture.puller.newDownloader = func(_ *http.Client, progress io.Writer) archiveDownloader {
		if progress == nil {
			t.Error("progress is nil")
		}
		return fixture.downloader
	}
	fixture.options.Architecture = ""
	fixture.options.Progress = &strings.Builder{}
	fixture.options.DataDir = ""

	image, err := fixture.puller.Pull(context.Background(), "freebsd:14.5", fixture.options)
	if err != nil {
		t.Fatalf("Pull error: %v", err)
	}
	if image.Architecture != runtime.GOARCH {
		t.Errorf("Architecture = %q, want %q", image.Architecture, runtime.GOARCH)
	}
	if image.Release != "14.5-RELEASE" {
		t.Errorf("Release = %q, want 14.5-RELEASE", image.Release)
	}
}

func TestPullIsIdempotentForTheSameDigest(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	digest := sha256.Sum256(fixture.archive)
	checksum := "sha256:" + hex.EncodeToString(digest[:])
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@" + checksum,
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     checksum,
		Dataset:    "zroot/azkaban/potions/existing",
	}
	fixture.store.images.Images = []jail.Image{existing}

	image, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Pull error: %v", err)
	}
	if image.Identity != existing.Identity || image.Dataset != existing.Dataset {
		t.Errorf("image = %+v, want the existing record", image)
	}
	if fixture.downloader.calls != 0 || fixture.extractor.calls != 0 {
		t.Error("idempotent pull downloaded or extracted")
	}
	if len(fixture.datasets.calls) != 0 {
		t.Errorf("zfs calls = %v, want none", fixture.datasets.calls)
	}
	if len(fixture.store.saved.Images) != 0 {
		t.Error("idempotent pull rewrote images.json")
	}
}

func TestPullRejectsADifferentDigestReferencedByAJail(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("b", 64),
	}
	fixture.store.images.Images = []jail.Image{existing}
	fixture.store.jails.Jails = []jail.Jail{{
		ID:    "a1b2c3d4e5",
		Name:  "demo",
		Image: jail.ImageRef{Identity: existing.Identity, Repository: existing.Repository, Tag: existing.Tag, Digest: existing.Digest},
	}}

	_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrImageInUse) {
		t.Fatalf("Pull error = %v, want ErrImageInUse", err)
	}
	if len(fixture.datasets.calls) != 0 || fixture.downloader.calls != 0 {
		t.Error("a rejected pull touched a dataset or downloaded the archive")
	}
}

func TestPullRejectsADifferentDigestWithoutAReference(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("b", 64),
	}
	fixture.store.images.Images = []jail.Image{
		{
			Identity:   "example.com/team/image:Tag@sha256:" + strings.Repeat("c", 64),
			Repository: "example.com/team/image",
			Tag:        "Tag",
			Digest:     "sha256:" + strings.Repeat("c", 64),
		},
		existing,
	}

	_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrImageDigestConflict) {
		t.Fatalf("Pull error = %v, want ErrImageDigestConflict", err)
	}
	if len(fixture.datasets.calls) != 0 || fixture.downloader.calls != 0 {
		t.Error("a rejected pull touched a dataset or downloaded the archive")
	}
}

func TestPullReportsChecksumFailures(t *testing.T) {
	t.Run("mismatch", func(t *testing.T) {
		fixture := newPullFixture(t, []byte("archive"))
		fixture.downloader.data = []byte("different")

		_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("Pull error = %v, want ErrChecksumMismatch", err)
		}
		if len(fixture.datasets.calls) != 0 {
			t.Errorf("zfs calls = %v, want none", fixture.datasets.calls)
		}
		assertNoTempFiles(t, fixture.options.DataDir)
	})

	t.Run("missing", func(t *testing.T) {
		manifest := "kernel.txz\t" + strings.Repeat("a", 64) + "\t1\tkernel\t\"Kernel\"\ton\n"
		fixture := newPullFixtureWithManifest(t, []byte("archive"), manifest)

		_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
		if !errors.Is(err, ErrChecksumUnavailable) {
			t.Fatalf("Pull error = %v, want ErrChecksumUnavailable", err)
		}
	})

	t.Run("manifest status", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(server.Close)
		fixture := newPullFixture(t, []byte("archive"))
		fixture.puller.httpClient = server.Client()
		fixture.options.Mirror = server.URL

		_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
		if !errors.Is(err, ErrChecksumUnavailable) {
			t.Fatalf("Pull error = %v, want ErrChecksumUnavailable", err)
		}
	})

	t.Run("manifest transport", func(t *testing.T) {
		fixture := newPullFixture(t, []byte("archive"))
		boom := errors.New("network down")
		fixture.puller.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, boom
		})}

		_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
		if !errors.Is(err, ErrChecksumUnavailable) || !strings.Contains(err.Error(), "network down") {
			t.Fatalf("Pull error = %v, want ErrChecksumUnavailable wrapping the transport error", err)
		}
	})
}

func TestPullReportsValidationFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		ref     string
		mutate  func(*pullFixture)
		wantErr error
	}{
		{
			name:    "invalid reference",
			ref:     "not a reference",
			wantErr: ErrInvalidIdentity,
		},
		{
			name:    "repository",
			ref:     "example.com/team/image:Tag",
			wantErr: ErrUnsupportedRepository,
		},
		{
			name:    "digest",
			ref:     "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
			wantErr: ErrInvalidIdentity,
		},
		{
			name:    "non-release tag",
			ref:     "freebsd:latest",
			wantErr: ErrUnsupportedRelease,
		},
		{
			name:    "unsupported release",
			ref:     "freebsd:14.4-RELEASE",
			wantErr: ErrUnsupportedRelease,
		},
		{
			name:    "architecture",
			ref:     "freebsd:14.5-RELEASE",
			mutate:  func(f *pullFixture) { f.options.Architecture = "riscv64" },
			wantErr: ErrUnsupportedArchitecture,
		},
		{
			name:    "mirror",
			ref:     "freebsd:14.5-RELEASE",
			mutate:  func(f *pullFixture) { f.options.Mirror = "http://mirror.example.com" },
			wantErr: ErrInvalidMirror,
		},
		{
			name:   "dataset root",
			ref:    "freebsd:14.5-RELEASE",
			mutate: func(f *pullFixture) { f.options.DatasetRoot = "" },
		},
		{
			name:   "encode",
			ref:    "freebsd:14.5-RELEASE",
			mutate: func(f *pullFixture) { f.puller.encodeIdentity = func(string) (string, error) { return "", boom } },
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newPullFixture(t, []byte("archive"))
			if testCase.mutate != nil {
				testCase.mutate(fixture)
			}
			_, err := fixture.puller.Pull(context.Background(), testCase.ref, fixture.options)
			if err == nil {
				t.Fatal("Pull returned no error")
			}
			if testCase.wantErr != nil && !errors.Is(err, testCase.wantErr) {
				t.Fatalf("Pull error = %v, want %v", err, testCase.wantErr)
			}
			if fixture.downloader.calls != 0 {
				t.Error("a rejected pull downloaded the archive")
			}
		})
	}
}

func TestPullReportsDownloadAndTemporaryFileFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		mutate func(*pullFixture)
	}{
		{
			name: "create temp",
			mutate: func(f *pullFixture) {
				f.puller.createTemp = func(string, string) (tempFile, error) { return nil, boom }
			},
		},
		{
			name: "close temp",
			mutate: func(f *pullFixture) {
				f.puller.createTemp = func(dir, _ string) (tempFile, error) {
					return &fakeTempFile{name: filepath.Join(dir, "base.txz"), closeErr: boom}, nil
				}
			},
		},
		{
			name:   "download",
			mutate: func(f *pullFixture) { f.downloader.err = boom },
		},
		{
			name: "stat",
			mutate: func(f *pullFixture) {
				f.puller.stat = func(string) (os.FileInfo, error) { return nil, boom }
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newPullFixture(t, []byte("archive"))
			testCase.mutate(fixture)
			_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, boom) {
				t.Fatalf("Pull error = %v, want %v", err, boom)
			}
			if len(fixture.datasets.calls) != 0 {
				t.Errorf("zfs calls = %v, want none", fixture.datasets.calls)
			}
			assertNoTempFiles(t, fixture.options.DataDir)
		})
	}
}

func TestPullRemovesAPartialDatasetOnFailure(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		mutate func(*pullFixture)
	}{
		{
			name:   "extract",
			mutate: func(f *pullFixture) { f.extractor.err = boom },
		},
		{
			name:   "identity property",
			mutate: func(f *pullFixture) { f.datasets.setErrAt = "harry-potter:identity"; f.datasets.setErr = boom },
		},
		{
			name:   "encoding property",
			mutate: func(f *pullFixture) { f.datasets.setErrAt = "harry-potter:encoding"; f.datasets.setErr = boom },
		},
		{
			name:   "snapshot",
			mutate: func(f *pullFixture) { f.datasets.snapshotErr = boom },
		},
		{
			name:   "save",
			mutate: func(f *pullFixture) { f.store.saveErr = boom },
		},
		{
			name:   "mount check",
			mutate: func(f *pullFixture) { f.datasets.getErrAt = "mounted"; f.datasets.getErr = boom },
		},
		{
			name:   "mountpoint",
			mutate: func(f *pullFixture) { f.datasets.getErrAt = "mountpoint"; f.datasets.getErr = boom },
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newPullFixture(t, []byte("archive"))
			testCase.mutate(fixture)
			_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, boom) {
				t.Fatalf("Pull error = %v, want %v", err, boom)
			}
			if len(fixture.datasets.destroyed) != 1 {
				t.Fatalf("destroyed = %v, want one partial dataset", fixture.datasets.destroyed)
			}
			if len(fixture.store.saved.Images) != 0 {
				t.Error("a failed pull registered an image")
			}
			assertNoTempFiles(t, fixture.options.DataDir)
		})
	}
}

func TestPullReportsDatasetFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name      string
		mutate    func(*pullFixture)
		wantErr   error
		wantCalls int
	}{
		{
			name:    "exists",
			mutate:  func(f *pullFixture) { f.datasets.existsErr = boom },
			wantErr: boom,
		},
		{
			name: "interrupted destroy",
			mutate: func(f *pullFixture) {
				f.datasets.exists = true
				f.datasets.destroyErr = boom
			},
			wantErr: boom,
		},
		{
			name:    "ensure",
			mutate:  func(f *pullFixture) { f.datasets.ensure = false; f.datasets.ensureErr = boom },
			wantErr: boom,
		},
		{
			name:    "not created",
			mutate:  func(f *pullFixture) { f.datasets.ensure = false },
			wantErr: ErrImageDatasetExists,
		},
		{
			name:    "not mounted",
			mutate:  func(f *pullFixture) { f.datasets.mounted = "no" },
			wantErr: ErrDatasetNotMounted,
		},
		{
			name:    "relative mountpoint",
			mutate:  func(f *pullFixture) { f.datasets.mountpoint = "relative" },
			wantErr: nil,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newPullFixture(t, []byte("archive"))
			testCase.mutate(fixture)
			_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if err == nil {
				t.Fatal("Pull returned no error")
			}
			if testCase.wantErr != nil && !errors.Is(err, testCase.wantErr) {
				t.Fatalf("Pull error = %v, want %v", err, testCase.wantErr)
			}
		})
	}
}

func TestPullRecoversAnInterruptedDataset(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	fixture.datasets.exists = true

	if _, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err != nil {
		t.Fatalf("Pull error: %v", err)
	}
	if len(fixture.datasets.destroyed) != 1 {
		t.Fatalf("destroyed = %v, want the interrupted dataset", fixture.datasets.destroyed)
	}
	if !strings.HasPrefix(strings.Join(fixture.datasets.calls, "\n"), "exists ") {
		t.Errorf("calls = %v", fixture.datasets.calls)
	}
}

func TestPullJoinsACleanupFailure(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	extractErr := errors.New("extract")
	destroyErr := errors.New("destroy")
	fixture.extractor.err = extractErr
	fixture.datasets.destroyErr = destroyErr

	_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, extractErr) || !errors.Is(err, destroyErr) {
		t.Fatalf("Pull error = %v, want both failures", err)
	}
}

func TestPullReportsStateFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		mutate func(*pullFixture)
	}{
		{
			name:   "lookup lock",
			mutate: func(f *pullFixture) { f.store.lockErrAt = 1; f.store.lockErr = boom },
		},
		{
			name:   "lookup images",
			mutate: func(f *pullFixture) { f.store.loadImagesErr = boom },
		},
		{
			name: "lookup jails",
			mutate: func(f *pullFixture) {
				f.store.images.Images = []jail.Image{{
					Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
					Repository: "freebsd", Tag: "14.5-RELEASE", Digest: "sha256:" + strings.Repeat("b", 64),
				}}
				f.store.loadJailsErr = boom
			},
		},
		{
			name:   "save lock",
			mutate: func(f *pullFixture) { f.store.lockErrAt = 2; f.store.lockErr = boom },
		},
		{
			name: "save images",
			mutate: func(f *pullFixture) {
				f.store.loadImages = func(call int) (state.ImagesFile, error) {
					if call == 2 {
						return state.ImagesFile{}, boom
					}
					return state.ImagesFile{SchemaVersion: state.SchemaVersion}, nil
				}
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newPullFixture(t, []byte("archive"))
			testCase.mutate(fixture)
			_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, boom) {
				t.Fatalf("Pull error = %v, want %v", err, boom)
			}
			if strings.HasPrefix(testCase.name, "save") && len(fixture.datasets.destroyed) != 1 {
				t.Errorf("destroyed = %v, want the partial dataset", fixture.datasets.destroyed)
			}
		})
	}
}

func TestPullHandlesAConcurrentRegistration(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	digest := sha256.Sum256(fixture.archive)
	checksum := "sha256:" + hex.EncodeToString(digest[:])
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@" + checksum,
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     checksum,
		Dataset:    "zroot/azkaban/potions/existing",
	}
	fixture.store.loadImages = func(call int) (state.ImagesFile, error) {
		if call == 2 {
			return state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{existing}}, nil
		}
		return state.ImagesFile{SchemaVersion: state.SchemaVersion}, nil
	}

	image, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Pull error: %v", err)
	}
	if image.Identity != existing.Identity {
		t.Errorf("image = %+v, want the concurrent record", image)
	}
	if len(fixture.datasets.destroyed) != 0 {
		t.Errorf("destroyed = %v, want none", fixture.datasets.destroyed)
	}
}

func TestPullHandlesAConcurrentTagConflict(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("b", 64),
	}
	fixture.store.loadImages = func(call int) (state.ImagesFile, error) {
		if call == 2 {
			return state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{existing}}, nil
		}
		return state.ImagesFile{SchemaVersion: state.SchemaVersion}, nil
	}
	fixture.store.jails.Jails = []jail.Jail{{
		ID:    "a1b2c3d4e5",
		Name:  "demo",
		Image: jail.ImageRef{Identity: existing.Identity, Repository: existing.Repository, Tag: existing.Tag, Digest: existing.Digest},
	}}

	_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrImageInUse) {
		t.Fatalf("Pull error = %v, want ErrImageInUse", err)
	}
	if len(fixture.datasets.destroyed) != 1 {
		t.Errorf("destroyed = %v, want the partial dataset", fixture.datasets.destroyed)
	}
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Errorf("%s has %d entries, want none: %v", dir, len(entries), entries)
	}
}

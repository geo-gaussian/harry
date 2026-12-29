package ops

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type backendDatasets struct {
	datasets          map[string]bool
	snapshots         map[string]bool
	mountpoints       map[string]string
	mounted           map[string]string
	defaultMountpoint string
	cloneMountpoint   string
	properties        map[string]string
	diff              []zfs.DiffEntry
	snapshotExistsErr error
	destroyErr        error
	calls             []string
}

func newBackendDatasets() *backendDatasets {
	return &backendDatasets{
		datasets: map[string]bool{}, snapshots: map[string]bool{},
		mountpoints: map[string]string{}, mounted: map[string]string{},
		properties: map[string]string{},
	}
}

func (d *backendDatasets) EnsureDataset(_ context.Context, name string) (bool, error) {
	d.calls = append(d.calls, "ensure:"+name)
	if d.datasets[name] {
		return false, nil
	}
	d.datasets[name] = true
	return true, nil
}

func (d *backendDatasets) Exists(_ context.Context, name string) (bool, error) {
	d.calls = append(d.calls, "exists:"+name)
	return d.datasets[name], nil
}

func (d *backendDatasets) List(context.Context) ([]string, error) { return nil, nil }

func (d *backendDatasets) Snapshot(_ context.Context, dataset, snapshot string) error {
	key := dataset + "@" + snapshot
	if d.snapshots[key] {
		return zfs.ErrExists
	}
	d.snapshots[key] = true
	return nil
}

func (d *backendDatasets) SnapshotExists(_ context.Context, dataset, snapshot string) (bool, error) {
	d.calls = append(d.calls, "snapshot-exists:"+dataset+"@"+snapshot)
	if d.snapshotExistsErr != nil {
		return false, d.snapshotExistsErr
	}
	return d.snapshots[dataset+"@"+snapshot], nil
}

func (d *backendDatasets) ListSnapshots(context.Context, string) ([]string, error) {
	return nil, nil
}

func (d *backendDatasets) Clone(_ context.Context, snapshot, target string) error {
	if !d.snapshots[snapshot] {
		return zfs.ErrNotFound
	}
	d.datasets[target] = true
	if d.cloneMountpoint != "" {
		d.mountpoints[target] = d.cloneMountpoint
	}
	return nil
}

func (d *backendDatasets) Diff(context.Context, string, string) ([]string, error) {
	return nil, nil
}

func (d *backendDatasets) SendReceive(_ context.Context, snapshot, target string) error {
	if !d.snapshots[snapshot] {
		return zfs.ErrNotFound
	}
	d.datasets[target] = true
	if index := strings.Index(snapshot, "@"); index >= 0 {
		d.snapshots[target+snapshot[index:]] = true
	}
	return nil
}

func (d *backendDatasets) DiffEntries(context.Context, string, string) ([]zfs.DiffEntry, error) {
	return append([]zfs.DiffEntry(nil), d.diff...), nil
}

func (d *backendDatasets) Mount(_ context.Context, dataset string) error {
	d.mounted[dataset] = "yes"
	return nil
}

func (d *backendDatasets) Unmount(_ context.Context, dataset string, _ bool) error {
	d.mounted[dataset] = "no"
	return nil
}

func (d *backendDatasets) Destroy(_ context.Context, dataset string, _ bool) error {
	d.calls = append(d.calls, "destroy:"+dataset)
	if d.destroyErr != nil {
		return d.destroyErr
	}
	if !d.datasets[dataset] {
		return zfs.ErrNotFound
	}
	delete(d.datasets, dataset)
	for key := range d.snapshots {
		if strings.HasPrefix(key, dataset+"@") {
			delete(d.snapshots, key)
		}
	}
	return nil
}

func (d *backendDatasets) DestroySnapshot(_ context.Context, dataset, snapshot string) error {
	delete(d.snapshots, dataset+"@"+snapshot)
	return nil
}

func (d *backendDatasets) Rename(context.Context, string, string) error { return nil }

func (d *backendDatasets) GetProperty(_ context.Context, dataset, key string) (string, error) {
	switch key {
	case "mounted":
		if value := d.mounted[dataset]; value != "" {
			return value, nil
		}
		return "yes", nil
	case "mountpoint":
		if value := d.mountpoints[dataset]; value != "" {
			return value, nil
		}
		return d.defaultMountpoint, nil
	default:
		return d.properties[dataset+"|"+key], nil
	}
}

func (d *backendDatasets) SetProperty(_ context.Context, dataset, key, value string) error {
	d.properties[dataset+"|"+key] = value
	return nil
}

type backendJails struct{}

func (*backendJails) Start(context.Context, jail.Params) (int, error) { return 0, nil }
func (*backendJails) List(context.Context) ([]jail.Runtime, error)    { return nil, nil }
func (*backendJails) Exec(context.Context, string, []string, bool) (runner.Result, error) {
	return runner.Result{}, nil
}
func (*backendJails) Stop(context.Context, string, string, time.Duration) error { return nil }
func (*backendJails) Remove(context.Context, string) error                      { return nil }
func (*backendJails) Unmount(context.Context, string) error                     { return nil }

type backendExtractor struct {
	calls int
	err   error
}

func (e *backendExtractor) Extract(context.Context, string, string) error {
	e.calls++
	return e.err
}

func backendArchive(t *testing.T) []byte {
	t.Helper()
	info, err := os.CreateTemp(t.TempDir(), "owner-*")
	if err != nil {
		t.Fatal(err)
	}
	name := info.Name()
	if err := info.Close(); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid := backendOwner(stat)
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	header := &tar.Header{
		Name: "file", Mode: 0o644, Size: 4, Typeflag: tar.TypeReg,
		ModTime: time.Now(), Uid: uid, Gid: gid,
	}
	if err := writer.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func backendOwner(info os.FileInfo) (int, int) {
	raw := info.Sys()
	if raw == nil {
		return 0, 0
	}
	value := reflect.ValueOf(raw)
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return 0, 0
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return 0, 0
	}
	uid, gid := value.FieldByName("Uid"), value.FieldByName("Gid")
	if !uid.IsValid() || !gid.IsValid() || !uid.CanUint() || !gid.CanUint() {
		return 0, 0
	}
	return int(uid.Uint()), int(gid.Uint())
}

func backendRecord(id string, dataset string) jail.Jail {
	return jail.Jail{
		ID: id, Name: "demo", State: jail.StateStopped, Dataset: dataset,
		Image: jail.ImageRef{
			Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
			Repository: "freebsd", Tag: "14.5-RELEASE", Digest: "sha256:" + strings.Repeat("a", 64),
		},
		RestartPolicy: jail.RestartNo, Hostname: "demo", RuntimeMode: jail.RuntimeEntryPoint,
		NetworkMode: jail.NetworkLoopbackAlias,
	}
}

func backendBaseImage() jail.Image {
	return jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository: "freebsd", Tag: "14.5-RELEASE", Digest: "sha256:" + strings.Repeat("a", 64),
		Kind: jail.ImagePulled, Dataset: "tank/harry/images/base", Snapshot: "base",
		EncodingVersion: 1, Config: jail.ImageConfig{},
	}
}

func TestImageOperationsMaterializeRemoveAndLookup(t *testing.T) {
	datasets := newBackendDatasets()
	root := t.TempDir()
	datasets.defaultMountpoint = root
	extractor := &backendExtractor{}
	operations := &imageOperations{
		datasets: datasets, jails: &backendJails{}, extractor: extractor, importLimit: 1024,
	}
	archive := []byte("archive")
	digest := sha256.Sum256(archive)
	checksum := "sha256:" + hex.EncodeToString(digest[:])
	params := helper.ImageMaterializeParams{
		DatasetRoot: "tank/harry", Identity: "freebsd:14.5-RELEASE@" + checksum,
		Repository: "freebsd", Tag: "14.5-RELEASE", Digest: checksum,
		SourceURL:    "https://download.freebsd.org/releases/amd64/amd64/14.5-RELEASE/base.txz",
		Architecture: "amd64", Release: "14.5-RELEASE",
	}
	record, err := operations.Materialize(context.Background(), params, bytes.NewReader(archive),
		t.TempDir())
	if err != nil || record.Identity != params.Identity || extractor.calls != 1 {
		t.Fatalf("Materialize = %+v, %v calls=%d", record, err, extractor.calls)
	}
	if _, err := operations.Materialize(context.Background(), helper.ImageMaterializeParams{},
		bytes.NewReader(archive), t.TempDir()); err == nil {
		t.Fatal("invalid materialize request succeeded")
	}
	if err := operations.Remove(context.Background(), helper.ImageRemoveParams{
		Identity: record.Identity, Datasets: []string{record.Dataset, "tank/harry/missing"},
	}); err != nil {
		t.Fatalf("Remove missing error = %v", err)
	}
	datasets.destroyErr = errors.New("destroy failed")
	if err := operations.Remove(context.Background(), helper.ImageRemoveParams{
		Identity: record.Identity, Datasets: []string{record.Dataset},
	}); !errors.Is(err, datasets.destroyErr) {
		t.Fatalf("Remove error = %v", err)
	}
	datasets.destroyErr = nil
	if _, _, err := operations.lookupLayer(context.Background(), "id", "ds", "snap"); err != nil {
		t.Fatalf("lookup missing = %v", err)
	}
	datasets.snapshots["ds@snap"] = true
	layer, exists, err := operations.lookupLayer(context.Background(), "id", "ds", "snap")
	if err != nil || !exists || layer.Identity != "id" || layer.Dataset != "ds" {
		t.Fatalf("lookup existing = %+v, %v, %v", layer, exists, err)
	}
	datasets.snapshotExistsErr = errors.New("snapshot check")
	if _, _, err := operations.lookupLayer(context.Background(), "id", "ds", "snap"); !errors.Is(
		err, datasets.snapshotExistsErr,
	) {
		t.Fatalf("lookup error = %v", err)
	}
}

func TestImageOperationsCommitDiffExportImport(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	datasets := newBackendDatasets()
	datasets.defaultMountpoint = root
	datasets.mountpoints["tank/harry/jails/a1b2c3d4e5"] = root
	datasets.cloneMountpoint = root
	datasets.snapshots["tank/harry/images/base@base"] = true
	datasets.datasets["tank/harry/jails/a1b2c3d4e5"] = true
	agree := "added"
	datasets.diff = []zfs.DiffEntry{{Path: filepath.Join(root, "file"), Kind: agree}}
	operations := &imageOperations{
		datasets: datasets, jails: &backendJails{}, extractor: &backendExtractor{},
		importLimit: 1 << 20,
	}
	record := backendRecord("a1b2c3d4e5", "tank/harry/jails/a1b2c3d4e5")
	base := backendBaseImage()
	commit, err := operations.Commit(ctx, helper.ImageCommitParams{
		Jail: record, Base: base, Tag: "demo:latest", Author: "Jane", Message: "message",
		Changes: []string{"ENV APP=1"}, DatasetRoot: "tank/harry",
	})
	if err != nil || commit.Image.Identity == "" || commit.Layer.Identity != commit.Image.Digest ||
		commit.LayerExists {
		t.Fatalf("Commit = %+v, %v", commit, err)
	}
	commitAgain, err := operations.Commit(ctx, helper.ImageCommitParams{
		Jail: record, Base: base, Tag: "demo:latest", Author: "Jane", Message: "message",
		Changes: []string{"ENV APP=1"}, DatasetRoot: "tank/harry",
	})
	if err != nil || commitAgain.Image.Digest != commit.Image.Digest || !commitAgain.LayerExists {
		t.Fatalf("second Commit = %+v, %v", commitAgain, err)
	}
	recordNamed := record
	recordNamed.ID = ""
	named := recordNamed
	if diff, err := operations.Diff(ctx, helper.ImageDiffParams{Jail: named, Base: base}); err != nil ||
		len(diff) != 1 || diff[0].Path != "/file" {
		t.Fatalf("Diff named = %+v, %v", diff, err)
	}
	if _, err := operations.Diff(ctx, helper.ImageDiffParams{
		Jail: record, Base: jail.Image{Identity: base.Identity},
	}); err == nil {
		t.Fatal("Diff missing base snapshot succeeded")
	}
	if _, err := operations.Commit(ctx, helper.ImageCommitParams{
		Jail: jail.Jail{ID: "a1b2c3d4e5", Name: "demo", State: "bad",
			Dataset: record.Dataset},
		Base: base, DatasetRoot: "tank/harry",
	}); err == nil {
		t.Fatal("Commit invalid state succeeded")
	}
	if _, err := operations.Commit(ctx, helper.ImageCommitParams{
		Jail: jail.Jail{Name: "missing"}, Base: base, DatasetRoot: "tank/harry",
	}); err == nil {
		t.Fatal("Commit missing named jail succeeded")
	}
	var archive bytes.Buffer
	if err := operations.Export(ctx, helper.ImageExportParams{Jail: named}, &archive); err != nil ||
		archive.Len() == 0 {
		t.Fatalf("Export = %d bytes, %v", archive.Len(), err)
	}
	if err := operations.Export(ctx, helper.ImageExportParams{
		Jail: jail.Jail{ID: "missing", Name: "missing", Dataset: "tank/harry/missing"},
	}, io.Discard); err == nil {
		t.Fatal("Export missing jail succeeded")
	}
	if _, err := operations.Import(ctx, helper.ImageImportParams{
		DatasetRoot: "tank/harry",
	}, nil, t.TempDir()); err == nil {
		t.Fatal("Import nil archive succeeded")
	}
	importArchive := backendArchive(t)
	imported, err := operations.Import(ctx, helper.ImageImportParams{
		DatasetRoot: "tank/harry", Tag: "imported:v1", Message: "message",
	}, bytes.NewReader(importArchive), t.TempDir())
	if err != nil || imported.LayerExists || imported.Image.Identity == "" ||
		imported.Layer.Identity != imported.Image.Digest {
		t.Fatalf("Import = %+v, %v", imported, err)
	}
	importedAgain, err := operations.Import(ctx, helper.ImageImportParams{
		DatasetRoot: "tank/harry", Tag: "imported:v2",
	}, bytes.NewReader(importArchive), t.TempDir())
	if err != nil || !importedAgain.LayerExists || importedAgain.Image.Digest != imported.Image.Digest {
		t.Fatalf("second Import = %+v, %v", importedAgain, err)
	}
	if _, err := operations.Import(ctx, helper.ImageImportParams{
		DatasetRoot: "tank/harry",
	}, bytes.NewReader([]byte("not a tar")), t.TempDir()); err == nil {
		t.Fatal("invalid import archive succeeded")
	}
}

func TestImageSpoolAndStreamWriter(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if _, err := spoolImageArchive(ctx, dir, nil, 10); !errors.Is(err, jailimage.ErrInvalidOptions) {
		t.Fatalf("nil archive error = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := spoolImageArchive(cancelled, dir, strings.NewReader("data"), 10); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("cancelled spool = %v", err)
	}
	oldCreate, oldClose := createImageSpool, closeImageSpool
	t.Cleanup(func() { createImageSpool, closeImageSpool = oldCreate, oldClose })
	createImageSpool = func(string, string) (*os.File, error) { return nil, errors.New("create") }
	if _, err := spoolImageArchive(ctx, dir, strings.NewReader("data"), 10); err == nil {
		t.Fatal("create spool error ignored")
	}
	createImageSpool = oldCreate
	if _, err := spoolImageArchive(ctx, dir, failingReader{}, 10); err == nil {
		t.Fatal("read spool error ignored")
	}
	if _, err := spoolImageArchive(ctx, dir, strings.NewReader("123456"), 4); !errors.Is(
		err, jailimage.ErrInvalidOptions,
	) {
		t.Fatalf("oversize spool = %v", err)
	}
	closeImageSpool = func(*os.File) error { return errors.New("close") }
	if _, err := spoolImageArchive(ctx, dir, strings.NewReader("data"), 10); err == nil {
		t.Fatal("close spool error ignored")
	}
	closeImageSpool = oldClose
	path, err := spoolImageArchive(ctx, dir, strings.NewReader("data"), 10)
	if err != nil {
		t.Fatalf("spool success = %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "data" {
		t.Fatalf("spooled data = %q, %v", data, err)
	}
	_ = os.Remove(path)

	var frames []protocol.StreamFrame
	streamer, err := NewStreamer("req-1", 2, func(_ context.Context, frame protocol.StreamFrame) error {
		frames = append(frames, frame)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	writer := &streamArchiveWriter{ctx: ctx, streamer: streamer}
	if count, err := writer.Write([]byte("abcd")); err != nil || count != 4 || len(frames) != 2 {
		t.Fatalf("stream writer = %d, %v frames=%+v", count, err, frames)
	}
	failing, _ := NewStreamer("req-1", 2, func(context.Context, protocol.StreamFrame) error {
		return errors.New("sink")
	})
	if _, err := (&streamArchiveWriter{ctx: ctx, streamer: failing}).Write([]byte("x")); err == nil {
		t.Fatal("stream writer ignored sink error")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read") }

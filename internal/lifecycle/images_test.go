package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/image"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

const testDigestA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const testDigestB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func testImage(ref, dataset string) jail.Image {
	parsed, err := image.Parse(ref)
	if err != nil {
		panic(err)
	}
	return jail.Image{
		Identity:   parsed.Identity,
		Repository: parsed.Repository,
		Tag:        parsed.Tag,
		Digest:     parsed.Digest,
		Dataset:    dataset,
	}
}

func TestImagesListSortsRegisteredImages(t *testing.T) {
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{
		testImage("freebsd:14.5-RELEASE@sha256:"+testDigestB, "zroot/azkaban/potions/two"),
		testImage("freebsd:14.4-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one"),
	}}}
	service := NewImages(store, &fakeRunZFS{}, nil)

	records, err := service.List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("List returned %d records", len(records))
	}
	if records[0].Tag != "14.4-RELEASE" || records[1].Tag != "14.5-RELEASE" {
		t.Errorf("records are not sorted by identity: %+v", records)
	}
}

func TestImagesListReportsLoadFailure(t *testing.T) {
	boom := errors.New("load")
	service := NewImages(&fakeRunStore{loadImagesErr: boom}, &fakeRunZFS{}, nil)

	if _, err := service.List(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want boom", err)
	}
}

func TestRemoveImageDestroysDatasetAndSnapshots(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	other := testImage("freebsd:14.4-RELEASE@sha256:"+testDigestB, "zroot/azkaban/potions/two")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target, other}}}
	recursive := false
	datasets := &fakeRunZFS{destroyFunc: func(_ context.Context, dataset string, value bool) error {
		recursive = value
		return nil
	}}
	service := NewImages(store, datasets, &stubReconciler{})

	removed, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE")
	if err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if removed.Identity != target.Identity {
		t.Errorf("removed = %q, want %q", removed.Identity, target.Identity)
	}
	if len(datasets.destroyed) != 1 || datasets.destroyed[0] != target.Dataset {
		t.Errorf("destroyed = %v", datasets.destroyed)
	}
	if !recursive {
		t.Error("Destroy was not recursive, so snapshots would survive")
	}
	if len(store.savedImages.Images) != 1 || store.savedImages.Images[0].Identity != other.Identity {
		t.Errorf("saved images = %+v", store.savedImages.Images)
	}
	if store.appends != 1 || store.events[0].Action != "image.rmi" || store.events[0].Subject != target.Identity {
		t.Errorf("events = %+v", store.events)
	}
}

func TestRemoveImageRefusesReferencedImage(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}
	datasets := &fakeRunZFS{}
	service := NewImages(store, datasets, &stubReconciler{records: []jail.Jail{
		{ID: "a1b2c3d4e5", Name: "web", Image: jail.ImageRef{Identity: target.Identity}},
		{ID: "bbbbbbbbbb", Name: "other", Image: jail.ImageRef{Repository: "other", Tag: "1"}},
	}})

	_, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE")
	if !errors.Is(err, ErrImageReferenced) {
		t.Fatalf("Remove error = %v, want ErrImageReferenced", err)
	}
	if !strings.Contains(err.Error(), "web (a1b2c3d4e5)") {
		t.Errorf("error does not name the jail: %v", err)
	}
	if len(datasets.destroyed) != 0 {
		t.Errorf("destroyed = %v, want no host changes", datasets.destroyed)
	}
	if store.imagesSaves != 0 {
		t.Errorf("imagesSaves = %d, want 0", store.imagesSaves)
	}
}

func TestRemoveImageRefusesReferencedImageByTagAndDigest(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}

	cases := []jail.ImageRef{
		{Repository: "freebsd", Tag: "14.5-RELEASE"},
		{Digest: target.Digest},
	}
	for _, ref := range cases {
		service := NewImages(store, &fakeRunZFS{}, &stubReconciler{records: []jail.Jail{{
			ID: "a1b2c3d4e5", Name: "web", Image: ref,
		}}})
		if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, ErrImageReferenced) {
			t.Errorf("ref %+v: Remove error = %v, want ErrImageReferenced", ref, err)
		}
	}
}

func TestRemoveImageReportsUnknownImage(t *testing.T) {
	service := NewImages(&fakeRunStore{}, &fakeRunZFS{}, &stubReconciler{})

	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, image.ErrImageNotFound) {
		t.Fatalf("Remove error = %v, want ErrImageNotFound", err)
	}
}

func TestRemoveImageToleratesMissingDataset(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}
	datasets := &fakeRunZFS{destroyFunc: func(context.Context, string, bool) error {
		return zfs.ErrNotFound
	}}
	service := NewImages(store, datasets, &stubReconciler{})

	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(store.savedImages.Images) != 0 {
		t.Errorf("saved images = %+v, want the record purged", store.savedImages.Images)
	}
}

func TestRemoveImageHandlesPartiallyCreatedImage(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}
	datasets := &fakeRunZFS{}
	service := NewImages(store, datasets, &stubReconciler{})

	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(datasets.destroyed) != 0 {
		t.Errorf("destroyed = %v, want no dataset command", datasets.destroyed)
	}
	if len(store.savedImages.Images) != 0 {
		t.Errorf("saved images = %+v, want the record purged", store.savedImages.Images)
	}
}

func TestRemoveImageReportsDestroyFailure(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	boom := errors.New("busy")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}
	service := NewImages(store, &fakeRunZFS{destroyErr: boom}, &stubReconciler{})

	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
	if store.imagesSaves != 0 {
		t.Error("record was purged after a failed destroy")
	}
}

func TestRemoveImageReportsSaveFailure(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	boom := errors.New("save")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}, saveImagesErr: boom}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})

	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
	if store.appends != 0 {
		t.Error("an event was appended after a failed save")
	}
}

func TestRemoveImageReportsEventFailure(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	boom := errors.New("event")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}, appendErr: boom}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})

	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
	if len(store.savedImages.Images) != 0 {
		t.Error("the record was not purged before the event failed")
	}
}

func TestRemoveImageReportsStateFailures(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")

	lockBoom := errors.New("lock")
	service := NewImages(&fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}, lockErr: lockBoom}, &fakeRunZFS{}, &stubReconciler{})
	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, lockBoom) {
		t.Errorf("lock error = %v, want boom", err)
	}

	loadBoom := errors.New("load")
	service = NewImages(&fakeRunStore{loadImagesErr: loadBoom}, &fakeRunZFS{}, &stubReconciler{})
	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, loadBoom) {
		t.Errorf("load error = %v, want boom", err)
	}

	reconcileBoom := errors.New("reconcile")
	service = NewImages(&fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}, &fakeRunZFS{}, &stubReconciler{err: reconcileBoom})
	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, reconcileBoom) {
		t.Errorf("reconcile error = %v, want boom", err)
	}

	jailsBoom := errors.New("jails")
	service = NewImages(&fakeRunStore{
		images:      state.ImagesFile{Images: []jail.Image{target}},
		loadJailsAt: map[int]error{0: jailsBoom},
	}, &fakeRunZFS{}, nil)
	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, jailsBoom) {
		t.Errorf("jail load error = %v, want boom", err)
	}
}

func TestRemoveImageWithoutReconcilerUsesStoredJails(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	store := &fakeRunStore{
		images: state.ImagesFile{Images: []jail.Image{target}},
		jails:  state.JailsFile{Jails: []jail.Jail{{ID: "a1b2c3d4e5", Name: "web", Image: jail.ImageRef{Identity: target.Identity}}}},
	}
	service := NewImages(store, &fakeRunZFS{}, nil)

	if _, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE"); !errors.Is(err, ErrImageReferenced) {
		t.Fatalf("Remove error = %v, want ErrImageReferenced", err)
	}
}

func TestRemoveAllImagesAttemptsEveryReference(t *testing.T) {
	target := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/one")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})

	removed, err := service.RemoveAll(context.Background(), []string{
		"freebsd:14.5-RELEASE",
		"freebsd:14.4-RELEASE",
	})
	if len(removed) != 1 || removed[0].Identity != target.Identity {
		t.Errorf("removed = %+v", removed)
	}
	if !errors.Is(err, image.ErrImageNotFound) {
		t.Fatalf("RemoveAll error = %v, want ErrImageNotFound", err)
	}
	if !strings.Contains(err.Error(), "freebsd:14.4-RELEASE") {
		t.Errorf("error does not name the failed reference: %v", err)
	}
}

func TestRenderImagesShowsIdentityDigestSizeAndAge(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	records := []jail.Image{{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + testDigestA,
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + testDigestA,
		SizeBytes:  1536,
		CreatedAt:  now.Add(-2 * time.Hour),
	}}

	var output bytes.Buffer
	if err := RenderImages(&output, records, now); err != nil {
		t.Fatalf("RenderImages error: %v", err)
	}
	for _, want := range []string{"IDENTITY", "DIGEST", "SIZE", "AGE", "freebsd:14.5-RELEASE@sha256:aaaaaaaa", "sha256:aaaaaaaaaaaa", "1.5KB", "2h"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("output missing %q:\n%s", want, output.String())
		}
	}
}

func TestRenderImagesHandlesMissingFields(t *testing.T) {
	var output bytes.Buffer
	records := []jail.Image{
		{Identity: "only:identity"},
		{Repository: "freebsd", Tag: "14.5-RELEASE"},
		{},
	}
	if err := RenderImages(&output, records, time.Now()); err != nil {
		t.Fatalf("RenderImages error: %v", err)
	}
	if !strings.Contains(output.String(), "only:identity") {
		t.Errorf("identity fallback missing:\n%s", output.String())
	}
	if !strings.Contains(output.String(), "freebsd:14.5-RELEASE") {
		t.Errorf("repository and tag fallback missing:\n%s", output.String())
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("output has %d lines, want 4:\n%s", len(lines), output.String())
	}
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) != 4 || fields[1] != "-" || fields[2] != "0B" || fields[3] != "-" {
			t.Errorf("empty values were not dashed: %v", fields)
		}
	}
}

func TestRenderImagesReportsWriteFailure(t *testing.T) {
	if err := RenderImages(failingLifecycleWriter{}, nil, time.Now()); err == nil {
		t.Fatal("RenderImages returned no error")
	}
}

type failingLifecycleWriter struct{}

func (failingLifecycleWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{
		0:       "0B",
		1023:    "1023B",
		1024:    "1.0KB",
		1536:    "1.5KB",
		1 << 20: "1.0MB",
		1 << 30: "1.0GB",
		1 << 40: "1.0TB",
		5 << 40: "5.0TB",
	}
	for size, want := range cases {
		if got := humanBytes(size); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", size, got, want)
		}
	}
}

func TestHumanAge(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		created time.Time
		want    string
	}{
		{time.Time{}, "-"},
		{now.Add(time.Minute), "0s"},
		{now.Add(-30 * time.Second), "30s"},
		{now.Add(-5 * time.Minute), "5m"},
		{now.Add(-3 * time.Hour), "3h"},
		{now.Add(-48 * time.Hour), "2d"},
		{now.Add(-2 * 365 * 24 * time.Hour), "2y"},
	}
	for _, testCase := range cases {
		if got := humanAge(now, testCase.created); got != testCase.want {
			t.Errorf("humanAge(%v) = %q, want %q", testCase.created, got, testCase.want)
		}
	}
}

func TestTagCreatesAliasWithoutCopyingLayers(t *testing.T) {
	created := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	source := jail.Image{
		Identity: "demo:latest@sha256:" + testDigestA, Repository: "demo", Tag: "latest",
		Digest: "sha256:" + testDigestA, Kind: jail.ImageBuilt, BaseImage: "base",
		Layers: []string{"layer-a"}, Dataset: "zroot/azkaban/layers/a", Snapshot: "layer",
		SizeBytes: 42, CreatedAt: created,
	}
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}}
	datasets := &fakeRunZFS{}
	service := NewImages(store, datasets, &stubReconciler{})

	got, err := service.Tag(context.Background(), "demo", "release")
	if err != nil {
		t.Fatalf("Tag error: %v", err)
	}
	if got.Identity != "release:latest@sha256:"+testDigestA || got.Repository != "release" ||
		got.Tag != "latest" || got.Digest != source.Digest || got.Kind != source.Kind ||
		got.BaseImage != source.BaseImage || len(got.Layers) != 1 || got.Layers[0] != "layer-a" ||
		got.Dataset != source.Dataset || got.Snapshot != source.Snapshot ||
		got.SizeBytes != source.SizeBytes || !got.CreatedAt.Equal(created) {
		t.Errorf("tagged record = %+v", got)
	}
	if len(store.images.Images) != 2 || store.images.Images[0].Identity != source.Identity {
		t.Errorf("images = %+v", store.images.Images)
	}
	if len(datasets.destroyed) != 0 {
		t.Errorf("tag called Destroy: %v", datasets.destroyed)
	}
	if store.lockCalls != 1 || store.appends != 1 || store.events[0].Action != state.ActionImageTag ||
		store.events[0].Subject != got.Identity {
		t.Errorf("lock=%d events=%+v", store.lockCalls, store.events)
	}
}

func TestTagMovesAliasAndIsIdempotent(t *testing.T) {
	source := testImage("demo:v2@sha256:"+testDigestA, "zroot/azkaban/layers/a")
	old := testImage("demo:v1@sha256:"+testDigestB, "zroot/azkaban/layers/b")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source, old}}}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})

	moved, err := service.Tag(context.Background(), "demo:v2", "demo:v1")
	if err != nil {
		t.Fatalf("Tag move error: %v", err)
	}
	if moved.Identity != "demo:v1@sha256:"+testDigestA || moved.Tag != "v1" ||
		moved.Digest != source.Digest {
		t.Errorf("moved record = %+v", moved)
	}
	if len(store.images.Images) != 2 {
		t.Fatalf("images after move = %+v", store.images.Images)
	}
	for _, record := range store.images.Images {
		if record.Tag == "v1" && record.Digest != source.Digest {
			t.Errorf("old target still present: %+v", record)
		}
	}
	if store.appends != 1 || store.events[0].Action != state.ActionImageMove {
		t.Errorf("move events = %+v", store.events)
	}

	idempotentStore := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{
		testImage("demo:latest@sha256:"+testDigestA, "zroot/azkaban/layers/a"),
		testImage("demo:v1@sha256:"+testDigestA, "zroot/azkaban/layers/a"),
	}}}
	service = NewImages(idempotentStore, &fakeRunZFS{}, &stubReconciler{})
	got, err := service.Tag(context.Background(), "demo", "demo:v1")
	if err != nil {
		t.Fatalf("idempotent Tag error: %v", err)
	}
	if got.Identity != "demo:v1@sha256:"+testDigestA {
		t.Errorf("idempotent record = %+v", got)
	}
	if idempotentStore.imagesSaves != 0 || idempotentStore.appends != 0 {
		t.Errorf("idempotent tag wrote state: saves=%d appends=%d",
			idempotentStore.imagesSaves, idempotentStore.appends)
	}
}

func TestTagWithoutDigestUsesTagIdentity(t *testing.T) {
	source := jail.Image{Identity: "demo:latest", Repository: "demo", Tag: "latest"}
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})

	got, err := service.Tag(context.Background(), "demo", "other")
	if err != nil {
		t.Fatalf("Tag error: %v", err)
	}
	if got.Identity != "other:latest" || got.Digest != "" || got.Repository != "other" {
		t.Errorf("tagged record = %+v", got)
	}
}

func TestTagRejectsInvalidRequests(t *testing.T) {
	source := testImage("demo:latest@sha256:"+testDigestA, "zroot/azkaban/layers/a")
	for _, target := range []string{"", "bad tag", "other:latest@sha256:" + testDigestA} {
		store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}}
		service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})
		if _, err := service.Tag(context.Background(), "demo", target); !errors.Is(err, image.ErrInvalidIdentity) {
			t.Errorf("Tag target %q error = %v, want ErrInvalidIdentity", target, err)
		}
		if store.lockCalls != 0 || store.imagesSaves != 0 || store.appends != 0 {
			t.Errorf("invalid target %q changed state", target)
		}
	}

	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})
	if _, err := service.Tag(context.Background(), "missing", "release"); !errors.Is(err, image.ErrImageNotFound) {
		t.Errorf("missing source error = %v, want ErrImageNotFound", err)
	}
	store = &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}}
	service = NewImages(store, &fakeRunZFS{}, &stubReconciler{})
	if _, err := service.Tag(context.Background(), "bad tag", "target"); !errors.Is(err, image.ErrInvalidIdentity) {
		t.Errorf("invalid source error = %v, want ErrInvalidIdentity", err)
	}
	if store.imagesSaves != 0 || store.appends != 0 {
		t.Error("invalid source changed state")
	}
}

func TestTagReportsStateAndEventFailures(t *testing.T) {
	source := testImage("demo:latest@sha256:"+testDigestA, "zroot/azkaban/layers/a")
	boom := errors.New("boom")
	cases := []struct {
		name  string
		store *fakeRunStore
	}{
		{name: "lock", store: &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}, lockErr: boom}},
		{name: "load", store: &fakeRunStore{loadImagesErr: boom}},
		{name: "save", store: &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}, saveImagesErr: boom}},
		{name: "event", store: &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{source}}, appendErr: boom}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service := NewImages(testCase.store, &fakeRunZFS{}, &stubReconciler{})
			if _, err := service.Tag(context.Background(), "demo", "release"); !errors.Is(err, boom) {
				t.Fatalf("Tag error = %v, want boom", err)
			}
		})
	}
}

func builtImage(ref string, base string, layers []string, dataset string) jail.Image {
	parsed, err := image.Parse(ref)
	if err != nil {
		panic(err)
	}
	return jail.Image{
		Identity: parsed.Identity, Repository: parsed.Repository, Tag: parsed.Tag,
		Digest: parsed.Digest, Kind: jail.ImageBuilt, BaseImage: base,
		Layers: append([]string(nil), layers...), Dataset: dataset, Snapshot: "layer",
	}
}

func TestImagesListKeepsBuiltTagAliasesAndRendersSharedRows(t *testing.T) {
	digest := "sha256:" + testDigestA
	v1 := builtImage("demo:v1@"+digest, "sha256:base", []string{digest}, "zroot/azkaban/layers/a")
	v2 := builtImage("demo:v2@"+digest, "sha256:base", []string{digest}, "zroot/azkaban/layers/a")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{v2, v1}}}
	records, err := NewImages(store, &fakeRunZFS{}, nil).List(context.Background())
	if err != nil || len(records) != 2 || records[0].Identity != v1.Identity || records[1].Identity != v2.Identity {
		t.Fatalf("List aliases = %+v, %v", records, err)
	}
	var output bytes.Buffer
	if err := RenderImages(&output, records, time.Now()); err != nil {
		t.Fatalf("RenderImages error: %v", err)
	}
	for _, want := range []string{v1.Identity, v2.Identity, "sha256:aaaaaaaaaaaa"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("rendered output missing %q:\n%s", want, output.String())
		}
	}
}

func TestRemoveImageTagAliasKeepsSharedLayers(t *testing.T) {
	digest := "sha256:" + testDigestA
	layer := jail.Layer{Identity: digest, Dataset: "zroot/azkaban/layers/a", Snapshot: "layer"}
	v1 := builtImage("demo:v1@"+digest, "sha256:base", []string{digest}, layer.Dataset)
	v2 := builtImage("demo:v2@"+digest, "sha256:base", []string{digest}, layer.Dataset)
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{v1, v2}, Layers: []jail.Layer{layer}}}
	datasets := &fakeRunZFS{}
	service := NewImages(store, datasets, &stubReconciler{})

	removed, err := service.Remove(context.Background(), "demo:v1")
	if err != nil {
		t.Fatalf("Remove alias error: %v", err)
	}
	if removed.Identity != v1.Identity {
		t.Errorf("removed = %+v", removed)
	}
	if len(store.savedImages.Images) != 1 || store.savedImages.Images[0].Identity != v2.Identity ||
		len(store.savedImages.Layers) != 1 {
		t.Errorf("saved images = %+v", store.savedImages)
	}
	if len(datasets.destroyed) != 0 {
		t.Errorf("alias removal destroyed datasets: %v", datasets.destroyed)
	}
	if store.appends != 1 || store.events[0].Action != "image.rmi" || store.events[0].Subject != v1.Identity {
		t.Errorf("events = %+v", store.events)
	}
}

func TestRemoveImageBuiltImageDestroysLayersTopToBottom(t *testing.T) {
	base := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/base")
	layerOne := jail.Layer{Identity: "sha256:" + strings.Repeat("b", 64), Dataset: "zroot/azkaban/layers/b", Snapshot: "layer"}
	layerTwo := jail.Layer{Identity: "sha256:" + strings.Repeat("c", 64), Dataset: "zroot/azkaban/layers/c", Snapshot: "layer"}
	target := builtImage("demo:latest@sha256:"+strings.Repeat("c", 64), base.Digest,
		[]string{layerOne.Identity, layerTwo.Identity}, layerTwo.Dataset)
	store := &fakeRunStore{images: state.ImagesFile{
		Images: []jail.Image{base, target}, Layers: []jail.Layer{layerOne, layerTwo},
	}}
	recursive := true
	datasets := &fakeRunZFS{destroyFunc: func(_ context.Context, dataset string, value bool) error {
		if !value {
			recursive = false
		}
		return nil
	}}
	service := NewImages(store, datasets, &stubReconciler{})

	removed, err := service.Remove(context.Background(), "demo")
	if err != nil {
		t.Fatalf("Remove built image error: %v", err)
	}
	if removed.Identity != target.Identity {
		t.Errorf("removed = %+v", removed)
	}
	want := []string{layerTwo.Dataset, layerOne.Dataset}
	if strings.Join(datasets.destroyed, ",") != strings.Join(want, ",") {
		t.Errorf("destroyed = %v, want %v", datasets.destroyed, want)
	}
	if !recursive {
		t.Error("layer destruction was not recursive")
	}
	if len(store.savedImages.Images) != 1 || store.savedImages.Images[0].Identity != base.Identity ||
		len(store.savedImages.Layers) != 0 {
		t.Errorf("saved images = %+v", store.savedImages)
	}
}

func TestRemoveImageBuiltImageKeepsLayerSharedWithAnotherImage(t *testing.T) {
	layerOne := jail.Layer{Identity: "sha256:" + strings.Repeat("b", 64), Dataset: "zroot/azkaban/layers/b", Snapshot: "layer"}
	layerTwo := jail.Layer{Identity: "sha256:" + strings.Repeat("c", 64), Dataset: "zroot/azkaban/layers/c", Snapshot: "layer"}
	target := builtImage("demo:latest@sha256:"+strings.Repeat("c", 64), "sha256:base",
		[]string{layerOne.Identity, layerTwo.Identity}, layerTwo.Dataset)
	other := builtImage("other:latest@sha256:"+strings.Repeat("b", 64), "sha256:base",
		[]string{layerOne.Identity}, layerOne.Dataset)
	store := &fakeRunStore{images: state.ImagesFile{
		Images: []jail.Image{target, other}, Layers: []jail.Layer{layerOne, layerTwo},
	}}
	datasets := &fakeRunZFS{}
	service := NewImages(store, datasets, &stubReconciler{})

	if _, err := service.Remove(context.Background(), "demo:latest"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(datasets.destroyed) != 1 || datasets.destroyed[0] != layerTwo.Dataset {
		t.Errorf("destroyed = %v, want only %s", datasets.destroyed, layerTwo.Dataset)
	}
	if len(store.savedImages.Layers) != 1 || store.savedImages.Layers[0].Identity != layerOne.Identity {
		t.Errorf("saved layers = %+v", store.savedImages.Layers)
	}
}

func TestRemoveImageRefusesDependentBuiltImage(t *testing.T) {
	base := testImage("freebsd:14.5-RELEASE@sha256:"+testDigestA, "zroot/azkaban/potions/base")
	layer := jail.Layer{Identity: "sha256:" + strings.Repeat("b", 64), Dataset: "zroot/azkaban/layers/b", Snapshot: "layer"}
	dependent := builtImage("demo:latest@sha256:"+strings.Repeat("b", 64), base.Digest,
		[]string{layer.Identity}, layer.Dataset)
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{base, dependent}, Layers: []jail.Layer{layer}}}
	datasets := &fakeRunZFS{}
	service := NewImages(store, datasets, &stubReconciler{})

	_, err := service.Remove(context.Background(), "freebsd:14.5-RELEASE")
	if !errors.Is(err, ErrImageReferenced) || !strings.Contains(err.Error(), dependent.Identity) {
		t.Fatalf("Remove error = %v, want ErrImageReferenced naming %s", err, dependent.Identity)
	}
	if len(datasets.destroyed) != 0 || store.imagesSaves != 0 || store.appends != 0 {
		t.Error("dependent image refusal changed state or datasets")
	}
}

func TestRemoveImageReportsMissingLayerAndDestroyFailure(t *testing.T) {
	missing := "sha256:" + strings.Repeat("d", 64)
	target := builtImage("demo:latest@"+missing, "sha256:base", []string{missing}, "zroot/azkaban/layers/d")
	store := &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}}}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})
	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, state.ErrStateCorrupt) ||
		!strings.Contains(err.Error(), "missing layer") {
		t.Fatalf("missing layer error = %v, want ErrStateCorrupt", err)
	}
	if store.imagesSaves != 0 || store.appends != 0 {
		t.Error("missing layer error changed state")
	}

	layer := jail.Layer{Identity: missing, Dataset: "zroot/azkaban/layers/d", Snapshot: "layer"}
	store = &fakeRunStore{images: state.ImagesFile{Images: []jail.Image{target}, Layers: []jail.Layer{layer}}}
	boom := errors.New("destroy")
	datasets := &fakeRunZFS{destroyErr: boom}
	service = NewImages(store, datasets, &stubReconciler{})
	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("destroy failure = %v, want boom", err)
	}
	if store.imagesSaves != 0 || store.appends != 0 {
		t.Error("destroy failure changed state")
	}
}

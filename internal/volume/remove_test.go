package volume

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

func TestRemoveVolumeByReferenceAndStorage(t *testing.T) {
	store := newFakeVolumeStore()
	target := existingVolume("d1e2f3a4b5", "data")
	other := existingVolume("e1e2f3a4b5", "other")
	store.volumes.Volumes = []jail.Volume{target, other}
	datasets := &fakeVolumeZFS{}
	service := newVolumeTestService(store, datasets)

	removed, err := service.Remove(context.Background(), "data")
	if err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if removed.ID != target.ID || len(store.saved.Volumes) != 1 || store.saved.Volumes[0].Name != "other" {
		t.Errorf("removed=%+v saved=%+v", removed, store.saved)
	}
	if strings.Join(datasets.destroyCalls, ",") != target.Dataset {
		t.Errorf("destroy calls = %v", datasets.destroyCalls)
	}
	if len(store.events) != 1 || store.events[0].Action != "volume.rm" ||
		store.events[0].Subject != target.ID || store.events[0].Detail["name"] != "data" {
		t.Errorf("events = %+v", store.events)
	}

	store = newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{target}
	datasets = &fakeVolumeZFS{destroyErr: zfs.ErrNotFound}
	service = newVolumeTestService(store, datasets)
	if _, err := service.Remove(context.Background(), target.ID); err != nil {
		t.Fatalf("Remove by id with missing dataset error: %v", err)
	}
	if len(store.saved.Volumes) != 0 {
		t.Errorf("record remained after removal: %+v", store.saved)
	}

	store = newFakeVolumeStore()
	emptyDataset := existingVolume("f1e2f3a4b5", "empty")
	emptyDataset.Dataset = ""
	store.volumes.Volumes = []jail.Volume{emptyDataset}
	datasets = &fakeVolumeZFS{}
	service = newVolumeTestService(store, datasets)
	if _, err := service.Remove(context.Background(), "empty"); err != nil {
		t.Fatalf("Remove empty dataset error: %v", err)
	}
	if len(datasets.destroyCalls) != 0 {
		t.Errorf("empty dataset called Destroy: %v", datasets.destroyCalls)
	}
}

func TestRemoveVolumeResolutionAndInUseProtection(t *testing.T) {
	store := newFakeVolumeStore()
	first := existingVolume("aaaaaaaaa1", "bbbbbbbbbb")
	second := existingVolume("bbbbbbbbbb", "other")
	store.volumes.Volumes = []jail.Volume{first, second}
	datasets := &fakeVolumeZFS{}
	service := newVolumeTestService(store, datasets)

	if _, err := service.Remove(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing error = %v", err)
	}
	if _, err := service.Remove(context.Background(), "bbbbbbbbbb"); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("ambiguous error = %v", err)
	}

	store = newFakeVolumeStore()
	target := existingVolume("d1e2f3a4b5", "data")
	store.volumes.Volumes = []jail.Volume{target}
	store.jails.Jails = []jail.Jail{
		{ID: "bbbbbbbbbb", Name: "web", Mounts: []jail.Mount{{VolumeName: "data"}}},
		{ID: "cccccccccc", Mounts: []jail.Mount{{VolumeName: "data"}}},
	}
	datasets = &fakeVolumeZFS{}
	service = newVolumeTestService(store, datasets)
	_, err := service.Remove(context.Background(), "data")
	if !errors.Is(err, ErrInUse) || !strings.Contains(err.Error(), "web (bbbbbbbbbb)") ||
		!strings.Contains(err.Error(), "cccccccccc") {
		t.Fatalf("in-use error = %v", err)
	}
	if len(datasets.destroyCalls) != 0 || store.saveCalls != 0 || len(store.events) != 0 {
		t.Error("in-use removal mutated storage or state")
	}
}

func TestRemoveVolumeFailures(t *testing.T) {
	boom := errors.New("boom")
	target := existingVolume("d1e2f3a4b5", "data")

	cases := []struct {
		name  string
		setup func(*fakeVolumeStore, *fakeVolumeZFS)
		want  error
	}{
		{
			name: "lock",
			setup: func(store *fakeVolumeStore, _ *fakeVolumeZFS) {
				store.lockErr = boom
			},
			want: boom,
		},
		{
			name: "load volumes",
			setup: func(store *fakeVolumeStore, _ *fakeVolumeZFS) {
				store.loadVolumesErr = boom
			},
			want: boom,
		},
		{
			name: "load jails",
			setup: func(store *fakeVolumeStore, _ *fakeVolumeZFS) {
				store.loadJailsErr = boom
			},
			want: boom,
		},
		{
			name: "destroy",
			setup: func(_ *fakeVolumeStore, datasets *fakeVolumeZFS) {
				datasets.destroyErr = boom
			},
			want: boom,
		},
		{
			name: "save volumes",
			setup: func(store *fakeVolumeStore, _ *fakeVolumeZFS) {
				store.saveVolumesErr = boom
			},
			want: boom,
		},
		{
			name: "append event",
			setup: func(store *fakeVolumeStore, _ *fakeVolumeZFS) {
				store.appendErr = boom
			},
			want: boom,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			store := newFakeVolumeStore()
			store.volumes.Volumes = []jail.Volume{target}
			datasets := &fakeVolumeZFS{}
			testCase.setup(store, datasets)
			service := newVolumeTestService(store, datasets)
			if _, err := service.Remove(context.Background(), "data"); !errors.Is(err, testCase.want) {
				t.Fatalf("Remove error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestRemoveAllContinuesAfterFailure(t *testing.T) {
	store := newFakeVolumeStore()
	target := existingVolume("d1e2f3a4b5", "data")
	store.volumes.Volumes = []jail.Volume{target}
	service := newVolumeTestService(store, &fakeVolumeZFS{})

	removed, err := service.RemoveAll(context.Background(), []string{"missing", "data"})
	if len(removed) != 1 || removed[0].Name != "data" {
		t.Errorf("removed = %+v", removed)
	}
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("RemoveAll error = %v, want missing ErrNotFound", err)
	}
	if len(store.saved.Volumes) != 0 || len(store.events) != 1 {
		t.Errorf("saved=%+v events=%+v", store.saved, store.events)
	}
}

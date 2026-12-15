package lifecycle

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/encode"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

type migrationRunZFS struct {
	*fakeRunZFS
	properties map[string]map[string]string
	renames    []string
}

func (z *migrationRunZFS) Exists(_ context.Context, name string) (bool, error) {
	_, ok := z.properties[name]
	return ok, nil
}

func (z *migrationRunZFS) GetProperty(_ context.Context, dataset, key string) (string, error) {
	return z.properties[dataset][key], nil
}

func (z *migrationRunZFS) Rename(_ context.Context, from, to string) error {
	z.renames = append(z.renames, from+" -> "+to)
	z.properties[to] = z.properties[from]
	delete(z.properties, from)
	return nil
}

func (z *migrationRunZFS) SetProperty(_ context.Context, dataset, key, value string) error {
	if z.properties[dataset] == nil {
		z.properties[dataset] = map[string]string{}
	}
	z.properties[dataset][key] = value
	return nil
}

func TestReconcileMigratesImagesWithTheBinaryEncoder(t *testing.T) {
	identity := "freebsd:14.5-RELEASE@sha256:abc123"
	component, err := encode.Encode(identity)
	if err != nil {
		t.Fatalf("encoding %q: %v", identity, err)
	}
	dataset := "zroot/azkaban/potions/" + component
	store := &fakeRunStore{
		images: state.ImagesFile{
			SchemaVersion: state.SchemaVersion,
			Images: []jail.Image{{
				Identity:        identity,
				Dataset:         dataset,
				Snapshot:        "base",
				EncodingVersion: 0,
			}},
		},
	}
	datasets := &migrationRunZFS{
		fakeRunZFS: &fakeRunZFS{datasets: []string{dataset}},
		properties: map[string]map[string]string{
			dataset: {"harry-potter:identity": identity},
		},
	}
	reconciler := NewReconciler(&fakeRunJail{}, datasets, store)

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}

	if len(datasets.renames) != 0 {
		t.Errorf("renames = %v, want none for the canonical name", datasets.renames)
	}
	if len(store.savedImages.Images) != 1 {
		t.Fatalf("saved images = %+v", store.savedImages.Images)
	}
	record := store.savedImages.Images[0]
	if record.Dataset != dataset || record.EncodingVersion != encode.Version {
		t.Errorf("record = %+v, want dataset %s version %d", record, dataset, encode.Version)
	}
	if got := datasets.properties[dataset]["harry-potter:encoding"]; got != strconv.Itoa(encode.Version) {
		t.Errorf("encoding property = %q, want %d", got, encode.Version)
	}
	if len(store.events) != 1 || store.events[0].Action != "encoding.migrate" || store.events[0].Subject != identity {
		t.Errorf("events = %+v", store.events)
	}
}

func TestReconcileReportsImageMigrationFailure(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())
	boom := errors.New("image migration")
	store.loadImagesErr = boom

	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Reconcile error = %v, want boom", err)
	}
}

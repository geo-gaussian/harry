package state

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
)

const migrationIdentity = "freebsd:14.5-RELEASE@sha256:abc123"

type identityEncoder func(string) (string, error)

func migrationTargetVersion() int { return encode.Version + 1 }

func migrationVersionTwoEncoder(string) (string, error) { return "version-two", nil }

type migrationDatasets struct {
	properties map[string]map[string]string
	renames    []string
	sets       []string
	existsErr  error
	getErr     error
	renameErr  error
	setErr     error
}

func newMigrationDatasets() *migrationDatasets {
	return &migrationDatasets{properties: make(map[string]map[string]string)}
}

func (d *migrationDatasets) seed(dataset, identity, version string) {
	properties := map[string]string{}
	if identity != "" {
		properties[imageIdentityProperty] = identity
	}
	if version != "" {
		properties[imageEncodingProperty] = version
	}
	d.properties[dataset] = properties
}

func (d *migrationDatasets) Exists(_ context.Context, name string) (bool, error) {
	if d.existsErr != nil {
		return false, d.existsErr
	}
	_, ok := d.properties[name]
	return ok, nil
}

func (d *migrationDatasets) Rename(_ context.Context, from, to string) error {
	d.renames = append(d.renames, from+" -> "+to)
	if d.renameErr != nil {
		return d.renameErr
	}
	if properties, ok := d.properties[from]; ok {
		delete(d.properties, from)
		d.properties[to] = properties
	}
	return nil
}

func (d *migrationDatasets) GetProperty(_ context.Context, dataset, key string) (string, error) {
	if d.getErr != nil {
		return "", d.getErr
	}
	return d.properties[dataset][key], nil
}

func (d *migrationDatasets) SetProperty(_ context.Context, dataset, key, value string) error {
	d.sets = append(d.sets, dataset+" "+key+"="+value)
	if d.setErr != nil {
		return d.setErr
	}
	if d.properties[dataset] == nil {
		d.properties[dataset] = map[string]string{}
	}
	d.properties[dataset][key] = value
	return nil
}

type failingMigrationStore struct {
	Store
	loadErr   error
	saveErr   error
	appendErr error
}

func (f *failingMigrationStore) LoadImages(ctx context.Context) (ImagesFile, error) {
	if f.loadErr != nil {
		return ImagesFile{}, f.loadErr
	}
	return f.Store.LoadImages(ctx)
}

func (f *failingMigrationStore) SaveImages(ctx context.Context, file ImagesFile) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	return f.Store.SaveImages(ctx, file)
}

func (f *failingMigrationStore) AppendEvent(ctx context.Context, event Event) error {
	if f.appendErr != nil {
		return f.appendErr
	}
	return f.Store.AppendEvent(ctx, event)
}

func migrationDatasetsPaths(t *testing.T) (oldDataset, newDataset string) {
	t.Helper()
	component, err := encode.Encode(migrationIdentity)
	if err != nil {
		t.Fatalf("encoding %q: %v", migrationIdentity, err)
	}
	return "zroot/harry/images/" + component, "zroot/harry/images/version-two"
}

func saveMigrationImages(t *testing.T, store Store, records ...jail.Image) {
	t.Helper()
	if err := store.SaveImages(context.Background(), ImagesFile{Images: records}); err != nil {
		t.Fatalf("saving images: %v", err)
	}
}

func oldMigrationImage(dataset string) jail.Image {
	return jail.Image{
		Identity:        migrationIdentity,
		Dataset:         dataset,
		Snapshot:        "base",
		EncodingVersion: 1,
	}
}

func readMigrationEvents(t *testing.T, dir string) []Event {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, EventsName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading events: %v", err)
	}
	events := make([]Event, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("decoding event %q: %v", line, err)
		}
		events = append(events, event)
	}
	return events
}

func TestMigrateImagesRenamesAnOlderDataset(t *testing.T) {
	oldDataset, newDataset := migrationDatasetsPaths(t)
	store := New(t.TempDir())
	saveMigrationImages(t, store, oldMigrationImage(oldDataset))
	datasets := newMigrationDatasets()
	datasets.seed(oldDataset, migrationIdentity, "1")

	if err := MigrateImages(context.Background(), store, datasets,
		migrationTargetVersion(), migrationVersionTwoEncoder); err != nil {
		t.Fatalf("MigrateImages error: %v", err)
	}

	file, err := store.LoadImages(context.Background())
	if err != nil {
		t.Fatalf("loading images: %v", err)
	}
	if len(file.Images) != 1 {
		t.Fatalf("images = %+v", file.Images)
	}
	record := file.Images[0]
	if record.Dataset != newDataset || record.EncodingVersion != migrationTargetVersion() {
		t.Errorf("record = %+v, want dataset %s version %d", record, newDataset, migrationTargetVersion())
	}
	if record.Snapshot != "base" || record.Identity != migrationIdentity {
		t.Errorf("record changed identity or snapshot: %+v", record)
	}

	if len(datasets.renames) != 1 || datasets.renames[0] != oldDataset+" -> "+newDataset {
		t.Errorf("renames = %v", datasets.renames)
	}
	if _, ok := datasets.properties[oldDataset]; ok {
		t.Errorf("old dataset %s still present", oldDataset)
	}
	if got := datasets.properties[newDataset]; got[imageIdentityProperty] != migrationIdentity ||
		got[imageEncodingProperty] != "2" {
		t.Errorf("new dataset properties = %+v", got)
	}
	if len(datasets.sets) != 1 || datasets.sets[0] != newDataset+" "+imageEncodingProperty+"=2" {
		t.Errorf("set calls = %v", datasets.sets)
	}

	events := readMigrationEvents(t, store.dir)
	if len(events) != 1 {
		t.Fatalf("events = %+v, want one migration event", events)
	}
	event := events[0]
	if event.Action != "encoding.migrate" || event.Subject != migrationIdentity || event.Outcome != OutcomeSuccess {
		t.Errorf("event = %+v", event)
	}
	if event.Detail["from_dataset"] != oldDataset || event.Detail["to_dataset"] != newDataset ||
		event.Detail["from_version"] != float64(1) || event.Detail["to_version"] != float64(2) {
		t.Errorf("event detail = %+v", event.Detail)
	}
}

func TestMigrateImagesIsIdempotentAfterMigration(t *testing.T) {
	oldDataset, newDataset := migrationDatasetsPaths(t)
	store := New(t.TempDir())
	saveMigrationImages(t, store, oldMigrationImage(oldDataset))
	datasets := newMigrationDatasets()
	datasets.seed(oldDataset, migrationIdentity, "1")

	for attempt := 1; attempt <= 2; attempt++ {
		if err := MigrateImages(context.Background(), store, datasets,
			migrationTargetVersion(), migrationVersionTwoEncoder); err != nil {
			t.Fatalf("attempt %d: MigrateImages error: %v", attempt, err)
		}
	}

	if len(datasets.renames) != 1 || len(datasets.sets) != 1 {
		t.Errorf("renames = %v, sets = %v, want one each", datasets.renames, datasets.sets)
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 1 {
		t.Errorf("events = %+v, want one", events)
	}
	file, err := store.LoadImages(context.Background())
	if err != nil {
		t.Fatalf("loading images: %v", err)
	}
	if file.Images[0].Dataset != newDataset || file.Images[0].EncodingVersion != migrationTargetVersion() {
		t.Errorf("record = %+v", file.Images[0])
	}
}

func TestMigrateImagesRecoversAfterRenameBeforeProperty(t *testing.T) {
	oldDataset, newDataset := migrationDatasetsPaths(t)
	store := New(t.TempDir())
	saveMigrationImages(t, store, oldMigrationImage(oldDataset))
	datasets := newMigrationDatasets()
	datasets.seed(newDataset, migrationIdentity, "1")

	if err := MigrateImages(context.Background(), store, datasets,
		migrationTargetVersion(), migrationVersionTwoEncoder); err != nil {
		t.Fatalf("MigrateImages error: %v", err)
	}

	if len(datasets.renames) != 0 {
		t.Errorf("renames = %v, want none", datasets.renames)
	}
	if len(datasets.sets) != 1 || datasets.sets[0] != newDataset+" "+imageEncodingProperty+"=2" {
		t.Errorf("set calls = %v", datasets.sets)
	}
	if got := datasets.properties[newDataset][imageEncodingProperty]; got != "2" {
		t.Errorf("encoding property = %q, want 2", got)
	}
	file, err := store.LoadImages(context.Background())
	if err != nil {
		t.Fatalf("loading images: %v", err)
	}
	if file.Images[0].Dataset != newDataset || file.Images[0].EncodingVersion != migrationTargetVersion() {
		t.Errorf("record = %+v", file.Images[0])
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 1 || events[0].Action != "encoding.migrate" {
		t.Errorf("events = %+v", events)
	}
}

func TestMigrateImagesRecoversAfterPropertyBeforeRecord(t *testing.T) {
	oldDataset, newDataset := migrationDatasetsPaths(t)
	store := New(t.TempDir())
	saveMigrationImages(t, store, oldMigrationImage(oldDataset))
	datasets := newMigrationDatasets()
	datasets.seed(newDataset, migrationIdentity, "2")

	if err := MigrateImages(context.Background(), store, datasets,
		migrationTargetVersion(), migrationVersionTwoEncoder); err != nil {
		t.Fatalf("MigrateImages error: %v", err)
	}

	if len(datasets.renames) != 0 {
		t.Errorf("renames = %v, want none", datasets.renames)
	}
	if len(datasets.sets) != 1 || datasets.sets[0] != newDataset+" "+imageEncodingProperty+"=2" {
		t.Errorf("set calls = %v", datasets.sets)
	}
	file, err := store.LoadImages(context.Background())
	if err != nil {
		t.Fatalf("loading images: %v", err)
	}
	if file.Images[0].Dataset != newDataset || file.Images[0].EncodingVersion != migrationTargetVersion() {
		t.Errorf("record = %+v", file.Images[0])
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 1 || events[0].Action != "encoding.migrate" {
		t.Errorf("events = %+v", events)
	}
}

func TestMigrateImagesLeavesMigratedRecordAlone(t *testing.T) {
	_, newDataset := migrationDatasetsPaths(t)
	record := oldMigrationImage(newDataset)
	record.EncodingVersion = migrationTargetVersion()
	store := New(t.TempDir())
	saveMigrationImages(t, store, record)
	datasets := newMigrationDatasets()
	datasets.seed(newDataset, migrationIdentity, "2")

	if err := MigrateImages(context.Background(), store, datasets,
		migrationTargetVersion(), migrationVersionTwoEncoder); err != nil {
		t.Fatalf("MigrateImages error: %v", err)
	}
	if len(datasets.renames) != 0 || len(datasets.sets) != 0 {
		t.Errorf("renames = %v, sets = %v, want none", datasets.renames, datasets.sets)
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

func TestMigrateImagesRefusesANewerEncodingVersion(t *testing.T) {
	oldDataset, _ := migrationDatasetsPaths(t)
	record := oldMigrationImage(oldDataset)
	record.EncodingVersion = encode.Version + 1
	store := New(t.TempDir())
	saveMigrationImages(t, store, record)
	datasets := newMigrationDatasets()
	datasets.seed(oldDataset, migrationIdentity, "2")

	err := MigrateImages(context.Background(), store, datasets, encode.Version, encode.Encode)
	if err == nil {
		t.Fatal("MigrateImages error = nil, want refusal")
	}
	if !errors.Is(err, ErrEncodingVersion) {
		t.Errorf("error = %v, want ErrEncodingVersion", err)
	}
	if !strings.Contains(err.Error(), "newer than this binary") {
		t.Errorf("error = %v, want a newer-version refusal", err)
	}
	if len(datasets.renames) != 0 || len(datasets.sets) != 0 {
		t.Errorf("renames = %v, sets = %v, want none", datasets.renames, datasets.sets)
	}
	if _, ok := datasets.properties[oldDataset]; !ok {
		t.Errorf("dataset %s was touched", oldDataset)
	}
	file, loadErr := store.LoadImages(context.Background())
	if loadErr != nil {
		t.Fatalf("loading images: %v", loadErr)
	}
	if file.Images[0].Dataset != oldDataset || file.Images[0].EncodingVersion != encode.Version+1 {
		t.Errorf("record changed: %+v", file.Images[0])
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

func TestMigrateImagesRefusesATargetWithDifferentIdentity(t *testing.T) {
	oldDataset, newDataset := migrationDatasetsPaths(t)
	store := New(t.TempDir())
	saveMigrationImages(t, store, oldMigrationImage(oldDataset))
	datasets := newMigrationDatasets()
	datasets.seed(oldDataset, migrationIdentity, "1")
	datasets.seed(newDataset, "other:1@sha256:zzz", "2")

	err := MigrateImages(context.Background(), store, datasets, migrationTargetVersion(), migrationVersionTwoEncoder)
	if err == nil {
		t.Fatal("MigrateImages error = nil, want refusal")
	}
	if !strings.Contains(err.Error(), "already exists with identity") {
		t.Errorf("error = %v, want a conflicting-identity refusal", err)
	}
	if len(datasets.renames) != 0 || len(datasets.sets) != 0 {
		t.Errorf("renames = %v, sets = %v, want none", datasets.renames, datasets.sets)
	}
	if datasets.properties[oldDataset][imageIdentityProperty] != migrationIdentity {
		t.Errorf("old dataset changed: %+v", datasets.properties[oldDataset])
	}
	if datasets.properties[newDataset][imageIdentityProperty] != "other:1@sha256:zzz" {
		t.Errorf("new dataset changed: %+v", datasets.properties[newDataset])
	}
	file, loadErr := store.LoadImages(context.Background())
	if loadErr != nil {
		t.Fatalf("loading images: %v", loadErr)
	}
	if file.Images[0].Dataset != oldDataset || file.Images[0].EncodingVersion != 1 {
		t.Errorf("record changed: %+v", file.Images[0])
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

func TestMigrateImagesReportsFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name     string
		arrange  func(t *testing.T, store *FileStore, datasets *migrationDatasets) (Store, identityEncoder)
		contains string
	}{
		{
			name: "load images",
			arrange: func(_ *testing.T, store *FileStore, _ *migrationDatasets) (Store, identityEncoder) {
				return &failingMigrationStore{Store: store, loadErr: boom}, migrationVersionTwoEncoder
			},
			contains: "loading images for migration",
		},
		{
			name: "missing dataset",
			arrange: func(t *testing.T, store *FileStore, _ *migrationDatasets) (Store, identityEncoder) {
				oldDataset, _ := migrationDatasetsPaths(t)
				record := oldMigrationImage(oldDataset)
				record.Dataset = ""
				record.Snapshot = ""
				saveMigrationImages(t, store, record)
				return store, migrationVersionTwoEncoder
			},
			contains: "no dataset to migrate",
		},
		{
			name: "encode identity",
			arrange: func(_ *testing.T, store *FileStore, _ *migrationDatasets) (Store, identityEncoder) {
				return store, func(string) (string, error) { return "", boom }
			},
			contains: "encoding identity at version",
		},
		{
			name: "check target dataset",
			arrange: func(_ *testing.T, store *FileStore, datasets *migrationDatasets) (Store, identityEncoder) {
				datasets.existsErr = boom
				return store, migrationVersionTwoEncoder
			},
			contains: "checking",
		},
		{
			name: "read target identity",
			arrange: func(_ *testing.T, store *FileStore, datasets *migrationDatasets) (Store, identityEncoder) {
				_, newDataset := migrationDatasetsPaths(t)
				datasets.seed(newDataset, migrationIdentity, "1")
				datasets.getErr = boom
				return store, migrationVersionTwoEncoder
			},
			contains: "reading the identity",
		},
		{
			name: "rename dataset",
			arrange: func(_ *testing.T, store *FileStore, datasets *migrationDatasets) (Store, identityEncoder) {
				datasets.renameErr = boom
				return store, migrationVersionTwoEncoder
			},
			contains: "renaming",
		},
		{
			name: "set encoding property",
			arrange: func(_ *testing.T, store *FileStore, datasets *migrationDatasets) (Store, identityEncoder) {
				datasets.setErr = boom
				return store, migrationVersionTwoEncoder
			},
			contains: "recording encoding version",
		},
		{
			name: "save images",
			arrange: func(_ *testing.T, store *FileStore, _ *migrationDatasets) (Store, identityEncoder) {
				return &failingMigrationStore{Store: store, saveErr: boom}, migrationVersionTwoEncoder
			},
			contains: "saving migrated image",
		},
		{
			name: "append event",
			arrange: func(_ *testing.T, store *FileStore, _ *migrationDatasets) (Store, identityEncoder) {
				return &failingMigrationStore{Store: store, appendErr: boom}, migrationVersionTwoEncoder
			},
			contains: "recording migration",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			oldDataset, _ := migrationDatasetsPaths(t)
			store := New(t.TempDir())
			saveMigrationImages(t, store, oldMigrationImage(oldDataset))
			datasets := newMigrationDatasets()
			datasets.seed(oldDataset, migrationIdentity, "1")
			wrapped, encoder := testCase.arrange(t, store, datasets)

			err := MigrateImages(context.Background(), wrapped, datasets, migrationTargetVersion(), encoder)
			if err == nil {
				t.Fatal("MigrateImages error = nil, want failure")
			}
			if !strings.Contains(err.Error(), testCase.contains) {
				t.Errorf("error = %v, want it to contain %q", err, testCase.contains)
			}
			if !errors.Is(err, boom) && testCase.name != "missing dataset" {
				t.Errorf("error = %v, want it to wrap boom", err)
			}
		})
	}
}

func TestMigrateImagesSkipsBuiltImageDatasets(t *testing.T) {
	store := New(t.TempDir())
	images, built := validBuiltImages()
	images.Images[0].EncodingVersion = migrationTargetVersion()
	built.EncodingVersion = 0
	images.Images[1] = built
	if err := store.SaveImages(context.Background(), images); err != nil {
		t.Fatalf("saving built images: %v", err)
	}
	datasets := newMigrationDatasets()
	if err := MigrateImages(context.Background(), store, datasets,
		migrationTargetVersion(), migrationVersionTwoEncoder); err != nil {
		t.Fatalf("MigrateImages built error: %v", err)
	}
	if len(datasets.renames) != 0 || len(datasets.sets) != 0 {
		t.Errorf("built image dataset migrated: renames=%v sets=%v", datasets.renames, datasets.sets)
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 0 {
		t.Errorf("events = %+v", events)
	}
}

func TestImagesSchemaMigrationFromV1(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	v1 := `{"schema_version":1,"images":[{"identity":"freebsd:14.5-RELEASE@sha256:0000",` +
		`"dataset":"zroot/harry/images/image","snapshot":"base","labels":{"legacy":"yes"}}]}`
	path := filepath.Join(dir, ImagesName)
	if err := os.WriteFile(path, []byte(v1), 0o600); err != nil {
		t.Fatalf("write v1: %v", err)
	}
	loaded, err := store.LoadImages(ctx)
	if err != nil {
		t.Fatalf("LoadImages v1: %v", err)
	}
	if loaded.SchemaVersion != ImagesSchemaVersion || len(loaded.Images) != 1 ||
		loaded.Images[0].Kind != jail.ImagePulled ||
		loaded.Images[0].Config.Labels["legacy"] != "yes" {
		t.Fatalf("v1 view = %+v", loaded)
	}
	if data, _ := os.ReadFile(path); string(data) != v1 {
		t.Error("LoadImages rewrote the v1 file")
	}
	if events := readMigrationEvents(t, dir); len(events) != 0 {
		t.Errorf("LoadImages appended events: %+v", events)
	}
	if err := MigrateImagesSchema(ctx, store); err != nil {
		t.Fatalf("MigrateImagesSchema: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read migrated: %v", err)
	}
	var migrated ImagesFile
	if err := json.Unmarshal(data, &migrated); err != nil {
		t.Fatalf("decode migrated: %v", err)
	}
	if migrated.SchemaVersion != ImagesSchemaVersion || migrated.Images[0].Kind != jail.ImagePulled ||
		migrated.Images[0].Config.Labels["legacy"] != "yes" {
		t.Errorf("migrated = %+v", migrated)
	}
	events := readMigrationEvents(t, dir)
	if len(events) != 1 || events[0].Action != ActionStateMigrate || events[0].Subject != ImagesName ||
		events[0].Detail["from_version"] != float64(1) || events[0].Detail["to_version"] != float64(3) ||
		events[0].Detail["images"] != float64(1) || events[0].Detail["layers"] != float64(0) {
		t.Errorf("migration events = %+v", events)
	}
	if err := store.MigrateImagesSchema(ctx); err != nil {
		t.Fatalf("second MigrateImagesSchema: %v", err)
	}
	if events := readMigrationEvents(t, dir); len(events) != 1 {
		t.Errorf("second migration appended events: %+v", events)
	}
	if err := store.SaveImages(ctx, migrated); err != nil {
		t.Fatalf("SaveImages v2: %v", err)
	}
	if events := readMigrationEvents(t, dir); len(events) != 1 {
		t.Errorf("v2 save appended migration: %+v", events)
	}
}

func TestImagesSchemaMigrationFailuresAndSave(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(t.TempDir()).LoadImages(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled LoadImages error = %v", err)
	}
	if err := New(t.TempDir()).SaveImages(ctx, ImagesFile{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled SaveImages error = %v", err)
	}
	if err := New(t.TempDir()).MigrateImagesSchema(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled MigrateImagesSchema error = %v", err)
	}
	cases := []struct {
		name     string
		content  string
		dirPath  bool
		want     error
		contains string
	}{
		{name: "corrupt", content: "{", want: ErrStateCorrupt},
		{name: "v1 with layers", content: `{"schema_version":1,"layers":[]}`, want: nil},
		{name: "v1 layers present", content: `{"schema_version":1,"layers":[{}]}`, want: ErrStateCorrupt},
		{name: "newer", content: `{"schema_version":9}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{"images":[]}`, want: ErrStateCorrupt},
		{name: "read error", dirPath: true, contains: "reading"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ImagesName)
			if testCase.dirPath {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(testCase.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := New(dir).LoadImages(context.Background())
			if testCase.contains != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.contains) {
					t.Fatalf("LoadImages error = %v", err)
				}
			} else if err != nil && testCase.want == nil {
				t.Fatalf("LoadImages error = %v", err)
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("LoadImages error = %v, want %v", err, testCase.want)
			}
		})
	}
	// SaveImages refuses to overwrite corrupt, newer or unreadable files.
	for _, testCase := range []struct {
		name    string
		content string
		dirPath bool
		want    error
	}{
		{name: "corrupt", content: "{", want: ErrStateCorrupt},
		{name: "newer", content: `{"schema_version":9}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{"images":[]}`, want: ErrStateCorrupt},
		{name: "read error", dirPath: true},
	} {
		t.Run("save "+testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ImagesName)
			if testCase.dirPath {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(testCase.content), 0o600); err != nil {
				t.Fatal(err)
			}
			err := New(dir).SaveImages(context.Background(), ImagesFile{SchemaVersion: 2})
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("SaveImages error = %v, want %v", err, testCase.want)
			}
			if testCase.want == nil && err == nil {
				t.Fatal("SaveImages returned no error")
			}
		})
	}
	// Append failure after writing v2 is reported.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ImagesName),
		[]byte(`{"schema_version":1,"images":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, EventsName), 0o700); err != nil {
		t.Fatal(err)
	}
	err := New(dir).SaveImages(context.Background(), ImagesFile{SchemaVersion: 2})
	if err == nil || !strings.Contains(err.Error(), "recording image state migration") {
		t.Fatalf("SaveImages append error = %v", err)
	}
	// MigrateImagesSchema rejects invalid v1 records without rewriting.
	dir = t.TempDir()
	path := filepath.Join(dir, ImagesName)
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"images":[{}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New(dir).MigrateImagesSchema(context.Background()); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("MigrateImagesSchema invalid error = %v", err)
	}
	if err := New(dir).SaveImages(context.Background(), ImagesFile{Images: []jail.Image{{Identity: ""}}}); !errors.Is(
		err,
		ErrStateCorrupt,
	) {
		t.Fatalf("SaveImages invalid error = %v", err)
	}
	// Write failure and a cancelled schema-context check are reported.
	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ImagesName+".tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := New(dir).SaveImages(context.Background(), ImagesFile{SchemaVersion: 2}); err == nil {
		t.Fatal("SaveImages returned no error when the temp path is a directory")
	}
	cancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, _, err := New(dir).imagesOnDiskVersion(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("imagesOnDiskVersion cancelled error = %v", err)
	}
	// The wrapper is a no-op for stores without schema metadata.
	if err := MigrateImagesSchema(context.Background(), struct{ Store }{New(t.TempDir())}); err != nil {
		t.Fatalf("wrapper no-op error = %v", err)
	}
}

package state

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func TestImagesSchemaMigrationFromV1(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	v1 := `{"schema_version":1,"images":[{"identity":"freebsd:14.5-RELEASE@sha256:0000","dataset":"zroot/azkaban/potions/image","snapshot":"base","labels":{"legacy":"yes"}}]}`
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
		events[0].Detail["from_version"] != float64(1) || events[0].Detail["to_version"] != float64(2) ||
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
	if err := New(dir).SaveImages(context.Background(), ImagesFile{Images: []jail.Image{{Identity: ""}}}); !errors.Is(err, ErrStateCorrupt) {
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

func TestBuildsStoreRoundtripAndFailures(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	missing, err := store.LoadBuilds(ctx)
	if err != nil || missing.SchemaVersion != BuildsSchemaVersion || len(missing.Builds) != 0 {
		t.Fatalf("missing builds = %+v, %v", missing, err)
	}
	record := validBuildRecord()
	if err := store.SaveBuilds(ctx, BuildsFile{SchemaVersion: 1, Builds: []jail.BuildRecord{record}}); err != nil {
		t.Fatalf("SaveBuilds: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, BuildsName))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("builds mode = %o", info.Mode().Perm())
	}
	loaded, err := store.LoadBuilds(ctx)
	if err != nil || len(loaded.Builds) != 1 || loaded.Builds[0].ID != record.ID {
		t.Fatalf("loaded builds = %+v, %v", loaded, err)
	}
	if err := store.SaveBuilds(ctx, BuildsFile{Builds: []jail.BuildRecord{{ID: "bad"}}}); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("SaveBuilds invalid error = %v", err)
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.LoadBuilds(cancelCtx); !errors.Is(err, context.Canceled) {
		t.Errorf("LoadBuilds cancelled error = %v", err)
	}
	if err := store.SaveBuilds(cancelCtx, BuildsFile{}); !errors.Is(err, context.Canceled) {
		t.Errorf("SaveBuilds cancelled error = %v", err)
	}
	for _, testCase := range []struct {
		name    string
		content string
		want    error
	}{
		{name: "corrupt", content: "{", want: ErrStateCorrupt},
		{name: "newer", content: `{"schema_version":2}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{"builds":[]}`, want: ErrStateCorrupt},
		{name: "invalid record", content: `{"schema_version":1,"builds":[{"id":"bad"}]}`, want: ErrStateCorrupt},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, BuildsName), []byte(testCase.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := New(dir).LoadBuilds(context.Background()); !errors.Is(err, testCase.want) {
				t.Fatalf("LoadBuilds error = %v, want %v", err, testCase.want)
			}
		})
	}
	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, BuildsName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir).LoadBuilds(context.Background()); err == nil {
		t.Fatal("LoadBuilds returned no error for a directory")
	}
}

func TestSafeDetailFiltersSensitiveKeys(t *testing.T) {
	if got := SafeDetail(nil); got != nil {
		t.Errorf("SafeDetail(nil) = %v", got)
	}
	if got := SafeDetail(map[string]any{"ENV": "secret", "token": "x"}); got != nil {
		t.Errorf("SafeDetail(all sensitive) = %v", got)
	}
	got := SafeDetail(map[string]any{
		"from_version": 1, "to_version": 2, "image": "demo:latest", "Value": "secret",
	})
	if len(got) != 3 || got["from_version"] != 1 || got["image"] != "demo:latest" {
		t.Errorf("SafeDetail = %v", got)
	}
	if _, ok := got["Value"]; ok {
		t.Error("SafeDetail kept a sensitive key")
	}
}

package state

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func writeStateFile(t *testing.T, dir, name string, value any) string {
	t.Helper()
	var data []byte
	switch typed := value.(type) {
	case string:
		data = []byte(typed)
	case []byte:
		data = typed
	default:
		var err error
		data, err = json.Marshal(value)
		if err != nil {
			t.Fatalf("marshalling %s: %v", name, err)
		}
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("writing %s: %v", name, err)
	}
	return path
}

func TestImagesSchemaMigrationFromV2(t *testing.T) {
	store := New(t.TempDir())
	ctx := context.Background()
	file, _ := validBuiltImages()
	file.SchemaVersion = imagesSchemaVersionV2
	path := writeStateFile(t, store.dir, ImagesName, file)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	loaded, err := store.LoadImages(ctx)
	if err != nil {
		t.Fatalf("LoadImages v2: %v", err)
	}
	if loaded.SchemaVersion != ImagesSchemaVersion || len(loaded.Images) != 2 || len(loaded.Layers) != 2 {
		t.Fatalf("v2 view = %+v", loaded)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("LoadImages rewrote v2 file: %v", err)
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 0 {
		t.Fatalf("LoadImages appended events: %+v", events)
	}

	if err := MigrateImagesSchema(ctx, store); err != nil {
		t.Fatalf("MigrateImagesSchema v2: %v", err)
	}
	events := readMigrationEvents(t, store.dir)
	if len(events) != 1 || events[0].Action != ActionStateMigrate || events[0].Subject != ImagesName ||
		events[0].Detail["from_version"] != float64(2) || events[0].Detail["to_version"] != float64(3) ||
		events[0].Detail["images"] != float64(2) || events[0].Detail["layers"] != float64(2) {
		t.Fatalf("v2 migration events = %+v", events)
	}
	if err := store.MigrateImagesSchema(ctx); err != nil {
		t.Fatalf("second MigrateImagesSchema: %v", err)
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 1 {
		t.Fatalf("second migration events = %+v", events)
	}
}

func TestImagesSchemaRejectsUnknownLayerParent(t *testing.T) {
	base := validPulledImage()
	layer := validLayer("d", "sha256:"+strings.Repeat("f", 64))
	file := ImagesFile{SchemaVersion: ImagesSchemaVersion, Images: []jail.Image{base}, Layers: []jail.Layer{layer}}
	err := file.validate("/state/images.json")
	if !errors.Is(err, ErrStateCorrupt) || !strings.Contains(err.Error(), "unknown parent") {
		t.Fatalf("validate error = %v, want unknown parent corruption", err)
	}
}

func TestImagesSchemaMigrationV2ValidationAndSaveErrors(t *testing.T) {
	ctx := context.Background()
	store := New(t.TempDir())
	invalid := validPulledImage()
	invalid.Identity = ""
	file, _ := validBuiltImages()
	file.SchemaVersion = imagesSchemaVersionV2
	file.Images[0] = invalid
	path := writeStateFile(t, store.dir, ImagesName, file)
	before, _ := os.ReadFile(path)
	if err := store.MigrateImagesSchema(ctx); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("MigrateImagesSchema invalid v2 error = %v, want ErrStateCorrupt", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("invalid v2 migration rewrote file")
	}

	cases := []struct {
		name     string
		content  any
		dirPath  bool
		want     error
		contains string
	}{
		{name: "corrupt", content: "{", want: ErrStateCorrupt},
		{name: "newer", content: `{"schema_version":4}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{}`, want: ErrStateCorrupt},
		{name: "v1 layers", content: `{"schema_version":1,"layers":[{"identity":""}]}`, want: ErrStateCorrupt},
		{name: "read error", dirPath: true, contains: "reading"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			if testCase.dirPath {
				if err := os.Mkdir(filepath.Join(dir, ImagesName), 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				writeStateFile(t, dir, ImagesName, testCase.content)
			}
			err := New(dir).SaveImages(ctx, ImagesFile{})
			if testCase.contains != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.contains) {
					t.Fatalf("SaveImages error = %v, want %q", err, testCase.contains)
				}
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("SaveImages error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestJailsSchemaMigrationFromV1(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	legacy := `{"schema_version":1,"jails":[{"id":"a1b2c3d4e5","name":"legacy","state":"stopped",` +
		`"runtime_mode":"entry-point","network_mode":"loopback-alias",` +
		`"mounts":[{"source":"/host/data","destination":"/data"}]}]}`
	path := writeStateFile(t, dir, JailsName, legacy)
	before, _ := os.ReadFile(path)

	loaded, err := store.LoadJails(ctx)
	if err != nil {
		t.Fatalf("LoadJails v1: %v", err)
	}
	if loaded.SchemaVersion != JailsSchemaVersion || loaded.Jails[0].RestartPolicy != jail.RestartNo ||
		loaded.Jails[0].Mounts[0].Type != jail.MountTypeBind ||
		loaded.Jails[0].Mounts[0].Origin != jail.MountOriginExplicit {
		t.Fatalf("legacy view = %+v", loaded)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("LoadJails rewrote v1 file")
	}
	if events := readMigrationEvents(t, dir); len(events) != 0 {
		t.Fatalf("LoadJails appended events: %+v", events)
	}

	if err := MigrateJailsSchema(ctx, store); err != nil {
		t.Fatalf("MigrateJailsSchema: %v", err)
	}
	events := readMigrationEvents(t, dir)
	if len(events) != 1 || events[0].Action != ActionStateMigrate || events[0].Subject != JailsName ||
		events[0].Detail["from_version"] != float64(1) || events[0].Detail["to_version"] != float64(2) ||
		events[0].Detail["jails"] != float64(1) {
		t.Fatalf("jail migration events = %+v", events)
	}
	file, err := store.LoadJails(ctx)
	if err != nil || file.SchemaVersion != JailsSchemaVersion {
		t.Fatalf("migrated LoadJails = %+v, %v", file, err)
	}
	if err := store.MigrateJailsSchema(ctx); err != nil {
		t.Fatalf("second MigrateJailsSchema: %v", err)
	}
	if events := readMigrationEvents(t, dir); len(events) != 1 {
		t.Fatalf("second jail migration events = %+v", events)
	}
	if err := store.SaveJails(ctx, file); err != nil {
		t.Fatalf("SaveJails current: %v", err)
	}
	if events := readMigrationEvents(t, dir); len(events) != 1 {
		t.Fatalf("current SaveJails appended events: %+v", events)
	}
}

func TestJailsSchemaMigrationMissingV2AndNoOpWrapper(t *testing.T) {
	ctx := context.Background()
	store := New(t.TempDir())
	if err := store.MigrateJailsSchema(ctx); err != nil {
		t.Fatalf("missing MigrateJailsSchema: %v", err)
	}
	if err := store.SaveJails(ctx, JailsFile{Jails: []jail.Jail{validJail()}}); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateJailsSchema(ctx); err != nil {
		t.Fatalf("current MigrateJailsSchema: %v", err)
	}
	if events := readMigrationEvents(t, store.dir); len(events) != 0 {
		t.Fatalf("current v2 migration events = %+v", events)
	}
	if err := MigrateJailsSchema(ctx, struct{ Store }{store}); err != nil {
		t.Fatalf("wrapper no-op error: %v", err)
	}
}

func TestJailsSchemaMigrationFailures(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := New(t.TempDir()).MigrateJailsSchema(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled MigrateJailsSchema error = %v, want context.Canceled", err)
	}

	cases := []struct {
		name     string
		content  string
		dirPath  bool
		invalid  bool
		want     error
		contains string
	}{
		{name: "corrupt JSON", content: "{", want: ErrStateCorrupt},
		{name: "newer schema", content: `{"schema_version":3}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{}`, want: ErrStateCorrupt},
		{name: "invalid v1 record", content: `{"schema_version":1,"jails":[{"id":"bad"}]}`, want: ErrStateCorrupt},
		{name: "read error", dirPath: true, contains: "reading"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, JailsName)
			if testCase.dirPath {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				writeStateFile(t, dir, JailsName, testCase.content)
			}
			err := New(dir).MigrateJailsSchema(ctx)
			if testCase.contains != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.contains) {
					t.Fatalf("MigrateJailsSchema error = %v, want %q", err, testCase.contains)
				}
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("MigrateJailsSchema error = %v, want %v", err, testCase.want)
			}
			if testCase.name == "invalid v1 record" {
				after, _ := os.ReadFile(path)
				if string(after) != testCase.content {
					t.Fatal("invalid v1 migration rewrote file")
				}
			}
		})
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, JailsName),
		[]byte(`{"schema_version":1,"jails":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, EventsName), 0o700); err != nil {
		t.Fatal(err)
	}
	err := New(dir).MigrateJailsSchema(ctx)
	if err == nil || !strings.Contains(err.Error(), "recording jail state migration") {
		t.Fatalf("migration append error = %v", err)
	}
}

func TestJailsSaveAndLoadMigrationEdges(t *testing.T) {
	ctx := context.Background()
	if err := New(t.TempDir()).SaveJails(ctx, JailsFile{
		SchemaVersion: SchemaVersion,
		Jails:         []jail.Jail{validJail()},
	}); err != nil {
		t.Fatalf("SaveJails legacy input: %v", err)
	}
	emptyPolicy := validJail()
	emptyPolicy.RestartPolicy = ""
	dir := t.TempDir()
	store := New(dir)
	if err := store.SaveJails(ctx, JailsFile{Jails: []jail.Jail{emptyPolicy}}); err != nil {
		t.Fatalf("SaveJails default restart policy: %v", err)
	}
	loaded, err := store.LoadJails(ctx)
	if err != nil || loaded.Jails[0].RestartPolicy != jail.RestartNo {
		t.Fatalf("defaulted restart policy = %+v, %v", loaded, err)
	}
	writeDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(writeDir, JailsName+".tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := New(writeDir).SaveJails(ctx, JailsFile{Jails: []jail.Jail{validJail()}}); err == nil {
		t.Fatal("SaveJails returned no error when the temp path is a directory")
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := New(t.TempDir()).SaveJails(cancelled, JailsFile{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled SaveJails error = %v, want context.Canceled", err)
	}
	if _, _, err := New(t.TempDir()).jailsOnDiskVersion(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled jailsOnDiskVersion error = %v, want context.Canceled", err)
	}
	if _, _, err := New(t.TempDir()).imagesOnDiskVersion(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled imagesOnDiskVersion error = %v, want context.Canceled", err)
	}

	cases := []struct {
		name     string
		content  any
		dirPath  bool
		want     error
		contains string
	}{
		{name: "corrupt", content: "{", want: ErrStateCorrupt},
		{name: "newer", content: `{"schema_version":3}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{"jails":[]}`, want: ErrStateCorrupt},
		{name: "read error", dirPath: true, contains: "reading"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			if testCase.dirPath {
				if err := os.Mkdir(filepath.Join(dir, JailsName), 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				writeStateFile(t, dir, JailsName, testCase.content)
			}
			err := New(dir).SaveJails(ctx, JailsFile{Jails: []jail.Jail{validJail()}})
			if testCase.contains != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.contains) {
					t.Fatalf("SaveJails error = %v, want %q", err, testCase.contains)
				}
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("SaveJails error = %v, want %v", err, testCase.want)
			}
		})
	}
}

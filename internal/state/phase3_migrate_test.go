package state

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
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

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
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

var schemaNow = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func validLayer(hexChar, parent string) jail.Layer {
	id := strings.Repeat(hexChar, 64)
	return jail.Layer{
		Identity:    "sha256:" + id,
		Parent:      parent,
		Mode:        "docker",
		Instruction: "COPY app /app",
		Dataset:     "zroot/azkaban/layers/" + id,
		Snapshot:    "layer",
		SizeBytes:   10,
		CreatedAt:   schemaNow,
	}
}

func validPulledImage() jail.Image {
	return jail.Image{
		Identity:        "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository:      "freebsd",
		Tag:             "14.5-RELEASE",
		Digest:          "sha256:" + strings.Repeat("a", 64),
		Kind:            jail.ImagePulled,
		Dataset:         "zroot/azkaban/potions/freebsd",
		Snapshot:        "base",
		EncodingVersion: 1,
	}
}

func validBuiltImages() (ImagesFile, jail.Image) {
	layerOne := validLayer("b", "freebsd:14.5-RELEASE@sha256:"+strings.Repeat("a", 64))
	layerTwo := validLayer("c", layerOne.Identity)
	built := jail.Image{
		Identity:   "demo:latest@sha256:" + strings.Repeat("c", 64),
		Repository: "demo",
		Tag:        "latest",
		Digest:     layerTwo.Identity,
		Kind:       jail.ImageBuilt,
		BaseImage:  layerOne.Parent,
		Layers:     []string{layerOne.Identity, layerTwo.Identity},
		Dataset:    layerTwo.Dataset,
		Snapshot:   "layer",
		Config: jail.ImageConfig{
			WorkDir: "/app",
			Labels:  map[string]string{"role": "web"},
		},
	}
	return ImagesFile{
		SchemaVersion: ImagesSchemaVersion,
		Images:        []jail.Image{validPulledImage(), built},
		Layers:        []jail.Layer{layerOne, layerTwo},
	}, built
}

func TestImagesFileValidationV2(t *testing.T) {
	valid, _ := validBuiltImages()
	if err := valid.validate("/state/images.json"); err != nil {
		t.Fatalf("valid v2 images error: %v", err)
	}
	skipped := valid.Images[1]
	skipped.Kind = jail.ImagePulled
	skipped.BaseImage = ""
	skipped.Layers = nil
	skipped.Dataset = ""
	skipped.Snapshot = ""
	if err := (ImagesFile{SchemaVersion: ImagesSchemaVersion, Images: []jail.Image{skipped}}).validate("x"); err != nil {
		t.Errorf("pulled v2 error: %v", err)
	}
	skippedLayer := valid.Layers[0]
	skippedLayer.Skipped = true
	skippedLayer.SkipPhase = "3"
	if err := validateLayer("x", skippedLayer); err != nil {
		t.Errorf("skipped layer error: %v", err)
	}
	skippedLayer.SkipPhase = "6"
	if err := validateLayer("x", skippedLayer); err != nil {
		t.Errorf("phase 6 skipped layer error: %v", err)
	}
	redacted := valid.Layers[0]
	redacted.Instruction = "ENV <redacted>"
	if err := validateLayer("x", redacted); err != nil {
		t.Fatalf("redacted ENV layer error: %v", err)
	}
	base := validPulledImage()
	digestParent := validLayer("d", base.Digest)
	digestParent.Dataset = "zroot/azkaban/layers/" + strings.Repeat("d", 64)
	if err := (ImagesFile{SchemaVersion: 2, Images: []jail.Image{base}, Layers: []jail.Layer{digestParent}}).validate("x"); err != nil {
		t.Fatalf("layer with image digest parent error: %v", err)
	}

	cases := []struct {
		name string
		file ImagesFile
	}{
		{name: "missing schema", file: ImagesFile{}},
		{name: "newer schema", file: ImagesFile{SchemaVersion: 3}},
		{name: "v1 with layers", file: ImagesFile{SchemaVersion: 1, Layers: []jail.Layer{valid.Layers[0]}}},
		{name: "duplicate layer", file: func() ImagesFile {
			f := valid
			f.Layers = append(append([]jail.Layer(nil), valid.Layers...), valid.Layers[0])
			return f
		}()},
		{name: "bad layer identity", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Identity = "bad"
			return f
		}()},
		{name: "empty layer parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Parent = ""
			return f
		}()},
		{name: "bad layer mode", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Mode = "other"
			return f
		}()},
		{name: "empty instruction", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = " "
			return f
		}()},
		{name: "unsafe instruction", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = "ENTRYPOINT\nbad"
			return f
		}()},
		{name: "long instruction", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = strings.Repeat("x", 513)
			return f
		}()},
		{name: "env instruction leak", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = "ENV SECRET=value"
			return f
		}()},
		{name: "bad layer snapshot", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Snapshot = "base"
			return f
		}()},
		{name: "negative size", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].SizeBytes = -1
			return f
		}()},
		{name: "zero created", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].CreatedAt = time.Time{}
			return f
		}()},
		{name: "bad skipped phase", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Skipped = true
			f.Layers[0].SkipPhase = "9"
			return f
		}()},
		{name: "not skipped phase", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].SkipPhase = "3"
			return f
		}()},
		{name: "layer dataset path", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Dataset = "layers/" + strings.Repeat("b", 64)
			return f
		}()},
		{name: "layer dataset unclean", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Dataset = "zroot/../layers/" + strings.Repeat("b", 64)
			return f
		}()},
		{name: "unknown layer parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[1].Parent = "sha256:" + strings.Repeat("f", 64)
			return f
		}()},
		{name: "missing image identity", file: ImagesFile{SchemaVersion: 2, Images: []jail.Image{{}}}},
		{name: "duplicate image identity", file: func() ImagesFile {
			f := valid
			f.Images = append(append([]jail.Image(nil), valid.Images...), valid.Images[0])
			return f
		}()},
		{name: "unknown image kind", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Kind = "other"
			return f
		}()},
		{name: "invalid image config", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Config.Env = map[string]string{"1BAD": "x"}
			return f
		}()},
		{name: "pulled with built fields", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].BaseImage = "base"
			return f
		}()},
		{name: "image dataset pair", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Snapshot = ""
			return f
		}()},
		{name: "image unclean dataset", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Dataset = "zroot/../potions/image"
			return f
		}()},
		{name: "built missing base", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].BaseImage = ""
			return f
		}()},
		{name: "built bad digest", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Digest = "bad"
			return f
		}()},
		{name: "built no layers", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Layers = nil
			return f
		}()},
		{name: "built repeated layer", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Layers = []string{f.Layers[0].Identity, f.Layers[0].Identity}
			return f
		}()},
		{name: "built missing layer", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Layers = []string{f.Layers[0].Identity, "sha256:" + strings.Repeat("d", 64)}
			return f
		}()},
		{name: "built first parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Parent = "other"
			return f
		}()},
		{name: "built later parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[1].Parent = f.Layers[0].Parent
			f.Images = append([]jail.Image(nil), valid.Images...)
			return f
		}()},
		{name: "built digest mismatch", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Digest = f.Layers[0].Identity
			return f
		}()},
		{name: "built top dataset mismatch", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Dataset = f.Layers[0].Dataset
			return f
		}()},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := testCase.file.validate("/state/images.json"); !errors.Is(err, ErrStateCorrupt) &&
				!errors.Is(err, ErrSchemaTooNew) {
				t.Fatalf("validate error = %v", err)
			}
		})
	}
}

func validBuildRecord() jail.BuildRecord {
	return jail.BuildRecord{
		ID:             "a1b2c3d4e5",
		SourcePath:     "/work/app/Jailfile",
		Mode:           "bsd",
		Step:           2,
		Parent:         "sha256:" + strings.Repeat("b", 64),
		WorkingDataset: "zroot/azkaban/build/a1b2c3d4e5",
		JailName:       "hp-build-a1b2c3d4e5",
		JailConfigPath: "/var/db/harry-potter/build/a1b2c3d4e5.conf",
		Address:        "10.0.0.9",
		StartedAt:      schemaNow,
		UpdatedAt:      schemaNow.Add(time.Second),
	}
}

func TestBuildsFileValidation(t *testing.T) {
	valid := BuildsFile{SchemaVersion: BuildsSchemaVersion, Builds: []jail.BuildRecord{validBuildRecord()}}
	if err := valid.validate("/state/builds.json"); err != nil {
		t.Fatalf("valid builds error: %v", err)
	}
	if err := (BuildsFile{SchemaVersion: BuildsSchemaVersion}).validate("/state/builds.json"); err != nil {
		t.Fatalf("empty builds error: %v", err)
	}
	cases := []struct {
		name string
		file BuildsFile
		want error
	}{
		{name: "newer schema", file: BuildsFile{SchemaVersion: 2}, want: ErrSchemaTooNew},
		{name: "missing schema", file: BuildsFile{}, want: ErrStateCorrupt},
		{name: "bad id", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].ID = "x"
			return f
		}(), want: ErrStateCorrupt},
		{name: "empty source", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].SourcePath = ""
			return f
		}(), want: ErrStateCorrupt},
		{name: "control source", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].SourcePath = "bad\npath"
			return f
		}(), want: ErrStateCorrupt},
		{name: "bad mode", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].Mode = "other"
			return f
		}(), want: ErrStateCorrupt},
		{name: "negative step", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].Step = -1
			return f
		}(), want: ErrStateCorrupt},
		{name: "empty parent", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].Parent = ""
			return f
		}(), want: ErrStateCorrupt},
		{name: "control parent", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].Parent = "bad\nparent"
			return f
		}(), want: ErrStateCorrupt},
		{name: "bad working dataset", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].WorkingDataset = "zroot/other/a1b2c3d4e5"
			return f
		}(), want: ErrStateCorrupt},
		{name: "bad staging", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].StagingSnapshot = "base"
			return f
		}(), want: ErrStateCorrupt},
		{name: "bad jail name", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].JailName = "hp-build-other"
			return f
		}(), want: ErrStateCorrupt},
		{name: "bad config path", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].JailConfigPath = "/tmp/a1b2c3d4e5.conf"
			return f
		}(), want: ErrStateCorrupt},
		{name: "control config", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].JailConfigPath = "/var/db/build/a1b2c3d4e5.conf\n"
			return f
		}(), want: ErrStateCorrupt},
		{name: "bad address", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].Address = "::1"
			return f
		}(), want: ErrStateCorrupt},
		{name: "zero started", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].StartedAt = time.Time{}
			return f
		}(), want: ErrStateCorrupt},
		{name: "non-utc updated", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].UpdatedAt = schemaNow.In(time.FixedZone("x", 3600))
			return f
		}(), want: ErrStateCorrupt},
		{name: "updated before started", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].UpdatedAt = schemaNow.Add(-time.Second)
			return f
		}(), want: ErrStateCorrupt},
		{name: "duplicate id", file: func() BuildsFile {
			f := valid
			first, second := validBuildRecord(), validBuildRecord()
			second.Address = "10.0.0.10"
			f.Builds = []jail.BuildRecord{first, second}
			return f
		}(), want: ErrStateCorrupt},
		{name: "bad working dataset empty", file: func() BuildsFile {
			f := valid
			f.Builds = []jail.BuildRecord{validBuildRecord()}
			f.Builds[0].WorkingDataset = ""
			return f
		}(), want: ErrStateCorrupt},
		{name: "duplicate dataset", file: func() BuildsFile {
			f := valid
			first, second := validBuildRecord(), validBuildRecord()
			second.ID = "b1b2c3d4e5"
			second.JailName = "hp-build-b1b2c3d4e5"
			second.JailConfigPath = "/var/db/harry-potter/build/b1b2c3d4e5.conf"
			second.Address = "10.0.0.10"
			f.Builds = []jail.BuildRecord{first, second}
			return f
		}(), want: ErrStateCorrupt},
		{name: "duplicate jail name", file: func() BuildsFile {
			f := valid
			first, second := validBuildRecord(), validBuildRecord()
			second.ID = "b1b2c3d4e5"
			second.WorkingDataset = "zroot/azkaban/build/b1b2c3d4e5"
			second.JailConfigPath = "/var/db/harry-potter/build/b1b2c3d4e5.conf"
			second.Address = "10.0.0.10"
			f.Builds = []jail.BuildRecord{first, second}
			return f
		}(), want: ErrStateCorrupt},
		{name: "duplicate config path", file: func() BuildsFile {
			f := valid
			first, second := validBuildRecord(), validBuildRecord()
			second.ID = "b1b2c3d4e5"
			second.WorkingDataset = "zroot/azkaban/build/b1b2c3d4e5"
			second.JailName = "hp-build-b1b2c3d4e5"
			second.Address = "10.0.0.10"
			f.Builds = []jail.BuildRecord{first, second}
			return f
		}(), want: ErrStateCorrupt},
		{name: "duplicate address", file: func() BuildsFile {
			f := valid
			first, second := validBuildRecord(), validBuildRecord()
			second.ID = "b1b2c3d4e5"
			second.WorkingDataset = "zroot/azkaban/build/b1b2c3d4e5"
			second.JailName = "hp-build-b1b2c3d4e5"
			second.JailConfigPath = "/var/db/harry-potter/build/b1b2c3d4e5.conf"
			f.Builds = []jail.BuildRecord{first, second}
			return f
		}(), want: ErrStateCorrupt},
		{name: "multiple builds", file: func() BuildsFile {
			f := valid
			first, second := validBuildRecord(), validBuildRecord()
			second.ID = "b1b2c3d4e5"
			second.WorkingDataset = "zroot/azkaban/build/b1b2c3d4e5"
			second.JailName = "hp-build-b1b2c3d4e5"
			second.JailConfigPath = "/var/db/harry-potter/build/b1b2c3d4e5.conf"
			second.Address = "10.0.0.10"
			f.Builds = []jail.BuildRecord{first, second}
			return f
		}(), want: ErrStateCorrupt},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := testCase.file.validate("/state/builds.json"); !errors.Is(err, testCase.want) {
				t.Fatalf("validate error = %v, want %v", err, testCase.want)
			}
		})
	}
	// Optional fields may be omitted on a valid record.
	optional := validBuildRecord()
	optional.JailName, optional.JailConfigPath, optional.Address = "", "", ""
	if err := (BuildsFile{SchemaVersion: 1, Builds: []jail.BuildRecord{optional}}).validate("x"); err != nil {
		t.Errorf("optional fields rejected: %v", err)
	}
}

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

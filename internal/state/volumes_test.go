package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

func validVolume() jail.Volume {
	return jail.Volume{
		ID:         "d1e2f3a4b5",
		Name:       "data",
		Driver:     "zfs",
		Dataset:    "zroot/harry/volumes/data",
		Mountpoint: "/zroot/harry/volumes/data",
		SizeBytes:  1048576,
		Options:    map[string]string{"compression": "lz4"},
		Labels:     map[string]string{"example.env": "dev"},
		Scope:      "local",
		CreatedAt:  time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
	}
}

func TestVolumesFileValidate(t *testing.T) {
	anonymous := validVolume()
	anonymous.ID = "e1e2f3a4b5"
	anonymous.Name = "anonymous-1"
	anonymous.Driver = "local"
	anonymous.Dataset = "zroot/volumes/anonymous-1"
	anonymous.Mountpoint = "/zroot/volumes/anonymous-1"
	anonymous.Anonymous = true
	anonymous.Scope = ""

	duplicateID := validVolume()
	duplicateID.Name = "other"
	duplicateID.Dataset = "zroot/harry/volumes/other"
	duplicateID.Mountpoint = "/zroot/harry/volumes/other"

	duplicateDataset := validVolume()
	duplicateDataset.ID = "e1e2f3a4b5"
	duplicateDataset.Name = "other"

	cases := []struct {
		name string
		file VolumesFile
		want error
	}{
		{
			name: "valid zfs volume",
			file: VolumesFile{SchemaVersion: VolumesSchemaVersion, Volumes: []jail.Volume{validVolume()}},
		},
		{
			name: "valid local anonymous volume",
			file: VolumesFile{SchemaVersion: VolumesSchemaVersion, Volumes: []jail.Volume{anonymous}},
		},
		{name: "empty", file: VolumesFile{SchemaVersion: VolumesSchemaVersion}},
		{name: "newer schema", file: VolumesFile{SchemaVersion: 2}, want: ErrSchemaTooNew},
		{name: "missing schema", file: VolumesFile{SchemaVersion: 0}, want: ErrStateCorrupt},
		{
			name: "invalid id",
			file: VolumesFile{SchemaVersion: 1, Volumes: []jail.Volume{mutableVolume(func(v *jail.Volume) { v.ID = "bad" })}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate id",
			file: VolumesFile{SchemaVersion: 1, Volumes: []jail.Volume{validVolume(), duplicateID}},
			want: ErrStateCorrupt,
		},
		{
			name: "invalid name",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Name = "-bad" })},
			},
			want: ErrStateCorrupt,
		},
		{name: "duplicate name", file: VolumesFile{SchemaVersion: 1, Volumes: []jail.Volume{
			validVolume(),
			mutableVolume(func(v *jail.Volume) {
				v.ID = "e1e2f3a4b5"
				v.Dataset = "zroot/harry/volumes/other"
				v.Mountpoint = "/zroot/harry/volumes/other"
			}),
		}}, want: ErrStateCorrupt},
		{
			name: "unknown driver",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Driver = "other" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown scope",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Scope = "global" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "empty dataset",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Dataset = "" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "absolute dataset",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Dataset = "/zroot/harry/volumes/data" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "unclean dataset",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Dataset = "zroot/harry/volumes/../data" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "control dataset",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Dataset = "zroot/harry/volumes/da\nta" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "dataset without volume root",
			file: VolumesFile{SchemaVersion: 1, Volumes: []jail.Volume{mutableVolume(func(v *jail.Volume) {
				v.Dataset = "zroot/harry/jails/data"
				v.Mountpoint = "/zroot/harry/jails/data"
			})}},
			want: ErrStateCorrupt,
		},
		{
			name: "dataset root component",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Dataset = "." })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "dataset root relative",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Dataset = "zroot/harry/volumes" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate dataset",
			file: VolumesFile{SchemaVersion: 1, Volumes: []jail.Volume{validVolume(), duplicateDataset}},
			want: ErrStateCorrupt,
		},
		{
			name: "empty mountpoint",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Mountpoint = "" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "root mountpoint",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Mountpoint = "/" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "relative mountpoint",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Mountpoint = "zroot/harry/volumes/data" })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "unclean mountpoint",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes: []jail.Volume{
					mutableVolume(func(v *jail.Volume) { v.Mountpoint = "/zroot/harry/volumes/../data" }),
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "control mountpoint",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes: []jail.Volume{
					mutableVolume(func(v *jail.Volume) { v.Mountpoint = "/zroot/harry/volumes/da\nta" }),
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "mismatched mountpoint",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes: []jail.Volume{
					mutableVolume(func(v *jail.Volume) { v.Mountpoint = "/zroot/harry/volumes/other" }),
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "negative size",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.SizeBytes = -1 })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "invalid label key",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes:       []jail.Volume{mutableVolume(func(v *jail.Volume) { v.Labels = map[string]string{"-bad": "x"} })},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "label control",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes: []jail.Volume{
					mutableVolume(func(v *jail.Volume) { v.Labels = map[string]string{"ok": "bad\nvalue"} }),
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "invalid option key",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes: []jail.Volume{
					mutableVolume(func(v *jail.Volume) { v.Options = map[string]string{"-bad": "x"} }),
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "option control",
			file: VolumesFile{
				SchemaVersion: 1,
				Volumes: []jail.Volume{
					mutableVolume(func(v *jail.Volume) { v.Options = map[string]string{"ok": "bad\nvalue"} }),
				},
			},
			want: ErrStateCorrupt,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/volumes.json")
			if testCase.want == nil {
				if err != nil {
					t.Fatalf("validate error: %v", err)
				}
				return
			}
			if !errors.Is(err, testCase.want) {
				t.Fatalf("validate error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func mutableVolume(mutate func(*jail.Volume)) jail.Volume {
	volume := validVolume()
	mutate(&volume)
	return volume
}

func TestSaveAndLoadVolumes(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	want := VolumesFile{SchemaVersion: VolumesSchemaVersion, Volumes: []jail.Volume{validVolume()}}

	if err := store.SaveVolumes(ctx, want); err != nil {
		t.Fatalf("SaveVolumes error: %v", err)
	}
	got, err := store.LoadVolumes(ctx)
	if err != nil {
		t.Fatalf("LoadVolumes error: %v", err)
	}
	if got.SchemaVersion != VolumesSchemaVersion || len(got.Volumes) != 1 ||
		got.Volumes[0].ID != want.Volumes[0].ID || got.Volumes[0].Mountpoint != want.Volumes[0].Mountpoint {
		t.Fatalf("VolumesFile = %+v, want %+v", got, want)
	}
	info, err := os.Stat(filepath.Join(dir, VolumesName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("volumes mode = %o, want 600", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, VolumesName+".tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary file still exists: %v", err)
	}

	missing, err := New(t.TempDir()).LoadVolumes(ctx)
	if err != nil || missing.SchemaVersion != VolumesSchemaVersion || len(missing.Volumes) != 0 {
		t.Fatalf("missing LoadVolumes = %+v, %v", missing, err)
	}
}

func TestVolumeStoreErrors(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := New(t.TempDir()).LoadVolumes(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled LoadVolumes error = %v, want context.Canceled", err)
	}
	if err := New(t.TempDir()).SaveVolumes(cancelled, VolumesFile{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled SaveVolumes error = %v, want context.Canceled", err)
	}
	if err := New(t.TempDir()).SaveVolumes(ctx, VolumesFile{Volumes: []jail.Volume{{}}}); !errors.Is(
		err,
		ErrStateCorrupt,
	) {
		t.Fatalf("invalid SaveVolumes error = %v, want ErrStateCorrupt", err)
	}
	for _, testCase := range []struct {
		name    string
		content string
		want    error
	}{
		{name: "corrupt existing", content: "{", want: ErrStateCorrupt},
		{name: "newer existing", content: `{"schema_version":2}`, want: ErrSchemaTooNew},
		{name: "invalid existing record", content: `{"schema_version":1,"volumes":[{}]}`, want: ErrStateCorrupt},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, VolumesName), []byte(testCase.content), 0o600); err != nil {
				t.Fatal(err)
			}
			err := New(dir).SaveVolumes(ctx, VolumesFile{Volumes: []jail.Volume{validVolume()}})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("SaveVolumes over existing error = %v, want %v", err, testCase.want)
			}
		})
	}

	cases := []struct {
		name     string
		content  string
		dirPath  bool
		want     error
		contains string
	}{
		{name: "corrupt", content: "{", want: ErrStateCorrupt},
		{name: "newer", content: `{"schema_version":2}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{"volumes":[]}`, want: ErrStateCorrupt},
		{name: "invalid record", content: `{"schema_version":1,"volumes":[{}]}`, want: ErrStateCorrupt},
		{name: "read error", dirPath: true, contains: "reading"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, VolumesName)
			if testCase.dirPath {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(testCase.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := New(dir).LoadVolumes(ctx)
			if testCase.contains != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.contains) {
					t.Fatalf("LoadVolumes error = %v, want %q", err, testCase.contains)
				}
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("LoadVolumes error = %v, want %v", err, testCase.want)
			}
		})
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, VolumesName+".tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := New(dir).SaveVolumes(ctx, VolumesFile{Volumes: []jail.Volume{validVolume()}}); err == nil {
		t.Fatal("SaveVolumes returned no error when the temp path is a directory")
	}
}

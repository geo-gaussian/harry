package state

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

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

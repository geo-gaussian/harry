package state

import (
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestJailsV2SchemaValidation(t *testing.T) {
	validMounts := []jail.Mount{
		{Source: "dataset", Destination: "/data", Type: jail.MountTypeVolume,
			VolumeName: "data", Origin: jail.MountOriginExplicit},
		{Source: "/host/data", Destination: "/host", Type: jail.MountTypeBind,
			Origin: jail.MountOriginExplicit, ReadOnly: true},
		{Source: "dataset", Destination: "/image", Type: jail.MountTypeVolume,
			VolumeName: "anon", Anonymous: true, Origin: jail.MountOriginImageVolume},
		{Source: "dataset", Destination: "/shared", Type: jail.MountTypeVolume,
			VolumeName: "shared", Anonymous: true, Origin: jail.MountOriginVolumesFrom},
	}
	validRecord := func() jail.Jail {
		record := validJail()
		record.StopSignal = "SIGQUIT"
		record.StopTimeout = 10
		record.Resources = jail.ResourceConfig{CPUs: "1", CPUSetCPUs: "0-3", Memory: "256m",
			MemorySwap: "512m", PidsLimit: 64}
		record.AppliedResources = record.Resources
		record.Mounts = append([]jail.Mount(nil), validMounts...)
		return record
	}
	cases := []struct {
		name string
		file JailsFile
		want error
	}{
		{name: "valid", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{validRecord()}}},
		{name: "valid paused", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.State = jail.StatePaused; return r }(),
		}}},
		{name: "unknown restart policy", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.RestartPolicy = "sometimes"; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "negative stop timeout", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.StopTimeout = -1; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "noncanonical stop signal", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.StopSignal = "TERM"; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "unknown stop signal", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.StopSignal = "SIGBOGUS"; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "negative pids limit", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.Resources.PidsLimit = -1; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "negative applied pids limit", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.AppliedResources.PidsLimit = -1; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "negative cpus", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.Resources.CPUs = "-1"; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "padded memory", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.Resources.Memory = " 256m"; return r }(),
		}}, want: ErrStateCorrupt},
		{name: "control cpuset", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{
			func() jail.Jail { r := validRecord(); r.Resources.CPUSetCPUs = "0\n"; return r }(),
		}}, want: ErrStateCorrupt},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/jails.json")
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

func TestJailsLegacyMigrationView(t *testing.T) {
	legacy := JailsFile{
		SchemaVersion: SchemaVersion,
		Jails: []jail.Jail{{
			ID: "a1b2c3d4e5", Name: "legacy", State: jail.StateStopped,
			RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
			Mounts: []jail.Mount{
				{Destination: "/a", Source: "/host/a"},
				{Destination: "/b", Source: "/host/b", Type: "nullfs", Origin: "explicit"},
				{Destination: "/c", VolumeName: "data", Type: "zfs", Origin: "volumes-from", Anonymous: true},
				{Destination: "/d", VolumeName: "anon", Type: "", Origin: "image-volume", Anonymous: true},
			},
		}},
	}
	if err := legacy.validate("/state/jails.json"); err != nil {
		t.Fatalf("legacy validate error: %v", err)
	}
	migrated := legacy.migrateLegacy()
	if migrated.SchemaVersion != JailsSchemaVersion || migrated.Jails[0].RestartPolicy != jail.RestartNo {
		t.Fatalf("migrated = %+v", migrated)
	}
	want := []jail.Mount{
		{Destination: "/a", Source: "/host/a", Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit},
		{Destination: "/b", Source: "/host/b", Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit},
		{
			Destination: "/c",
			VolumeName:  "data",
			Type:        jail.MountTypeVolume,
			Origin:      jail.MountOriginVolumesFrom,
			Anonymous:   true,
		},
		{
			Destination: "/d",
			VolumeName:  "anon",
			Type:        jail.MountTypeVolume,
			Origin:      jail.MountOriginImageVolume,
			Anonymous:   true,
		},
	}
	for index, wantMount := range want {
		if migrated.Jails[0].Mounts[index] != wantMount {
			t.Errorf("migrated mount %d = %+v, want %+v", index, migrated.Jails[0].Mounts[index], wantMount)
		}
	}
	if legacy.SchemaVersion != SchemaVersion || legacy.Jails[0].RestartPolicy != "" ||
		legacy.Jails[0].Mounts[0].Type != "" || legacy.Jails[0].Mounts[0].Origin != "" {
		t.Errorf("legacy input mutated: %+v", legacy)
	}
	current := JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{validJail()}}
	if got := current.migrateLegacy(); got.SchemaVersion != JailsSchemaVersion ||
		got.Jails[0].ID != current.Jails[0].ID {
		t.Errorf("current file changed: %+v", got)
	}
}

func TestJailMountValidation(t *testing.T) {
	valid := validJail()
	baseVolume := jail.Mount{Source: "dataset", Destination: "/data", Type: jail.MountTypeVolume,
		VolumeName: "data", Origin: jail.MountOriginExplicit}
	baseBind := jail.Mount{Source: "/host/data", Destination: "/host", Type: jail.MountTypeBind,
		Origin: jail.MountOriginExplicit}
	cases := []struct {
		name   string
		mutate func(*jail.Mount)
	}{
		{name: "empty destination", mutate: func(m *jail.Mount) { m.Destination = "" }},
		{name: "root destination", mutate: func(m *jail.Mount) { m.Destination = "/" }},
		{name: "relative destination", mutate: func(m *jail.Mount) { m.Destination = "data" }},
		{name: "unclean destination", mutate: func(m *jail.Mount) { m.Destination = "/data/../x" }},
		{name: "control destination", mutate: func(m *jail.Mount) { m.Destination = "/data\n" }},
		{name: "empty volume name", mutate: func(m *jail.Mount) { m.VolumeName = "" }},
		{name: "padded volume name", mutate: func(m *jail.Mount) { m.VolumeName = " data" }},
		{name: "control volume source", mutate: func(m *jail.Mount) { m.Source = "data\nset" }},
		{name: "unknown type", mutate: func(m *jail.Mount) { m.Type = "other" }},
		{name: "unknown origin", mutate: func(m *jail.Mount) { m.Origin = "other" }},
		{name: "empty origin", mutate: func(m *jail.Mount) { m.Origin = "" }},
		{name: "bind missing source", mutate: func(m *jail.Mount) { *m = baseBind; m.Source = "" }},
		{name: "bind root source", mutate: func(m *jail.Mount) { *m = baseBind; m.Source = "/" }},
		{name: "bind relative source", mutate: func(m *jail.Mount) { *m = baseBind; m.Source = "host" }},
		{name: "bind unclean source", mutate: func(m *jail.Mount) { *m = baseBind; m.Source = "/host/../data" }},
		{name: "bind control source", mutate: func(m *jail.Mount) { *m = baseBind; m.Source = "/host\n" }},
		{name: "bind with volume", mutate: func(m *jail.Mount) { *m = baseBind; m.VolumeName = "data" }},
		{name: "bind anonymous", mutate: func(m *jail.Mount) { *m = baseBind; m.Anonymous = true }},
		{name: "bind image origin", mutate: func(m *jail.Mount) { *m = baseBind; m.Origin = jail.MountOriginImageVolume }},
		{name: "image volume not anonymous", mutate: func(m *jail.Mount) {
			*m = baseVolume
			m.Origin = jail.MountOriginImageVolume
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			record := valid
			mount := baseVolume
			testCase.mutate(&mount)
			record.Mounts = []jail.Mount{mount}
			err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{record}}).validate("/state/jails.json")
			if !errors.Is(err, ErrStateCorrupt) {
				t.Fatalf("validate error = %v, want ErrStateCorrupt", err)
			}
		})
	}
	duplicate := valid
	duplicate.Mounts = []jail.Mount{baseVolume, baseVolume}
	if err := (JailsFile{SchemaVersion: JailsSchemaVersion,
		Jails: []jail.Jail{duplicate}}).validate("/state/jails.json"); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("duplicate mount error = %v, want ErrStateCorrupt", err)
	}
}

func TestJailsV1AcceptedAndUnchangedByValidation(t *testing.T) {
	legacy := JailsFile{SchemaVersion: SchemaVersion, Jails: []jail.Jail{{
		ID: "a1b2c3d4e5", Name: "legacy", State: jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
	}}}
	if err := legacy.validate("/state/jails.json"); err != nil {
		t.Fatalf("legacy validate error: %v", err)
	}
	if legacy.SchemaVersion != SchemaVersion {
		t.Errorf("legacy validation mutated schema version to %d", legacy.SchemaVersion)
	}
}

func TestJailsValidationSchemaEdges(t *testing.T) {
	if err := (JailsFile{SchemaVersion: -1}).validate("/state/jails.json"); !errors.Is(err, ErrStateCorrupt) {
		t.Errorf("negative schema error = %v, want ErrStateCorrupt", err)
	}
	if err := (JailsFile{SchemaVersion: JailsSchemaVersion + 1}).validate("/state/jails.json"); !errors.Is(
		err,
		ErrSchemaTooNew,
	) {
		t.Errorf("newer schema error = %v, want ErrSchemaTooNew", err)
	}
}

func TestJailsFileValidate(t *testing.T) {
	duplicateID := validJail()
	duplicateName := validJail()
	duplicateName.ID = "bbbbbbbbbb"
	invalidState := validJail()
	invalidState.State = jail.State("unknown")
	invalidRuntime := validJail()
	invalidRuntime.RuntimeMode = jail.RuntimeMode("unknown")
	invalidNetwork := validJail()
	invalidNetwork.NetworkMode = jail.NetworkMode("unknown")
	invalidName := validJail()
	invalidName.Name = "-leading-dash"

	cases := []struct {
		name string
		file JailsFile
		want error
	}{
		{name: "valid", file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{validJail()}}},
		{name: "empty", file: JailsFile{SchemaVersion: JailsSchemaVersion}},
		{name: "newer schema", file: JailsFile{SchemaVersion: JailsSchemaVersion + 1}, want: ErrSchemaTooNew},
		{name: "missing schema", file: JailsFile{SchemaVersion: 0}, want: ErrStateCorrupt},
		{
			name: "invalid id",
			file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{{ID: "x"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "invalid name",
			file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{invalidName}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate id",
			file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{validJail(), duplicateID}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate name",
			file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{validJail(), duplicateName}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown state",
			file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{invalidState}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown runtime mode",
			file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{invalidRuntime}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown network mode",
			file: JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{invalidNetwork}},
			want: ErrStateCorrupt,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/jails.json")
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

func TestImagesFileValidate(t *testing.T) {
	cases := []struct {
		name string
		file ImagesFile
		want error
	}{
		{
			name: "valid",
			file: ImagesFile{SchemaVersion: 1, Images: []jail.Image{{Identity: "freebsd:14.5-RELEASE@sha256:0000"}}},
		},
		{name: "empty", file: ImagesFile{SchemaVersion: 1}},
		{name: "newer schema", file: ImagesFile{SchemaVersion: 4}, want: ErrSchemaTooNew},
		{
			name: "missing identity",
			file: ImagesFile{SchemaVersion: 1, Images: []jail.Image{{}}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate identity",
			file: ImagesFile{SchemaVersion: 1, Images: []jail.Image{
				{Identity: "freebsd:14.5-RELEASE@sha256:0000"},
				{Identity: "freebsd:14.5-RELEASE@sha256:0000"},
			}},
			want: ErrStateCorrupt,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/images.json")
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

func TestPortsFileValidate(t *testing.T) {
	validAddress := AddressAllocation{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}
	validPort := PortAllocation{
		HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80,
		Protocol: "tcp", JailID: "a1b2c3d4e5",
	}

	cases := []struct {
		name string
		file PortsFile
		want error
	}{
		{
			name: "valid",
			file: PortsFile{
				SchemaVersion: 1,
				Addresses:     []AddressAllocation{validAddress},
				Ports:         []PortAllocation{validPort},
			},
		},
		{name: "empty", file: PortsFile{SchemaVersion: 1}},
		{name: "newer schema", file: PortsFile{SchemaVersion: 2}, want: ErrSchemaTooNew},
		{
			name: "invalid address",
			file: PortsFile{SchemaVersion: 1, Addresses: []AddressAllocation{{Address: "nope", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "address without owner",
			file: PortsFile{SchemaVersion: 1, Addresses: []AddressAllocation{{Address: "10.0.0.2"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate address",
			file: PortsFile{SchemaVersion: 1, Addresses: []AddressAllocation{validAddress, validAddress}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown protocol",
			file: PortsFile{
				SchemaVersion: 1,
				Ports: []PortAllocation{
					{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "icmp", JailID: "a1b2c3d4e5"},
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "invalid host address",
			file: PortsFile{
				SchemaVersion: 1,
				Ports: []PortAllocation{
					{HostIP: "nope", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"},
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "empty host address",
			file: PortsFile{
				SchemaVersion: 1,
				Ports:         []PortAllocation{{HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"}},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "IPv6 host address",
			file: PortsFile{
				SchemaVersion: 1,
				Ports: []PortAllocation{
					{HostIP: "::1", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"},
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "host port too low",
			file: PortsFile{
				SchemaVersion: 1,
				Ports: []PortAllocation{
					{HostIP: "0.0.0.0", HostPort: 0, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"},
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "host port too high",
			file: PortsFile{
				SchemaVersion: 1,
				Ports: []PortAllocation{
					{HostIP: "0.0.0.0", HostPort: 65536, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"},
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "jail port too low",
			file: PortsFile{
				SchemaVersion: 1,
				Ports: []PortAllocation{
					{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 0, Protocol: "tcp", JailID: "a1b2c3d4e5"},
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "jail port too high",
			file: PortsFile{
				SchemaVersion: 1,
				Ports: []PortAllocation{
					{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 65536, Protocol: "tcp", JailID: "a1b2c3d4e5"},
				},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "port without owner",
			file: PortsFile{
				SchemaVersion: 1,
				Ports:         []PortAllocation{{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "tcp"}},
			},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate tuple",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{validPort, validPort}},
			want: ErrStateCorrupt,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/ports.json")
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

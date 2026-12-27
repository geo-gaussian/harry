package volume

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func mountTestVolumes() []jail.Volume {
	return []jail.Volume{existingVolume("d1e2f3a4b5", "data")}
}

func TestParseMountSpec(t *testing.T) {
	volumes := mountTestVolumes()
	for _, testCase := range []struct {
		spec string
		want jail.Mount
	}{
		{"data:/data", jail.Mount{Source: volumes[0].Mountpoint, Destination: "/data",
			Type: jail.MountTypeVolume, VolumeName: "data", Origin: jail.MountOriginExplicit}},
		{"data:/var/lib/app:ro", jail.Mount{Source: volumes[0].Mountpoint, Destination: "/var/lib/app",
			Type: jail.MountTypeVolume, VolumeName: "data", Origin: jail.MountOriginExplicit, ReadOnly: true}},
		{"data:/data:rw", jail.Mount{Source: volumes[0].Mountpoint, Destination: "/data",
			Type: jail.MountTypeVolume, VolumeName: "data", Origin: jail.MountOriginExplicit}},
		{"/host/data:/data", jail.Mount{Source: "/host/data", Destination: "/data",
			Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit}},
		{"/host/data:/data:ro", jail.Mount{Source: "/host/data", Destination: "/data",
			Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit, ReadOnly: true}},
	} {
		got, err := ParseMountSpec(testCase.spec, volumes)
		pruneCheck(t, err == nil && got == testCase.want, "ParseMountSpec(%q) = %+v, %v", testCase.spec, got, err)
	}
	for _, spec := range []string{
		"", " data:/x", "data:/x\n", "data", "a:b:c:d", ":/data", "data:", "data:relative",
		"data:/", "data:/a/../b", "data:/x:ro,ro", "data:/x:ro,rw", "data:/x:shared",
		"data:/x:rprivate", "data:/x:bogus", "data:/x: ro", "data:/x:", "./data:/x",
		"../data:/x", "relative/path:/x", "-bad:/x", "missing:/x", "/:/x", "/host/../data:/x",
	} {
		_, err := ParseMountSpec(spec, volumes)
		pruneCheck(t, errors.Is(err, ErrInvalidMount), "ParseMountSpec(%q) error = %v", spec, err)
	}
	ambiguous := append(volumes, existingVolume("e1e2f3a4b5", "d1e2f3a4b5"))
	if _, err := ParseMountSpec("d1e2f3a4b5:/data", ambiguous); !errors.Is(err, ErrInvalidMount) ||
		!errors.Is(err, ErrAmbiguous) {
		t.Errorf("ambiguous volume error = %v", err)
	}
}

func TestResolveMountsOrderingAndPrecedence(t *testing.T) {
	volumes := mountTestVolumes()
	data := jail.Mount{Source: volumes[0].Mountpoint, Destination: "/data",
		Type: jail.MountTypeVolume, VolumeName: "data", Origin: jail.MountOriginExplicit}
	bind := jail.Mount{Source: "/host/a", Destination: "/bind",
		Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit, ReadOnly: true}
	jails := []jail.Jail{
		{ID: "aaaaaaaaaa", Name: "one", State: jail.StateStopped, Mounts: []jail.Mount{data, bind}},
		{ID: "bbbbbbbbbb", Name: "two", State: jail.StateRunning, Mounts: []jail.Mount{data}},
	}
	anonymousCalls := 0
	validated := 0
	mounts, err := ResolveMounts(MountRequest{
		VolumeSpecs: []string{"data:/data:ro", "/host/x:/x"},
		VolumesFrom: []string{"one", "two"}, ImageVolumes: []string{"/data", "/bind", "/img"},
	}, volumes, jails, func(jail.Mount) error {
		validated++
		return nil
	}, func(destination string) (jail.Volume, error) {
		anonymousCalls++
		if destination != "/img" {
			t.Errorf("anonymous destination = %q", destination)
		}
		return jail.Volume{Name: "volume-1111111111", Mountpoint: "/zroot/volumes/volume-1111111111"}, nil
	})
	pruneCheck(t, err == nil, "ResolveMounts error = %v", err)
	want := []jail.Mount{
		{Source: volumes[0].Mountpoint, Destination: "/data", Type: jail.MountTypeVolume,
			VolumeName: "data", Origin: jail.MountOriginExplicit, ReadOnly: true},
		{Source: "/host/x", Destination: "/x", Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit},
		{Source: "/host/a", Destination: "/bind", Type: jail.MountTypeBind,
			Origin: jail.MountOriginVolumesFrom, ReadOnly: true},
		{Source: "/zroot/volumes/volume-1111111111", Destination: "/img", Type: jail.MountTypeVolume,
			VolumeName: "volume-1111111111", Anonymous: true, Origin: jail.MountOriginImageVolume},
	}
	pruneCheck(t, len(mounts) == len(want), "mounts = %+v", mounts)
	for index := range want {
		pruneCheck(t, mounts[index] == want[index], "mount %d = %+v, want %+v", index, mounts[index], want[index])
	}
	pruneCheck(t, anonymousCalls == 1 && validated == len(want), "anonymous=%d validated=%d", anonymousCalls, validated)
	empty, err := ResolveMounts(MountRequest{}, nil, nil, nil, nil)
	pruneCheck(t, err == nil && len(empty) == 0, "empty mounts=%+v err=%v", empty, err)
}

func TestResolveMountsErrors(t *testing.T) {
	volumes := mountTestVolumes()
	boom := errors.New("boom")
	validMount := jail.Mount{Source: "/host/a", Destination: "/data",
		Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit}
	source := jail.Jail{ID: "aaaaaaaaaa", Name: "one", State: jail.StateRunning, Mounts: []jail.Mount{validMount}}

	_, err := ResolveMounts(MountRequest{VolumeSpecs: []string{"bad"}}, volumes, nil, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "invalid spec error = %v", err)
	_, err = ResolveMounts(MountRequest{VolumeSpecs: []string{"data:/data", "data:/data"}},
		volumes, nil, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "duplicate explicit error = %v", err)
	_, err = ResolveMounts(MountRequest{VolumeSpecs: []string{"data:/data"}}, volumes, nil,
		func(jail.Mount) error { return boom }, nil)
	pruneCheck(t, errors.Is(err, boom), "explicit validate error = %v", err)
	_, err = ResolveMounts(MountRequest{VolumesFrom: []string{"missing"}}, volumes, nil, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "missing source error = %v", err)
	_, err = ResolveMounts(MountRequest{VolumesFrom: []string{"one"}}, volumes,
		[]jail.Jail{source, {ID: "bbbbbbbbbb", Name: "one"}}, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "ambiguous source error = %v", err)
	partial := source
	partial.State = jail.StatePartial
	_, err = ResolveMounts(MountRequest{VolumesFrom: []string{"one"}}, volumes, []jail.Jail{partial}, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "partial source error = %v", err)
	for _, allowed := range []jail.State{jail.StateRunning, jail.StateStopped, jail.StateExited, jail.StatePaused} {
		stateSource := source
		stateSource.State = allowed
		_, err := ResolveMounts(MountRequest{VolumesFrom: []string{"one"}}, volumes, []jail.Jail{stateSource}, nil, nil)
		pruneCheck(t, err == nil, "allowed source state %s error = %v", allowed, err)
	}
	_, err = ResolveMounts(MountRequest{VolumesFrom: []string{"one"}}, volumes,
		[]jail.Jail{source}, func(jail.Mount) error { return boom }, nil)
	pruneCheck(t, errors.Is(err, boom), "inherited validate error = %v", err)
	conflict := source
	conflict.Mounts = []jail.Mount{
		{Source: "/host/a", Destination: "/same", Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit},
	}
	other := source
	other.ID, other.Name = "bbbbbbbbbb", "two"
	other.Mounts = []jail.Mount{
		{Source: "/host/b", Destination: "/same", Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit},
	}
	_, err = ResolveMounts(MountRequest{VolumesFrom: []string{"one", "two"}}, volumes,
		[]jail.Jail{conflict, other}, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "inherited conflict error = %v", err)
	duplicate := source
	duplicate.ID, duplicate.Name = "cccccccccc", "two"
	deduped, err := ResolveMounts(MountRequest{VolumesFrom: []string{"one", "two"}}, volumes,
		[]jail.Jail{source, duplicate}, nil, nil)
	pruneCheck(t, err == nil && len(deduped) == 1, "deduped mounts=%+v err=%v", deduped, err)
	_, err = ResolveMounts(MountRequest{ImageVolumes: []string{"relative"}}, volumes, nil, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "invalid image destination error = %v", err)
	_, err = ResolveMounts(MountRequest{ImageVolumes: []string{"/img"}}, volumes, nil, nil, nil)
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "missing anonymous provider error = %v", err)
	_, err = ResolveMounts(MountRequest{ImageVolumes: []string{"/img"}}, volumes, nil, nil,
		func(string) (jail.Volume, error) { return jail.Volume{}, boom })
	pruneCheck(t, errors.Is(err, boom), "anonymous creation error = %v", err)
	_, err = ResolveMounts(MountRequest{ImageVolumes: []string{"/img"}}, volumes, nil, nil,
		func(string) (jail.Volume, error) { return jail.Volume{Name: "only-name"}, nil })
	pruneCheck(t, errors.Is(err, ErrInvalidMount), "incomplete anonymous error = %v", err)
	_, err = ResolveMounts(MountRequest{ImageVolumes: []string{"/img"}}, volumes, nil,
		func(jail.Mount) error { return boom },
		func(string) (jail.Volume, error) { return jail.Volume{Name: "v", Mountpoint: "/v"}, nil })
	pruneCheck(t, errors.Is(err, boom), "image validate error = %v", err)
}

func TestCreateAnonymousLocked(t *testing.T) {
	store := newFakeVolumeStore()
	datasets := &fakeVolumeZFS{ensureCreated: true}
	service := newVolumeTestService(store, datasets)
	volumes := state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion}
	record, err := service.CreateAnonymousLocked(context.Background(), &volumes)
	pruneCheck(t, err == nil, "CreateAnonymousLocked error = %v", err)
	pruneCheck(t, record.ID == "d1e2f3a4b5" && record.Name == "volume-d1e2f3a4b5" &&
		record.Driver == "local" && record.Anonymous && record.Scope == "local" &&
		record.Dataset == "zroot/azkaban/volumes/volume-d1e2f3a4b5" &&
		record.Mountpoint == "/zroot/azkaban/volumes/volume-d1e2f3a4b5" &&
		record.CreatedAt.Equal(volumeTestTime) && len(volumes.Volumes) == 1 &&
		store.saveCalls == 0 && len(datasets.ensureCalls) == 1 &&
		strings.Join(
			datasets.setCalls,
			"|",
		) == "zroot/azkaban/volumes/volume-d1e2f3a4b5 mountpoint=/zroot/azkaban/volumes/volume-d1e2f3a4b5",
		"record=%+v volumes=%+v saveCalls=%d sets=%v", record, volumes.Volumes, store.saveCalls, datasets.setCalls)

	boom := errors.New("boom")
	cases := []struct {
		name  string
		setup func(*Service, *state.VolumesFile, *fakeVolumeZFS)
		want  error
	}{
		{
			"dataset root",
			func(s *Service, _ *state.VolumesFile, _ *fakeVolumeZFS) { s.datasetRoot = "/abs" },
			ErrInvalidOptions,
		},
		{"id error", func(s *Service, _ *state.VolumesFile, _ *fakeVolumeZFS) {
			s.newID = func() (string, error) { return "", boom }
		}, boom},
		{"invalid id", func(s *Service, _ *state.VolumesFile, _ *fakeVolumeZFS) {
			s.newID = func() (string, error) { return "bad", nil }
		}, ErrInvalidOptions},
		{"duplicate id", func(_ *Service, v *state.VolumesFile, _ *fakeVolumeZFS) {
			v.Volumes = []jail.Volume{existingVolume("d1e2f3a4b5", "other")}
		}, ErrAlreadyExists},
		{"duplicate name", func(_ *Service, v *state.VolumesFile, _ *fakeVolumeZFS) {
			v.Volumes = []jail.Volume{existingVolume("e1e2f3a4b5", "volume-d1e2f3a4b5")}
		}, ErrAlreadyExists},
		{"ensure error", func(_ *Service, _ *state.VolumesFile, d *fakeVolumeZFS) { d.ensureErr = boom }, boom},
		{
			"storage exists",
			func(_ *Service, _ *state.VolumesFile, d *fakeVolumeZFS) { d.ensureCreated = false },
			ErrStorageExists,
		},
		{"property error", func(_ *Service, _ *state.VolumesFile, d *fakeVolumeZFS) { d.setErr = boom }, boom},
		{"cleanup error", func(_ *Service, _ *state.VolumesFile, d *fakeVolumeZFS) {
			d.setErr, d.destroyErr = boom, errors.New("destroy")
		}, boom},
		{"cleanup not found", func(_ *Service, _ *state.VolumesFile, d *fakeVolumeZFS) {
			d.setErr, d.destroyErr = boom, zfs.ErrNotFound
		}, boom},
	}
	for _, testCase := range cases {
		store := newFakeVolumeStore()
		datasets := &fakeVolumeZFS{ensureCreated: true}
		service := newVolumeTestService(store, datasets)
		volumes := state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion}
		testCase.setup(service, &volumes, datasets)
		before := len(volumes.Volumes)
		_, err := service.CreateAnonymousLocked(context.Background(), &volumes)
		pruneCheck(t, errors.Is(err, testCase.want), "%s error = %v, want %v", testCase.name, err, testCase.want)
		if testCase.name == "cleanup error" {
			pruneCheck(t, strings.Contains(err.Error(), "removing partial volume dataset"), "cleanup error = %v", err)
		}
		pruneCheck(t, len(volumes.Volumes) == before, "%s appended a volume on failure", testCase.name)
	}
}

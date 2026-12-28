package observe

import (
	"context"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type systemStore struct {
	state.Store
	images    state.ImagesFile
	jails     state.JailsFile
	volumes   state.VolumesFile
	imageErr  error
	jailErr   error
	volumeErr error
}

func (s *systemStore) LoadImages(context.Context) (state.ImagesFile, error) {
	return s.images, s.imageErr
}
func (s *systemStore) LoadJails(context.Context) (state.JailsFile, error) {
	return s.jails, s.jailErr
}
func (s *systemStore) LoadVolumes(context.Context) (state.VolumesFile, error) {
	return s.volumes, s.volumeErr
}

type systemZFS struct {
	zfs.Manager
	list    []string
	listErr error
	props   map[string]string
	propErr map[string]error
}

func (z *systemZFS) List(context.Context) ([]string, error) { return z.list, z.listErr }
func (z *systemZFS) GetProperty(_ context.Context, dataset, key string) (string, error) {
	if key != "used" {
		return "", errors.New("unexpected property")
	}
	if err := z.propErr[dataset]; err != nil {
		return "", err
	}
	if value, ok := z.props[dataset]; ok {
		return value, nil
	}
	return "", zfs.ErrNotFound
}

type systemProber struct {
	version host.Version
	err     error
}

func (p systemProber) Probe(context.Context) (host.Version, error) { return p.version, p.err }

func systemDiskFixture() (*SystemReader, *systemStore, *systemZFS) {
	store := &systemStore{
		images: state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion,
			Images: []jail.Image{
				{
					ID:         "img1",
					Identity:   "demo:latest",
					Repository: "demo",
					Tag:        "latest",
					Dataset:    "pool/images/demo",
					Layers:     []string{"used-layer"},
				},
				{ID: "img2", Identity: "unused:v1", Repository: "unused", Tag: "v1", Dataset: "pool/images/unused"},
				{ID: "img3", Identity: "identity-only", Dataset: "pool/images/identity"},
				{ID: "img4", Dataset: "pool/images/id"},
			},
			Layers: []jail.Layer{
				{Identity: "demo:latest", Dataset: "pool/layers/used"},
				{Identity: "orphan", Dataset: "pool/layers/orphan"},
			},
		},
		jails: state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{
			{ID: "a1b2c3d4e5", Name: "app", State: jail.StateRunning, Dataset: "pool/jails/app",
				Image: jail.ImageRef{Identity: "demo:latest", Repository: "demo", Tag: "latest"}},
			{ID: "bbbbbbbbbb", Name: "old", State: jail.StateStopped, Dataset: "pool/jails/old",
				Image: jail.ImageRef{}, Mounts: []jail.Mount{{VolumeName: "vol1"}, {}}},
		}},
		volumes: state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion, Volumes: []jail.Volume{
			{Name: "vol1", Dataset: "pool/volumes/vol1"},
			{Name: "vol2", Dataset: "pool/volumes/vol2"},
		}},
	}
	props := map[string]string{
		"pool/images/demo": "2048", "pool/images/unused": "1024", "pool/images/identity": "0", "pool/images/id": "0",
		"pool/layers/used": "512", "pool/layers/orphan": "256",
		"pool/jails/app": "4096", "pool/jails/old": "1024",
		"pool/volumes/vol1": "2048", "pool/volumes/vol2": "1024",
	}
	datasets := &systemZFS{props: props}
	return NewSystemReader(store, datasets, runner.NewFake(), systemProber{}, "v1"), store, datasets
}

func TestDiskUsageMeasuresSectionsAndReclaimableTotals(t *testing.T) {
	reader, _, _ := systemDiskFixture()
	usage, err := reader.DiskUsage(context.Background())
	if err != nil {
		t.Fatalf("DiskUsage error: %v", err)
	}
	if usage.Images.Status != StatusAvailable || usage.Images.Total != "3.0 KiB" ||
		usage.Images.Reclaimable != "1.0 KiB" || len(usage.Images.Items) != 4 ||
		usage.Images.TotalBytes != 3072 {
		t.Errorf("images = %+v", usage.Images)
	}
	if usage.Jails.Status != StatusAvailable || usage.Jails.Total != "5.0 KiB" || usage.Jails.Reclaimable != "1.0 KiB" {
		t.Errorf("jails = %+v", usage.Jails)
	}
	if usage.Layers.Status != StatusAvailable || usage.Layers.Total != "768 B" || usage.Layers.Reclaimable != "256 B" {
		t.Errorf("layers = %+v", usage.Layers)
	}
	if usage.Volumes.Status != StatusAvailable || usage.Volumes.Total != "3.0 KiB" ||
		usage.Volumes.Reclaimable != "1.0 KiB" {
		t.Errorf("volumes = %+v", usage.Volumes)
	}
}

func TestDiskUsageReportsPartialUnavailableAndLoadFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader, _, _ := systemDiskFixture()
	if _, err := reader.DiskUsage(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled DiskUsage error = %v", err)
	}

	reader, store, datasets := systemDiskFixture()
	store.images.Images = []jail.Image{{ID: "one", Identity: "one", Dataset: "pool/images/one"},
		{ID: "two", Identity: "two", Dataset: "pool/images/two"}}
	store.images.Layers = nil
	datasets.props = map[string]string{"pool/images/one": "1024", "pool/images/two": "invalid"}
	usage, err := reader.DiskUsage(context.Background())
	if err == nil || usage.Images.Status != StatusPartial || usage.Images.Total != "1.0 KiB" ||
		usage.Images.Reclaimable != "1.0 KiB" || usage.Images.Items[1].Status != StatusUnavailable {
		t.Fatalf("partial DiskUsage = %+v, %v", usage, err)
	}

	reader, store, datasets = systemDiskFixture()
	store.jails.Jails = []jail.Jail{{ID: "a1b2c3d4e5", Name: "missing", State: jail.StateRunning}}
	store.volumes.Volumes = nil
	datasets.props = map[string]string{
		"pool/images/demo": "1", "pool/images/unused": "1", "pool/images/identity": "1", "pool/images/id": "1",
		"pool/layers/used": "1", "pool/layers/orphan": "1", "pool/volumes/vol1": "1",
	}
	datasets.propErr = map[string]error{}
	usage, err = reader.DiskUsage(context.Background())
	if err == nil || usage.Jails.Status != StatusUnavailable || usage.Jails.Total != Unavailable ||
		usage.Jails.Reclaimable != Unavailable || usage.Jails.Items[0].Status != StatusUnavailable {
		t.Fatalf("unavailable jail DiskUsage = %+v, %v", usage, err)
	}

	reader, store, datasets = systemDiskFixture()
	store.imageErr = errors.New("images")
	store.jailErr = errors.New("jails")
	store.volumeErr = errors.New("volumes")
	usage, err = reader.DiskUsage(context.Background())
	if err == nil {
		t.Fatal("load failures returned no error")
	}
	for _, section := range []UsageSection{usage.Images, usage.Jails, usage.Layers, usage.Volumes} {
		if section.Status != StatusUnavailable || section.Total != Unavailable || section.Reclaimable != Unavailable {
			t.Errorf("failed section = %+v", section)
		}
	}

	reader, store, datasets = systemDiskFixture()
	store.volumes.Volumes = []jail.Volume{{Name: "error", Dataset: "pool/volumes/error"}}
	datasets.propErr = map[string]error{"pool/volumes/error": errors.New("zfs")}
	usage, err = reader.DiskUsage(context.Background())
	if err == nil || usage.Volumes.Status != StatusUnavailable || usage.Volumes.Items[0].Status != StatusUnavailable {
		t.Fatalf("property error DiskUsage = %+v, %v", usage, err)
	}
}

func TestHumanBytesAndOptionHelpers(t *testing.T) {
	for value, want := range map[int64]string{
		0: "0 B", 512: "512 B", 1024: "1.0 KiB", 1024 * 1024: "1.0 MiB",
		1024 * 1024 * 1024: "1.0 GiB", 1024 * 1024 * 1024 * 1024: "1.0 TiB",
		1024 * 1024 * 1024 * 1024 * 1024: "1.0 PiB",
	} {
		if got := humanBytes(value); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", value, got, want)
		}
	}
	if optionalInfo(" ") != unavailableInfo() || availableInfo("x").Status != StatusAvailable {
		t.Error("info helper status mismatch")
	}
	if parsedPositiveInt("0") != "" || parsedPositiveInt("bad") != "" || parsedPositiveInt(" 4 ") != "4" {
		t.Error("parsedPositiveInt mismatch")
	}
}

func TestSystemReaderSysctlErrors(t *testing.T) {
	cases := []struct {
		name     string
		response runner.Result
		err      error
	}{
		{name: "runner error", err: errors.New("runner")},
		{name: "exit status", response: runner.Result{ExitCode: 1, Stderr: []byte("denied")}},
		{name: "empty output", response: runner.Result{Stdout: []byte(" \n")}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			commandRunner := statsFuncRunner{run: func(context.Context, string, ...string) (runner.Result, error) {
				return testCase.response, testCase.err
			}}
			reader := &SystemReader{runner: commandRunner}
			if _, err := reader.sysctl(context.Background(), "hw.model"); err == nil {
				t.Fatal("sysctl returned no error")
			}
		})
	}
}

func TestHostInfoReportsCapacityAndCapabilities(t *testing.T) {
	version := host.Version{RunningKernel: "14.5-RELEASE", Machine: "amd64"}
	runnerCalls := 0
	commandRunner := statsFuncRunner{run: func(_ context.Context, name string, args ...string) (runner.Result, error) {
		runnerCalls++
		switch name {
		case "/sbin/sysctl":
			switch args[1] {
			case "hw.model":
				return runner.Result{Stdout: []byte("Test CPU\n")}, nil
			case "hw.ncpu":
				return runner.Result{Stdout: []byte("4\n")}, nil
			case "hw.physmem":
				return runner.Result{Stdout: []byte("1073741824\n")}, nil
			}
		}
		return runner.Result{}, nil
	}}
	store := &systemStore{}
	datasets := &systemZFS{list: []string{"pool"}}
	reader := NewSystemReader(store, datasets, commandRunner, systemProber{version: version}, "v1.2.3")
	info, err := reader.HostInfo(context.Background())
	if err != nil {
		t.Fatalf("HostInfo error: %v", err)
	}
	if info.Version != availableInfo("v1.2.3") || info.Release != availableInfo("14.5-RELEASE") ||
		info.Architecture != availableInfo("amd64") || info.Runtime != availableInfo("direct CLI (no daemon)") ||
		info.CPUModel != availableInfo("Test CPU") || info.CPUCount != availableInfo("4") ||
		info.MemoryTotal != availableInfo("1.0 GiB") || info.ZFS.Status != StatusAvailable ||
		info.Jails.Status != StatusAvailable || info.PF.Status != StatusAvailable || info.RCTL.Status != StatusAvailable {
		t.Errorf("info = %+v", info)
	}
	if runnerCalls != 6 {
		t.Errorf("runner calls = %d, want 6", runnerCalls)
	}

	info, err = NewSystemReader(store, datasets, commandRunner, systemProber{}, "").HostInfo(context.Background())
	if err != nil || info.Version.Status != StatusUnavailable {
		t.Fatalf("empty version HostInfo = %+v, %v", info, err)
	}
}

func TestHostInfoMarksOptionalAndPrimaryFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader, _, _ := systemDiskFixture()
	if _, err := reader.HostInfo(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled HostInfo error = %v", err)
	}

	commandRunner := statsFuncRunner{run: func(_ context.Context, name string, args ...string) (runner.Result, error) {
		switch name {
		case "/sbin/sysctl":
			return runner.Result{ExitCode: 1}, nil
		default:
			return runner.Result{}, errors.New("optional")
		}
	}}
	datasets := &systemZFS{listErr: errors.New("zfs")}
	reader = NewSystemReader(&systemStore{}, datasets, commandRunner,
		systemProber{version: host.Version{RunningKernel: "14.5-RELEASE", Machine: "amd64"}}, "v1")
	info, err := reader.HostInfo(context.Background())
	if err != nil {
		t.Fatalf("partial HostInfo error: %v", err)
	}
	if info.CPUModel.Status != StatusUnavailable || info.CPUCount.Status != StatusUnavailable ||
		info.MemoryTotal.Status != StatusUnavailable || info.ZFS.Status != StatusUnavailable ||
		info.Jails.Status != StatusUnavailable || info.PF.Status != StatusUnavailable ||
		info.RCTL.Status != StatusUnavailable {
		t.Errorf("partial info = %+v", info)
	}

	failRunner := statsFuncRunner{run: func(context.Context, string, ...string) (runner.Result, error) {
		return runner.Result{ExitCode: 1}, nil
	}}
	reader = NewSystemReader(&systemStore{}, datasets, failRunner, systemProber{err: errors.New("probe")}, "")
	info, err = reader.HostInfo(context.Background())
	if !errors.Is(err, ErrHostInfoUnavailable) || info.Release.Status != StatusUnavailable ||
		info.Runtime.Status != StatusAvailable {
		t.Fatalf("failed HostInfo = %+v, %v", info, err)
	}

	// Invalid measured values remain explicit unavailable markers.
	badRunner := statsFuncRunner{run: func(_ context.Context, name string, args ...string) (runner.Result, error) {
		if name == "/sbin/sysctl" {
			switch args[1] {
			case "hw.model":
				return runner.Result{Stdout: []byte("CPU")}, nil
			case "hw.ncpu":
				return runner.Result{Stdout: []byte("0")}, nil
			case "hw.physmem":
				return runner.Result{Stdout: []byte("bad")}, nil
			}
		}
		return runner.Result{}, nil
	}}
	reader = NewSystemReader(&systemStore{}, &systemZFS{}, badRunner, systemProber{}, "")
	info, err = reader.HostInfo(context.Background())
	if err != nil || info.CPUCount.Status != StatusUnavailable || info.MemoryTotal.Status != StatusUnavailable ||
		info.Release.Status != StatusUnavailable || info.Architecture.Status != StatusUnavailable {
		t.Fatalf("invalid metrics HostInfo = %+v, %v", info, err)
	}
}

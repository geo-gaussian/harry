package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeRunStore struct {
	state.Store
	images        state.ImagesFile
	jails         state.JailsFile
	builds        state.BuildsFile
	ports         state.PortsFile
	lockCalls     int
	lockErrAt     int
	lockErr       error
	loadImagesErr error
	loadJailsAt   map[int]error
	loadPortsAt   map[int]error
	jailsOnLoad   map[int]state.JailsFile
	portsOnLoad   map[int]state.PortsFile
	saveJailsAt   int
	savePortsAt   int
	saveImagesAt  int
	saveJailsErr  error
	savePortsErr  error
	saveImagesErr error
	jailsSaves    int
	portsSaves    int
	imagesSaves   int
	appends       int
	appendErr     error
	events        []state.Event
	savedJails    state.JailsFile
	savedPorts    state.PortsFile
	savedImages   state.ImagesFile
	savedBuilds   state.BuildsFile
	buildsSaves   int
	loadBuildsErr error
	saveBuildsErr error

	volumes        state.VolumesFile
	loadVolumesErr error
	saveVolumesErr error
	saveVolumesAt  int
	volumesSaves   int
}

var _ state.Store = (*fakeRunStore)(nil)

func (f *fakeRunStore) Lock(context.Context) (state.Unlock, error) {
	f.lockCalls++
	if f.lockErr != nil && (f.lockErrAt == 0 || f.lockErrAt == f.lockCalls) {
		return nil, f.lockErr
	}
	return func() error { return nil }, nil
}

func (f *fakeRunStore) LoadJails(context.Context) (state.JailsFile, error) {
	if err := f.loadJailsAt[f.lockCalls]; err != nil {
		return state.JailsFile{}, err
	}
	if file, ok := f.jailsOnLoad[f.lockCalls]; ok {
		return file, nil
	}
	return state.JailsFile{
		SchemaVersion: state.SchemaVersion,
		Jails:         append([]jail.Jail(nil), f.jails.Jails...),
	}, nil
}

func (f *fakeRunStore) SaveJails(_ context.Context, file state.JailsFile) error {
	f.jailsSaves++
	if f.saveJailsErr != nil && (f.saveJailsAt == 0 || f.saveJailsAt == f.jailsSaves) {
		return f.saveJailsErr
	}
	file.SchemaVersion = state.SchemaVersion
	f.savedJails = file
	f.jails = file
	return nil
}

func (f *fakeRunStore) LoadImages(context.Context) (state.ImagesFile, error) {
	if f.loadImagesErr != nil {
		return state.ImagesFile{}, f.loadImagesErr
	}
	return state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion,
		Images:        append([]jail.Image(nil), f.images.Images...),
		Layers:        append([]jail.Layer(nil), f.images.Layers...),
	}, nil
}

func (f *fakeRunStore) SaveImages(_ context.Context, file state.ImagesFile) error {
	f.imagesSaves++
	if f.saveImagesErr != nil && (f.saveImagesAt == 0 || f.saveImagesAt == f.imagesSaves) {
		return f.saveImagesErr
	}
	file.SchemaVersion = state.ImagesSchemaVersion
	f.savedImages = file
	f.images = file
	return nil
}

func (f *fakeRunStore) LoadPorts(context.Context) (state.PortsFile, error) {
	if err := f.loadPortsAt[f.lockCalls]; err != nil {
		return state.PortsFile{}, err
	}
	if file, ok := f.portsOnLoad[f.lockCalls]; ok {
		return file, nil
	}
	return state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     append([]state.AddressAllocation(nil), f.ports.Addresses...),
		Ports:         append([]state.PortAllocation(nil), f.ports.Ports...),
	}, nil
}

func (f *fakeRunStore) SavePorts(_ context.Context, file state.PortsFile) error {
	f.portsSaves++
	if f.savePortsErr != nil && (f.savePortsAt == 0 || f.savePortsAt == f.portsSaves) {
		return f.savePortsErr
	}
	file.SchemaVersion = state.SchemaVersion
	f.savedPorts = file
	f.ports = file
	return nil
}

func (f *fakeRunStore) LoadVolumes(context.Context) (state.VolumesFile, error) {
	if f.loadVolumesErr != nil {
		return state.VolumesFile{}, f.loadVolumesErr
	}
	return state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion,
		Volumes: append([]jail.Volume(nil), f.volumes.Volumes...)}, nil
}

func (f *fakeRunStore) SaveVolumes(_ context.Context, file state.VolumesFile) error {
	f.volumesSaves++
	if f.saveVolumesErr != nil && (f.saveVolumesAt == 0 || f.saveVolumesAt == f.volumesSaves) {
		return f.saveVolumesErr
	}
	file.SchemaVersion = state.VolumesSchemaVersion
	f.volumes = file
	return nil
}

func (f *fakeRunStore) AppendEvent(_ context.Context, event state.Event) error {
	f.appends++
	if f.appendErr != nil {
		return f.appendErr
	}
	f.events = append(f.events, event)
	return nil
}

type fakeRunZFS struct {
	cloneErr       error
	destroyErr     error
	getErrAt       string
	getErr         error
	mounted        string
	mountpoint     string
	clones         []string
	destroyed      []string
	destroyFunc    func(context.Context, string, bool) error
	datasets       []string
	listErr        error
	snapshotExists func(context.Context, string, string) (bool, error)
	listSnapshots  func(context.Context, string) ([]string, error)
	properties     map[string]string
}

var _ zfs.Manager = (*fakeRunZFS)(nil)

func (f *fakeRunZFS) Clone(_ context.Context, snapshot, target string) error {
	f.clones = append(f.clones, snapshot+" -> "+target)
	return f.cloneErr
}

func (f *fakeRunZFS) Destroy(ctx context.Context, dataset string, recursive bool) error {
	f.destroyed = append(f.destroyed, dataset)
	if f.destroyFunc != nil {
		return f.destroyFunc(ctx, dataset, recursive)
	}
	return f.destroyErr
}

func (f *fakeRunZFS) GetProperty(_ context.Context, dataset, key string) (string, error) {
	if f.getErrAt == key || f.getErrAt == dataset+"|"+key {
		return "", f.getErr
	}
	if value, ok := f.properties[dataset+"|"+key]; ok {
		return value, nil
	}
	switch key {
	case "mounted":
		if f.mounted == "" {
			return "yes", nil
		}
		return f.mounted, nil
	case "mountpoint":
		return f.mountpoint, nil
	default:
		return "", nil
	}
}

func (f *fakeRunZFS) EnsureDataset(context.Context, string) (bool, error) { return true, nil }
func (f *fakeRunZFS) Exists(context.Context, string) (bool, error)        { return false, nil }
func (f *fakeRunZFS) List(context.Context) ([]string, error) {
	return append([]string(nil), f.datasets...), f.listErr
}
func (f *fakeRunZFS) Snapshot(context.Context, string, string) error { return nil }
func (f *fakeRunZFS) Mount(context.Context, string) error            { return nil }
func (f *fakeRunZFS) Unmount(context.Context, string, bool) error    { return nil }
func (f *fakeRunZFS) Rename(context.Context, string, string) error   { return nil }
func (f *fakeRunZFS) Diff(context.Context, string, string) ([]string, error) {
	return nil, nil
}
func (f *fakeRunZFS) SetProperty(context.Context, string, string, string) error {
	return nil
}

type fakeRunJail struct {
	list         []jail.Runtime
	listErr      error
	startErr     error
	removeErr    error
	jid          int
	params       jail.Params
	starts       int
	removes      []string
	writeConfig  bool
	execResult   runner.Result
	execErr      error
	execRef      string
	execCommand  []string
	execAttached bool
	execCalls    int
	stopErr      error
	stopFunc     func(context.Context, string, string, time.Duration) error
	stopRef      string
	stopSignal   string
	stopTimeout  time.Duration
	stopCalls    int
	unmountErr   error
	unmountCalls map[string]int
	unmounted    []string
	removeCalls  int
	listFunc     func(context.Context) ([]jail.Runtime, error)
}

var _ jail.Manager = (*fakeRunJail)(nil)

func (f *fakeRunJail) List(ctx context.Context) ([]jail.Runtime, error) {
	if f.listFunc != nil {
		return f.listFunc(ctx)
	}
	return append([]jail.Runtime(nil), f.list...), f.listErr
}

func (f *fakeRunJail) Start(_ context.Context, params jail.Params) (int, error) {
	f.starts++
	f.params = params
	if f.writeConfig {
		if err := os.MkdirAll(filepath.Dir(params.ConfigPath), 0o700); err != nil {
			return 0, err
		}
		if err := os.WriteFile(params.ConfigPath, []byte("fake"), 0o600); err != nil {
			return 0, err
		}
	}
	return f.jid, f.startErr
}

func (f *fakeRunJail) Remove(_ context.Context, ref string) error {
	f.removeCalls++
	f.removes = append(f.removes, ref)
	return f.removeErr
}

func (f *fakeRunJail) Exec(_ context.Context, ref string, command []string, attached bool) (runner.Result, error) {
	f.execCalls++
	f.execRef = ref
	f.execCommand = append([]string(nil), command...)
	f.execAttached = attached
	return f.execResult, f.execErr
}

func (f *fakeRunJail) Stop(ctx context.Context, ref, signal string, timeout time.Duration) error {
	f.stopCalls++
	f.stopRef = ref
	f.stopSignal = signal
	f.stopTimeout = timeout
	if f.stopFunc != nil {
		return f.stopFunc(ctx, ref, signal, timeout)
	}
	return f.stopErr
}

func (f *fakeRunJail) Unmount(_ context.Context, path string) error {
	f.unmounted = append(f.unmounted, path)
	if f.unmountErr != nil {
		return f.unmountErr
	}
	if f.unmountCalls == nil {
		f.unmountCalls = make(map[string]int)
	}
	f.unmountCalls[path]++
	if f.unmountCalls[path] > 1 {
		return errors.New("not mounted")
	}
	return nil
}

type fakeRunAddresses struct {
	addErr    error
	removeErr error
	adds      []string
	removes   []string
}

func (f *fakeRunAddresses) AddAddress(_ context.Context, ifName, cidr string) error {
	f.adds = append(f.adds, ifName+" "+cidr)
	return f.addErr
}

func (f *fakeRunAddresses) RemoveAddress(_ context.Context, ifName, cidr string) error {
	f.removes = append(f.removes, ifName+" "+cidr)
	return f.removeErr
}

func testRunImage() jail.Image {
	return jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("a", 64),
		Dataset:    "zroot/harry/images/image",
		Snapshot:   "base",
	}
}

type fakeRunMounts struct {
	validateErr, mountErr, unmountErr       error
	validateCalls, mountCalls, unmountCalls int
	mountRoot, unmountRoot                  string
	validated, mounted, unmounted           []jail.Mount
}

func (f *fakeRunMounts) Validate(_ context.Context, mounts []jail.Mount) error {
	f.validateCalls++
	return f.validateErr
}

func (f *fakeRunMounts) MountAll(_ context.Context, root string, mounts []jail.Mount) error {
	f.mountCalls++
	f.mountRoot = root
	f.mounted = append(f.mounted, mounts...)
	return f.mountErr
}

func (f *fakeRunMounts) UnmountAll(_ context.Context, root string, mounts []jail.Mount) error {
	f.unmountCalls++
	f.unmountRoot = root
	f.unmounted = append(f.unmounted, mounts...)
	return f.unmountErr
}

type runFixture struct {
	runner    *Runner
	datasets  *fakeRunZFS
	jails     *fakeRunJail
	addresses *fakeRunAddresses
	redirects *fakeRunRedirects
	mounts    *fakeRunMounts
	release   *fakeNetworkRelease
	store     *fakeRunStore
	options   RunOptions
}

func newRunFixture(t *testing.T) *runFixture {
	t.Helper()

	store := &fakeRunStore{
		images:  state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{testRunImage()}},
		jails:   state.JailsFile{SchemaVersion: state.SchemaVersion},
		ports:   state.PortsFile{SchemaVersion: state.SchemaVersion},
		volumes: state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion},
	}
	datasets := &fakeRunZFS{mounted: "yes", mountpoint: t.TempDir()}
	jails := &fakeRunJail{jid: 7, writeConfig: true}
	addresses := &fakeRunAddresses{}
	redirects := &fakeRunRedirects{}
	mounts := &fakeRunMounts{}
	release := &fakeNetworkRelease{}
	runner := New(datasets, jails, addresses, store).
		WithRedirects(redirects).
		WithMounts(mounts).
		WithNetworkRelease(release)
	runner.now = func() time.Time {
		return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	}
	runner.newID = func() (string, error) { return "a1b2c3d4e5", nil }

	return &runFixture{
		runner:    runner,
		datasets:  datasets,
		jails:     jails,
		addresses: addresses,
		redirects: redirects,
		mounts:    mounts,
		release:   release,
		store:     store,
		options: RunOptions{
			DatasetRoot:       "zroot/harry",
			DataDir:           t.TempDir(),
			LogDir:            t.TempDir(),
			Subnet:            "10.0.0.0/24",
			Interface:         "lo1",
			ExternalInterface: "em0",
			DevfsRuleset:      "10",
			RuntimeMode:       jail.RuntimeEntryPoint,
			Command:           []string{"/bin/sh", "-c", "sleep 60"},
		},
	}
}

func TestRunRejectsAControlCharacterInTheCommand(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Command = []string{"/bin/sh", "-c", "exit\n3"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Run error = %v, want ErrInvalidOptions", err)
	}
	if fixture.jails.starts != 0 || len(fixture.datasets.clones) != 0 || len(fixture.addresses.adds) != 0 {
		t.Error("an invalid command created host resources")
	}
}

func TestRunUsesCustomNameHostnameAndAddress(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Hostname = "demo.example"
	fixture.options.IP = "10.0.0.9"

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.Name != "demo" || record.Hostname != "demo.example" || record.Address != "10.0.0.9" {
		t.Errorf("record = %+v", record)
	}
}

func TestRunDefaultsTheCommandAndHostname(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Command = nil

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.Hostname != "demo" {
		t.Errorf("Hostname = %q, want demo", record.Hostname)
	}
	if strings.Join(record.Command, " ") != "/bin/sh" {
		t.Errorf("Command = %v, want /bin/sh", record.Command)
	}
}

func TestRunControlStartsWithoutACommand(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.RuntimeMode = jail.RuntimeRunControl
	fixture.options.Command = nil

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.RuntimeMode != jail.RuntimeRunControl || len(record.Command) != 0 {
		t.Errorf("record = %+v", record)
	}
}

func TestRunDefaultsTheRuntimeMode(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.RuntimeMode = ""
	fixture.options.Command = nil

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.RuntimeMode != jail.RuntimeEntryPoint || strings.Join(record.Command, " ") != "/bin/sh" {
		t.Errorf("record = %+v", record)
	}
}

func TestRunKeepsExistingJails(t *testing.T) {
	fixture := newRunFixture(t)
	other := jail.Jail{
		ID:          "bbbbbbbbbb",
		Name:        "other",
		State:       jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint,
		NetworkMode: jail.NetworkLoopbackAlias,
	}
	fixture.store.jails.Jails = []jail.Jail{other}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.State != jail.StateRunning || len(fixture.store.savedJails.Jails) != 2 {
		t.Errorf("record = %+v, saved = %+v", record, fixture.store.savedJails.Jails)
	}
}

func TestRunReportsInvalidOptions(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		mutate func(*runFixture)
	}{
		{name: "subnet", mutate: func(f *runFixture) { f.options.Subnet = "10.0.0.0/31" }},
		{name: "dataset root", mutate: func(f *runFixture) { f.options.DatasetRoot = "" }},
		{name: "data dir", mutate: func(f *runFixture) { f.options.DataDir = "" }},
		{name: "log dir", mutate: func(f *runFixture) { f.options.LogDir = "" }},
		{name: "interface", mutate: func(f *runFixture) { f.options.Interface = "" }},
		{name: "devfs", mutate: func(f *runFixture) { f.options.DevfsRuleset = "ten" }},
		{name: "runtime", mutate: func(f *runFixture) { f.options.RuntimeMode = "other" }},
		{name: "run-control command", mutate: func(f *runFixture) {
			f.options.RuntimeMode = jail.RuntimeRunControl
		}},
		{name: "name", mutate: func(f *runFixture) { f.options.Name = "bad name" }},
		{name: "hostname", mutate: func(f *runFixture) { f.options.Hostname = "bad host" }},
		{name: "id", mutate: func(f *runFixture) { f.runner.newID = func() (string, error) { return "XYZ", nil } }},
		{name: "id error", mutate: func(f *runFixture) { f.runner.newID = func() (string, error) { return "", boom } }},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if err == nil {
				t.Fatal("Run returned no error")
			}
			if testCase.name == "id error" && !errors.Is(err, boom) {
				t.Fatalf("Run error = %v, want %v", err, boom)
			}
			if fixture.jails.starts != 0 {
				t.Error("invalid options started a jail")
			}
		})
	}
}

func TestRunRejectsAMissingImage(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.images.Images = nil

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrImageNotRegistered) || !strings.Contains(err.Error(), "harry pull") {
		t.Fatalf("Run error = %v, want ErrImageNotRegistered naming harry pull", err)
	}
	if fixture.datasets.clones != nil || fixture.jails.starts != 0 {
		t.Error("a missing image created resources")
	}
}

func TestRunRejectsAnIncompleteImage(t *testing.T) {
	fixture := newRunFixture(t)
	image := fixture.store.images.Images[0]
	image.Snapshot = ""
	fixture.store.images.Images[0] = image

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Run error = %v, want ErrInvalidOptions", err)
	}
}

func TestRunRejectsAnAmbiguousImage(t *testing.T) {
	fixture := newRunFixture(t)
	other := testRunImage()
	other.Identity = "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64)
	other.Digest = "sha256:" + strings.Repeat("b", 64)
	fixture.store.images.Images = append(fixture.store.images.Images, other)

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil {
		t.Fatal("Run returned no error for an ambiguous image")
	}
	if fixture.datasets.clones != nil || fixture.jails.starts != 0 {
		t.Error("an ambiguous image created resources")
	}
}

func TestRunRejectsDuplicateNamesAndIDs(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*runFixture)
		want   error
	}{
		{
			name: "state name",
			mutate: func(f *runFixture) {
				f.store.jails.Jails = []jail.Jail{{ID: "bbbbbbbbbb", Name: "hp-a1b2c3d4e5"}}
			},
			want: ErrNameInUse,
		},
		{
			name: "host name",
			mutate: func(f *runFixture) {
				f.jails.list = []jail.Runtime{{Name: "hp-a1b2c3d4e5"}}
			},
			want: ErrNameInUse,
		},
		{
			name: "id",
			mutate: func(f *runFixture) {
				f.store.jails.Jails = []jail.Jail{{ID: "a1b2c3d4e5", Name: "other"}}
			},
			want: ErrIDInUse,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("Run error = %v, want %v", err, testCase.want)
			}
			if fixture.datasets.clones != nil || fixture.jails.starts != 0 {
				t.Error("a duplicate created resources")
			}
		})
	}
}

func TestRunReportsListAndStateLoadFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		mutate func(*runFixture)
	}{
		{name: "host list", mutate: func(f *runFixture) { f.jails.listErr = boom }},
		{name: "lock", mutate: func(f *runFixture) { f.store.lockErrAt = 1; f.store.lockErr = boom }},
		{name: "images", mutate: func(f *runFixture) { f.store.loadImagesErr = boom }},
		{name: "jails", mutate: func(f *runFixture) { f.store.loadJailsAt = map[int]error{1: boom} }},
		{name: "ports", mutate: func(f *runFixture) { f.store.loadPortsAt = map[int]error{1: boom} }},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, boom) {
				t.Fatalf("Run error = %v, want %v", err, boom)
			}
		})
	}
}

func TestRunReportsReservationSaveFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name      string
		mutate    func(*runFixture)
		wantIs    error
		wantPorts int
	}{
		{
			name:   "ports",
			mutate: func(f *runFixture) { f.store.savePortsAt = 1; f.store.savePortsErr = boom },
			wantIs: boom,
		},
		{
			name:   "jails",
			mutate: func(f *runFixture) { f.store.saveJailsAt = 1; f.store.saveJailsErr = boom },
			wantIs: boom,
		},
		{
			name: "jails and release",
			mutate: func(f *runFixture) {
				f.store.saveJailsAt = 1
				f.store.saveJailsErr = boom
				f.store.savePortsAt = 2
				f.store.savePortsErr = boom
			},
			wantIs: boom,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, testCase.wantIs) {
				t.Fatalf("Run error = %v, want %v", err, testCase.wantIs)
			}
			if fixture.datasets.clones != nil || fixture.jails.starts != 0 {
				t.Error("a reservation failure created resources")
			}
		})
	}
}

func TestRunRejectsUnavailableAddresses(t *testing.T) {
	cases := []struct {
		name  string
		ip    string
		setup func(*runFixture)
		want  error
	}{
		{name: "network", ip: "10.0.0.0", want: ErrAddressUnavailable},
		{name: "gateway", ip: "10.0.0.1", want: ErrAddressUnavailable},
		{name: "broadcast", ip: "10.0.0.255", want: ErrAddressUnavailable},
		{name: "outside", ip: "10.0.1.2", want: ErrAddressUnavailable},
		{name: "invalid", ip: "nope", want: ErrAddressUnavailable},
		{name: "ipv6", ip: "::1", want: ErrAddressUnavailable},
		{
			name: "allocated",
			ip:   "10.0.0.9",
			setup: func(f *runFixture) {
				f.store.ports.Addresses = []state.AddressAllocation{{Address: "10.0.0.9", JailID: "bbbbbbbbbb"}}
			},
			want: ErrAddressUnavailable,
		},
		{
			name: "exhausted",
			setup: func(f *runFixture) {
				f.options.Subnet = "10.0.0.0/30"
				f.store.ports.Addresses = []state.AddressAllocation{{Address: "10.0.0.2", JailID: "bbbbbbbbbb"}}
			},
			want: ErrAddressExhausted,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			fixture.options.IP = testCase.ip
			if testCase.setup != nil {
				testCase.setup(fixture)
			}
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("Run error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestRunSkipsAnAllocatedAddress(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.ports.Addresses = []state.AddressAllocation{{Address: "10.0.0.2", JailID: "bbbbbbbbbb"}}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.Address != "10.0.0.3" {
		t.Errorf("Address = %q, want 10.0.0.3", record.Address)
	}
}

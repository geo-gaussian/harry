package lifecycle

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

type fakeRunStore struct {
	images        state.ImagesFile
	jails         state.JailsFile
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
		SchemaVersion: state.SchemaVersion,
		Images:        append([]jail.Image(nil), f.images.Images...),
	}, nil
}

func (f *fakeRunStore) SaveImages(_ context.Context, file state.ImagesFile) error {
	f.imagesSaves++
	if f.saveImagesErr != nil && (f.saveImagesAt == 0 || f.saveImagesAt == f.imagesSaves) {
		return f.saveImagesErr
	}
	file.SchemaVersion = state.SchemaVersion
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

func (f *fakeRunStore) AppendEvent(_ context.Context, event state.Event) error {
	f.appends++
	if f.appendErr != nil {
		return f.appendErr
	}
	f.events = append(f.events, event)
	return nil
}

type fakeRunZFS struct {
	cloneErr    error
	destroyErr  error
	getErrAt    string
	getErr      error
	mounted     string
	mountpoint  string
	clones      []string
	destroyed   []string
	destroyFunc func(context.Context, string, bool) error
	datasets    []string
	listErr     error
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

func (f *fakeRunZFS) GetProperty(_ context.Context, _, key string) (string, error) {
	if f.getErrAt == key {
		return "", f.getErr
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

func (f *fakeRunZFS) EnsureDataset(context.Context, string) (bool, error) { return false, nil }
func (f *fakeRunZFS) Exists(context.Context, string) (bool, error)        { return false, nil }
func (f *fakeRunZFS) List(context.Context) ([]string, error) {
	return append([]string(nil), f.datasets...), f.listErr
}
func (f *fakeRunZFS) Snapshot(context.Context, string, string) error { return nil }
func (f *fakeRunZFS) Mount(context.Context, string) error            { return nil }
func (f *fakeRunZFS) Unmount(context.Context, string, bool) error    { return nil }
func (f *fakeRunZFS) Rename(context.Context, string, string) error   { return nil }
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
	return f.unmountErr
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

type fakeRunRedirects struct {
	applyErr  error
	removeErr error
	applied   []network.Redirect
	jailIDs   []string
	applies   int
	removes   int
}

func (f *fakeRunRedirects) ApplyRedirects(_ context.Context, jailID string, redirects []network.Redirect) (network.Report, error) {
	f.applies++
	f.jailIDs = append(f.jailIDs, jailID)
	f.applied = append([]network.Redirect(nil), redirects...)
	return network.Report{Interface: "em0"}, f.applyErr
}

func (f *fakeRunRedirects) RemoveRedirects(_ context.Context, jailID string) error {
	f.removes++
	f.jailIDs = append(f.jailIDs, jailID)
	return f.removeErr
}

func testRunImage() jail.Image {
	return jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("a", 64),
		Dataset:    "zroot/azkaban/potions/image",
		Snapshot:   "base",
	}
}

type runFixture struct {
	runner    *Runner
	datasets  *fakeRunZFS
	jails     *fakeRunJail
	addresses *fakeRunAddresses
	redirects *fakeRunRedirects
	release   *fakeNetworkRelease
	store     *fakeRunStore
	options   RunOptions
}

func newRunFixture(t *testing.T) *runFixture {
	t.Helper()

	store := &fakeRunStore{
		images: state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{testRunImage()}},
		jails:  state.JailsFile{SchemaVersion: state.SchemaVersion},
		ports:  state.PortsFile{SchemaVersion: state.SchemaVersion},
	}
	datasets := &fakeRunZFS{mounted: "yes", mountpoint: t.TempDir()}
	jails := &fakeRunJail{jid: 7, writeConfig: true}
	addresses := &fakeRunAddresses{}
	redirects := &fakeRunRedirects{}
	release := &fakeNetworkRelease{}
	runner := New(datasets, jails, addresses, store).
		WithRedirects(redirects).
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
		release:   release,
		store:     store,
		options: RunOptions{
			DatasetRoot:       "zroot/azkaban",
			DataDir:           t.TempDir(),
			Subnet:            "10.0.0.0/24",
			Interface:         "lo1",
			ExternalInterface: "em0",
			DevfsRuleset:      "10",
			RuntimeMode:       jail.RuntimeEntryPoint,
			Command:           []string{"/bin/sh", "-c", "sleep 60"},
		},
	}
}

func TestRunStartsAJail(t *testing.T) {
	fixture := newRunFixture(t)

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if record.ID != "a1b2c3d4e5" || record.Name != "hp-a1b2c3d4e5" || record.Hostname != "hp-a1b2c3d4e5" {
		t.Errorf("id/name/hostname = %q/%q/%q", record.ID, record.Name, record.Hostname)
	}
	if record.State != jail.StateRunning || record.JID != 7 || record.StartedAt == nil {
		t.Errorf("state/jid/started = %v/%d/%v", record.State, record.JID, record.StartedAt)
	}
	if record.Address != "10.0.0.2" {
		t.Errorf("address = %q, want 10.0.0.2", record.Address)
	}
	if record.Dataset != "zroot/azkaban/jails/a1b2c3d4e5" {
		t.Errorf("dataset = %q", record.Dataset)
	}
	if record.ConfigPath != filepath.Join(fixture.options.DataDir, "jails", "a1b2c3d4e5.conf") {
		t.Errorf("config path = %q", record.ConfigPath)
	}
	if record.Image.Identity != testRunImage().Identity || record.Image.Repository != "freebsd" {
		t.Errorf("image ref = %+v", record.Image)
	}
	if record.RuntimeMode != jail.RuntimeEntryPoint || record.NetworkMode != jail.NetworkLoopbackAlias {
		t.Errorf("modes = %q/%q", record.RuntimeMode, record.NetworkMode)
	}
	if strings.Join(record.Command, " ") != "/bin/sh -c sleep 60" {
		t.Errorf("command = %v", record.Command)
	}
	if !record.CreatedAt.Equal(time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("CreatedAt = %v", record.CreatedAt)
	}

	wantClone := "zroot/azkaban/potions/image@base -> zroot/azkaban/jails/a1b2c3d4e5"
	if len(fixture.datasets.clones) != 1 || fixture.datasets.clones[0] != wantClone {
		t.Errorf("clones = %v, want %q", fixture.datasets.clones, wantClone)
	}
	if len(fixture.addresses.adds) != 1 || fixture.addresses.adds[0] != "lo1 10.0.0.2/24" {
		t.Errorf("address adds = %v, want lo1 10.0.0.2/24", fixture.addresses.adds)
	}
	if len(fixture.addresses.removes) != 0 {
		t.Errorf("address removes = %v, want none", fixture.addresses.removes)
	}
	if fixture.jails.starts != 1 {
		t.Fatalf("starts = %d, want 1", fixture.jails.starts)
	}
	if fixture.jails.params.Path != fixture.datasets.mountpoint {
		t.Errorf("jail path = %q, want %q", fixture.jails.params.Path, fixture.datasets.mountpoint)
	}
	if fixture.jails.params.IP4Addr != "10.0.0.2" || fixture.jails.params.DevfsRuleset != "10" {
		t.Errorf("params = %+v", fixture.jails.params)
	}
	if fixture.jails.params.ConfigPath != record.ConfigPath {
		t.Errorf("params config path = %q", fixture.jails.params.ConfigPath)
	}
	if _, err := os.Stat(record.ConfigPath); err != nil {
		t.Errorf("config file was not written: %v", err)
	}
	script, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-potter-start"))
	if err != nil {
		t.Fatalf("start script was not written: %v", err)
	}
	if !strings.Contains(string(script), "daemon -f") || !strings.Contains(string(script), "sleep 60") {
		t.Errorf("start script = %q", script)
	}
	if !strings.Contains(string(script), `echo "$status" > /.harry-potter-exit`) {
		t.Errorf("start script does not record the exit status: %q", script)
	}

	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].State != jail.StateRunning {
		t.Errorf("saved jails = %+v", fixture.store.savedJails.Jails)
	}
	if len(fixture.store.savedPorts.Addresses) != 1 || fixture.store.savedPorts.Addresses[0].Address != "10.0.0.2" {
		t.Errorf("saved addresses = %+v", fixture.store.savedPorts.Addresses)
	}
	if len(fixture.datasets.destroyed) != 0 || len(fixture.jails.removes) != 0 {
		t.Error("a successful run rolled back resources")
	}
}

func attachJailList(f *runFixture) {
	calls := 0
	f.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []jail.Runtime{{JID: 7, Name: "hp-a1b2c3d4e5"}}, nil
	}
}

func TestRunAttached(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	fixture.jails.execResult = runner.Result{ExitCode: 7}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.State != jail.StateExited || record.ExitCode == nil || *record.ExitCode != 7 {
		t.Errorf("record = %+v, want exited with code 7", record)
	}
	if !fixture.jails.execAttached {
		t.Error("attached run did not attach jexec")
	}
	if strings.Join(fixture.jails.execCommand, " ") != "/bin/sh -c sleep 60" {
		t.Errorf("exec command = %v", fixture.jails.execCommand)
	}
	if fixture.jails.removeCalls != 1 {
		t.Errorf("jail removes = %d, want 1", fixture.jails.removeCalls)
	}
	if fixture.release.calls != 1 || len(fixture.release.targets) != 1 || fixture.release.targets[0].ID != record.ID {
		t.Errorf("release = %+v", fixture.release)
	}
	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].State != jail.StateExited {
		t.Errorf("saved jails = %+v", fixture.store.savedJails.Jails)
	}
	if fixture.store.savedJails.Jails[0].ExitCode == nil || *fixture.store.savedJails.Jails[0].ExitCode != 7 {
		t.Errorf("saved exit code = %v", fixture.store.savedJails.Jails[0].ExitCode)
	}
	if len(fixture.store.events) != 1 || fixture.store.events[0].Action != "jail.exit" {
		t.Errorf("events = %+v", fixture.store.events)
	}
	script, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-potter-start"))
	if err != nil {
		t.Fatalf("start script was not written: %v", err)
	}
	if !strings.Contains(string(script), "sleep 3600") {
		t.Errorf("attached start script = %q, want the placeholder", script)
	}
	status, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-potter-exit"))
	if err != nil {
		t.Fatalf("exit status was not written: %v", err)
	}
	if strings.TrimSpace(string(status)) != "7" {
		t.Errorf("exit status = %q, want 7", status)
	}
}

func TestRunAttachedRollsBackWhenExecFails(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	fixture.jails.execErr = errors.New("jexec failed")

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.jails.removeCalls != 1 {
		t.Errorf("jail removes = %d, want 1", fixture.jails.removeCalls)
	}
	if len(fixture.datasets.destroyed) != 1 || len(fixture.addresses.removes) != 1 {
		t.Errorf("destroyed=%v address removes=%v", fixture.datasets.destroyed, fixture.addresses.removes)
	}
	if fixture.release.calls != 0 {
		t.Errorf("release calls = %d, want 0", fixture.release.calls)
	}
	if len(fixture.store.savedJails.Jails) != 0 || len(fixture.store.savedPorts.Ports) != 0 {
		t.Errorf("state remains after rollback: %+v %+v", fixture.store.savedJails, fixture.store.savedPorts)
	}
}

func TestRunAttachedReportsRemoveFailure(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	fixture.jails.removeErr = errors.New("remove failed")

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.release.calls != 0 {
		t.Errorf("release calls = %d, want 0", fixture.release.calls)
	}
}

func TestRunAttachedReportsReleaseFailure(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	fixture.jails.execResult = runner.Result{ExitCode: 9}
	fixture.release.err = errors.New("release failed")

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.release.calls != 1 {
		t.Errorf("release calls = %d, want 1", fixture.release.calls)
	}
	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].State != jail.StateExited {
		t.Errorf("saved jails = %+v, want an exited record", fixture.store.savedJails.Jails)
	}
	if fixture.store.savedJails.Jails[0].ExitCode == nil || *fixture.store.savedJails.Jails[0].ExitCode != 9 {
		t.Errorf("saved exit code = %v, want 9", fixture.store.savedJails.Jails[0].ExitCode)
	}
}

func TestRunAttachedReportsExitStatusWriteFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	attachJailList(fixture)
	boom := errors.New("write failed")
	fixture.runner.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if strings.HasSuffix(path, ".harry-potter-exit") {
			return boom
		}
		return os.WriteFile(path, data, mode)
	}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestWriteExitStatusRequiresAMountpoint(t *testing.T) {
	fixture := newRunFixture(t)
	if err := fixture.runner.writeExitStatus(runPlan{}, 0); err == nil {
		t.Fatal("writeExitStatus returned no error without a mountpoint")
	}
}

func TestRunAttachedReplacementJailIsLeftAlone(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	calls := 0
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []jail.Runtime{{JID: 8, Name: "hp-a1b2c3d4e5"}}, nil
	}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if fixture.jails.removeCalls != 0 {
		t.Errorf("removed a replacement jail: %v", fixture.jails.removes)
	}
	if record.State != jail.StateExited {
		t.Errorf("record = %+v, want exited", record)
	}
}

func TestRunAttachedReportsListFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	boom := errors.New("list failed")
	calls := 0
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return nil, boom
	}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
	if fixture.release.calls != 0 {
		t.Errorf("release calls = %d, want 0", fixture.release.calls)
	}
}

func TestRunAttachedReportsRecordCheckLockFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	attachJailList(fixture)
	boom := errors.New("lock failed")
	fixture.store.lockErrAt = 3
	fixture.store.lockErr = boom

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestRunAttachedReportsRecordCheckLoadFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	attachJailList(fixture)
	boom := errors.New("load failed")
	fixture.store.loadJailsAt = map[int]error{3: boom}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestAttachedRecordMatchesRejectsAChangedJail(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5", Name: "hp-a1b2c3d4e5", JID: 7, State: jail.StateRunning}
	fixture.store.jails.Jails = []jail.Jail{{ID: target.ID, Name: target.Name, JID: 8, State: jail.StateRunning}}

	matches, err := fixture.runner.attachedRecordMatches(context.Background(), target)
	if err != nil {
		t.Fatalf("attachedRecordMatches error: %v", err)
	}
	if matches {
		t.Error("attachedRecordMatches accepted a changed JID")
	}
}

func TestRunAttachedSkipsAChangedRecord(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		return []jail.Runtime{{JID: 7, Name: "hp-a1b2c3d4e5"}}, nil
	}
	target := jail.Jail{ID: "a1b2c3d4e5", Name: "hp-a1b2c3d4e5", JID: 7, State: jail.StateRunning}
	fixture.store.jails.Jails = []jail.Jail{{ID: target.ID, Name: target.Name, JID: 8, State: jail.StateRunning}}

	removed, err := fixture.runner.removeAttachedJail(context.Background(), target)
	if err != nil {
		t.Fatalf("removeAttachedJail error: %v", err)
	}
	if removed {
		t.Error("removeAttachedJail removed a changed record")
	}
}

func TestAttachedRecordMatchesReportsAMissingRecord(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "missing", Name: "hp-a1b2c3d4e5", JID: 7, State: jail.StateRunning}

	matches, err := fixture.runner.attachedRecordMatches(context.Background(), target)
	if err != nil {
		t.Fatalf("attachedRecordMatches error: %v", err)
	}
	if matches {
		t.Error("attachedRecordMatches accepted a missing record")
	}
}

func TestRunAttachedReportsMarkExitedFailure(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	boom := errors.New("save failed")
	fixture.store.saveJailsAt = 3
	fixture.store.saveJailsErr = boom

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestMarkExitedReportsLockFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	fixture.store.jails.Jails = []jail.Jail{target}
	boom := errors.New("lock failed")
	fixture.store.lockErrAt = 1
	fixture.store.lockErr = boom

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsLoadFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	boom := errors.New("load failed")
	fixture.store.loadJailsAt = map[int]error{1: boom}

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsSaveFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	fixture.store.jails.Jails = []jail.Jail{target}
	boom := errors.New("save failed")
	fixture.store.saveJailsAt = 1
	fixture.store.saveJailsErr = boom

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsEventFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	fixture.store.jails.Jails = []jail.Jail{target}
	boom := errors.New("event failed")
	fixture.store.appendErr = boom

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsAMissingRecord(t *testing.T) {
	fixture := newRunFixture(t)
	if _, err := fixture.runner.markExited(context.Background(), jail.Jail{ID: "missing"}, 0); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("markExited error = %v, want ErrJailNotFound", err)
	}
}

func TestMarkExitedSkipsOtherRecords(t *testing.T) {
	fixture := newRunFixture(t)
	other := jail.Jail{ID: "ffffffffff", State: jail.StateRunning}
	target := jail.Jail{ID: "a1b2c3d4e5", State: jail.StateRunning}
	fixture.store.jails.Jails = []jail.Jail{other, target}

	record, err := fixture.runner.markExited(context.Background(), target, 3)
	if err != nil {
		t.Fatalf("markExited error: %v", err)
	}
	if record.State != jail.StateExited || record.ExitCode == nil || *record.ExitCode != 3 {
		t.Errorf("record = %+v", record)
	}
	if fixture.store.savedJails.Jails[0].State != jail.StateRunning {
		t.Errorf("other record changed: %+v", fixture.store.savedJails.Jails[0])
	}
}

func TestRunPublishesPorts(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Publish = []string{"8080:80", "127.0.0.1:8443:443/udp"}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(record.Ports) != 2 {
		t.Fatalf("ports = %+v, want two", record.Ports)
	}
	if record.Ports[0] != (jail.PortBinding{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"}) {
		t.Errorf("ports[0] = %+v", record.Ports[0])
	}
	if record.Ports[1] != (jail.PortBinding{HostIP: "127.0.0.1", HostPort: "8443", JailPort: "443", Protocol: "udp"}) {
		t.Errorf("ports[1] = %+v", record.Ports[1])
	}
	if len(fixture.store.savedPorts.Ports) != 2 {
		t.Fatalf("saved ports = %+v", fixture.store.savedPorts.Ports)
	}
	if fixture.store.savedPorts.Ports[0].JailID != record.ID || fixture.store.savedPorts.Ports[0].HostPort != 8080 {
		t.Errorf("saved ports[0] = %+v", fixture.store.savedPorts.Ports[0])
	}
	if fixture.redirects.applies != 1 {
		t.Fatalf("applies = %d, want 1", fixture.redirects.applies)
	}
	if len(fixture.redirects.applied) != 2 || fixture.redirects.applied[0].JailIP != record.Address {
		t.Errorf("applied redirects = %+v", fixture.redirects.applied)
	}
	if fixture.redirects.applied[0].HostPort != 8080 || fixture.redirects.applied[1].Protocol != "udp" {
		t.Errorf("applied redirects = %+v", fixture.redirects.applied)
	}
	if len(fixture.jails.params.Allow) != 1 || fixture.jails.params.Allow[0] != "reserved_ports" {
		t.Errorf("allow = %v, want reserved_ports for a low jail port", fixture.jails.params.Allow)
	}
}

func TestRunDoesNotGrantReservedPortsForAHighJailPort(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Publish = []string{"8080:8080"}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(fixture.jails.params.Allow) != 0 {
		t.Errorf("allow = %v, want none for a high jail port", fixture.jails.params.Allow)
	}
}

func TestRunRejectsAConflictingHostPortBeforeCreatingResources(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.ports.Ports = []state.PortAllocation{{
		HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "ffffffffff",
	}}
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, state.ErrPortInUse) {
		t.Fatalf("Run error = %v, want ErrPortInUse", err)
	}
	if fixture.jails.starts != 0 || len(fixture.datasets.clones) != 0 || len(fixture.addresses.adds) != 0 {
		t.Error("a conflicting run created host resources")
	}
	if fixture.store.portsSaves != 0 || fixture.store.jailsSaves != 0 {
		t.Errorf("state was written: ports=%d jails=%d", fixture.store.portsSaves, fixture.store.jailsSaves)
	}
}

func TestRunRejectsPublishingWithoutAPfAdapter(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.runner.redirects = nil
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Run error = %v, want ErrInvalidOptions", err)
	}
	if fixture.jails.starts != 0 || len(fixture.datasets.clones) != 0 {
		t.Error("run created host resources without a pf adapter")
	}
}

func TestRunRejectsPublishingWithoutAnExternalInterface(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.ExternalInterface = ""
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Run error = %v, want ErrInvalidOptions", err)
	}
}

func TestRunRejectsAnInvalidPublishValue(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Publish = []string{"bad"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidPortBinding) {
		t.Fatalf("Run error = %v, want ErrInvalidPortBinding", err)
	}
	if fixture.jails.starts != 0 || fixture.store.portsSaves != 0 {
		t.Error("an invalid publish value created resources")
	}
}

func TestRunRollsBackWhenPublishingFails(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.redirects.applyErr = errors.New("pf failed")
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.jails.removeCalls != 1 {
		t.Errorf("jail removes = %d, want 1", fixture.jails.removeCalls)
	}
	if len(fixture.datasets.destroyed) != 1 {
		t.Errorf("destroyed = %v, want the clone", fixture.datasets.destroyed)
	}
	if len(fixture.addresses.removes) != 1 {
		t.Errorf("address removes = %v, want one", fixture.addresses.removes)
	}
	if fixture.redirects.removes != 1 {
		t.Errorf("redirect removes = %d, want 1", fixture.redirects.removes)
	}
	if len(fixture.store.savedPorts.Ports) != 0 || len(fixture.store.savedPorts.Addresses) != 0 {
		t.Errorf("allocations remain after rollback: %+v", fixture.store.savedPorts)
	}
}

func TestRunReleasesPortsWhenTheRecordCannotBeSaved(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.saveJailsErr = errors.New("boom")
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil {
		t.Fatal("Run returned no error")
	}
	if len(fixture.store.savedPorts.Ports) != 0 || len(fixture.store.savedPorts.Addresses) != 0 {
		t.Errorf("saved ports = %+v, want none", fixture.store.savedPorts)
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
	if !errors.Is(err, ErrImageNotRegistered) || !strings.Contains(err.Error(), "hp pull") {
		t.Fatalf("Run error = %v, want ErrImageNotRegistered naming hp pull", err)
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

func TestRunRollsBackCloneAndStateOnFailure(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name        string
		mutate      func(*runFixture)
		want        error
		wantDestroy int
		wantRemove  int
	}{
		{
			name:       "alias add",
			mutate:     func(f *runFixture) { f.addresses.addErr = boom },
			want:       boom,
			wantRemove: 0,
		},
		{
			name:        "clone",
			mutate:      func(f *runFixture) { f.datasets.cloneErr = boom },
			want:        boom,
			wantDestroy: 0,
			wantRemove:  1,
		},
		{
			name:        "mount check",
			mutate:      func(f *runFixture) { f.datasets.getErrAt = "mounted"; f.datasets.getErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mountpoint",
			mutate:      func(f *runFixture) { f.datasets.getErrAt = "mountpoint"; f.datasets.getErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "relative mountpoint",
			mutate:      func(f *runFixture) { f.datasets.mountpoint = "relative" },
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "not mounted",
			mutate:      func(f *runFixture) { f.datasets.mounted = "no" },
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "start",
			mutate:      func(f *runFixture) { f.jails.startErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mark running",
			mutate:      func(f *runFixture) { f.store.saveJailsAt = 2; f.store.saveJailsErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mark lock",
			mutate:      func(f *runFixture) { f.store.lockErrAt = 2; f.store.lockErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mark load",
			mutate:      func(f *runFixture) { f.store.loadJailsAt = map[int]error{2: boom} },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name: "mark disappeared",
			mutate: func(f *runFixture) {
				f.store.jailsOnLoad = map[int]state.JailsFile{2: {SchemaVersion: state.SchemaVersion}}
			},
			wantDestroy: 1,
			wantRemove:  1,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if err == nil {
				t.Fatal("Run returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("Run error = %v, want %v", err, testCase.want)
			}
			if len(fixture.datasets.destroyed) != testCase.wantDestroy {
				t.Errorf("destroyed = %v, want %d", fixture.datasets.destroyed, testCase.wantDestroy)
			}
			if len(fixture.addresses.removes) != testCase.wantRemove {
				t.Errorf("address removes = %v, want %d", fixture.addresses.removes, testCase.wantRemove)
			}
			if len(fixture.store.savedJails.Jails) != 0 {
				t.Errorf("saved jails = %+v, want none", fixture.store.savedJails.Jails)
			}
			if len(fixture.store.savedPorts.Addresses) != 0 {
				t.Errorf("saved addresses = %+v, want none", fixture.store.savedPorts.Addresses)
			}
			config := filepath.Join(fixture.options.DataDir, "jails", "a1b2c3d4e5.conf")
			if _, statErr := os.Stat(config); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("config file still exists: %v", statErr)
			}
		})
	}
}

func TestRunRemovesTheJailWhenMarkingRunningFails(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.saveJailsAt = 2
	fixture.store.saveJailsErr = errors.New("boom")

	_, _ = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if len(fixture.jails.removes) != 1 || fixture.jails.removes[0] != "hp-a1b2c3d4e5" {
		t.Errorf("removes = %v, want the started jail", fixture.jails.removes)
	}
}

func TestRunRollbackKeepsOtherRecords(t *testing.T) {
	fixture := newRunFixture(t)
	other := jail.Jail{
		ID:          "bbbbbbbbbb",
		Name:        "other",
		State:       jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint,
		NetworkMode: jail.NetworkLoopbackAlias,
	}
	fixture.store.jails.Jails = []jail.Jail{other}
	fixture.store.ports.Addresses = []state.AddressAllocation{{Address: "10.0.0.5", JailID: other.ID}}
	fixture.store.ports.Ports = []state.PortAllocation{{
		HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: other.ID,
	}}
	fixture.datasets.cloneErr = errors.New("boom")

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err == nil {
		t.Fatal("Run returned no error")
	}
	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].ID != other.ID {
		t.Errorf("saved jails = %+v, want only the other jail", fixture.store.savedJails.Jails)
	}
	if len(fixture.store.savedPorts.Addresses) != 1 || fixture.store.savedPorts.Addresses[0].Address != "10.0.0.5" {
		t.Errorf("saved addresses = %+v", fixture.store.savedPorts.Addresses)
	}
	if len(fixture.store.savedPorts.Ports) != 1 || fixture.store.savedPorts.Ports[0].HostPort != 8080 {
		t.Errorf("saved ports = %+v", fixture.store.savedPorts.Ports)
	}
}

func TestRunJoinsRollbackFailures(t *testing.T) {
	cause := errors.New("cause")
	rollbackErr := errors.New("rollback")
	cases := []struct {
		name   string
		mutate func(*runFixture)
	}{
		{
			name: "jail remove",
			mutate: func(f *runFixture) {
				f.store.saveJailsAt = 2
				f.store.saveJailsErr = cause
				f.jails.removeErr = rollbackErr
			},
		},
		{
			name: "destroy",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.datasets.destroyErr = rollbackErr
			},
		},
		{
			name: "config remove",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.runner.remove = func(string) error { return rollbackErr }
			},
		},
		{
			name: "alias remove",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.addresses.removeErr = rollbackErr
			},
		},
		{
			name: "rollback lock",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.lockErrAt = 2
				f.store.lockErr = rollbackErr
			},
		},
		{
			name: "rollback jails",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.loadJailsAt = map[int]error{2: rollbackErr}
			},
		},
		{
			name: "rollback ports",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.loadPortsAt = map[int]error{2: rollbackErr}
			},
		},
		{
			name: "rollback save jails",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.saveJailsAt = 2
				f.store.saveJailsErr = rollbackErr
			},
		},
		{
			name: "rollback save ports",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.savePortsAt = 2
				f.store.savePortsErr = rollbackErr
			},
		},
		{
			name: "redirect remove",
			mutate: func(f *runFixture) {
				f.options.Publish = []string{"8080:80"}
				f.redirects.applyErr = cause
				f.redirects.removeErr = rollbackErr
			},
		},
		{
			name: "start script",
			mutate: func(f *runFixture) {
				f.runner.writeFile = func(string, []byte, os.FileMode) error { return cause }
				f.datasets.destroyErr = rollbackErr
			},
		},
		{
			name: "rollback list",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				calls := 0
				f.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
					calls++
					if calls == 1 {
						return nil, nil
					}
					return nil, rollbackErr
				}
			},
		},
		{
			name: "rollback jail still present",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				calls := 0
				f.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
					calls++
					if calls == 1 {
						return nil, nil
					}
					return []jail.Runtime{{Name: "hp-a1b2c3d4e5"}}, nil
				}
				f.jails.removeErr = rollbackErr
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, cause) {
				t.Fatalf("Run error = %v, want the cause", err)
			}
			if !errors.Is(err, rollbackErr) {
				t.Fatalf("Run error = %v, want the rollback failure", err)
			}
		})
	}
}

func TestNumeric(t *testing.T) {
	for _, value := range []string{"0", "10", "001"} {
		if !numeric(value) {
			t.Errorf("numeric(%q) = false, want true", value)
		}
	}
	for _, value := range []string{"", "ten", "+1", "-1", "1.5", "1 0"} {
		if numeric(value) {
			t.Errorf("numeric(%q) = true, want false", value)
		}
	}
}

func TestParseSubnet(t *testing.T) {
	for _, cidr := range []string{"10.0.0.0/24", "10.0.0.0/30"} {
		if _, err := parseSubnet(cidr); err != nil {
			t.Errorf("parseSubnet(%q) error: %v", cidr, err)
		}
	}
	for _, cidr := range []string{"", "10.0.0.0/31", "10.0.0.0/32", "::1/64", "nope"} {
		if _, err := parseSubnet(cidr); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("parseSubnet(%q) error = %v, want ErrInvalidOptions", cidr, err)
		}
	}
}

func TestAllocateAddress(t *testing.T) {
	prefix, _ := netip.ParsePrefix("10.0.0.0/24")
	allocated := []state.AddressAllocation{{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}}

	if address, err := allocateAddress(prefix, "", allocated); err != nil || address != "10.0.0.3" {
		t.Errorf("auto address = %q, %v; want 10.0.0.3", address, err)
	}
	if address, err := allocateAddress(prefix, "10.0.0.9", allocated); err != nil || address != "10.0.0.9" {
		t.Errorf("requested address = %q, %v; want 10.0.0.9", address, err)
	}
	if _, err := allocateAddress(prefix, "10.0.0.2", allocated); !errors.Is(err, ErrAddressUnavailable) {
		t.Errorf("allocated address error = %v", err)
	}

	small, _ := netip.ParsePrefix("10.0.0.0/30")
	if _, err := allocateAddress(small, "", []state.AddressAllocation{{Address: "10.0.0.2", JailID: "x"}}); !errors.Is(err, ErrAddressExhausted) {
		t.Errorf("exhausted error = %v", err)
	}
}

func TestBroadcastAddress(t *testing.T) {
	cases := map[string]string{
		"10.0.0.0/24": "10.0.0.255",
		"10.0.0.0/30": "10.0.0.3",
		"10.0.0.0/8":  "10.255.255.255",
	}
	for cidr, want := range cases {
		prefix, _ := netip.ParsePrefix(cidr)
		if got := broadcastAddress(prefix).String(); got != want {
			t.Errorf("broadcastAddress(%q) = %q, want %q", cidr, got, want)
		}
	}
}

func TestNewJailID(t *testing.T) {
	id, err := newJailID()
	if err != nil {
		t.Fatalf("newJailID error: %v", err)
	}
	if !jailIDPattern.MatchString(id) {
		t.Errorf("newJailID = %q, want ten lowercase hex characters", id)
	}
}

func TestNewJailIDReportsAReadError(t *testing.T) {
	oldRead := randRead
	t.Cleanup(func() { randRead = oldRead })
	randRead = func([]byte) (int, error) { return 0, errors.New("boom") }

	if _, err := newJailID(); err == nil {
		t.Fatal("newJailID returned no error")
	}
}

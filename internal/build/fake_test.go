package build

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

type fakeEngineStore struct {
	state.Store
	lockCalls        int
	unlockCalls      int
	loadBuildsCalls  int
	saveBuildsCalls  int
	loadImagesCalls  int
	saveImagesCalls  int
	appendCalls      int
	onLock           func() error
	onUnlock         func() error
	onLoadBuilds     func() error
	onSaveBuilds     func(state.BuildsFile) error
	onLoadImages     func() error
	loadImagesResult *state.ImagesFile
	onSaveImages     func(state.ImagesFile) error
	onAppendEvent    func(state.Event) error
	events           []state.Event
}

func (s *fakeEngineStore) Lock(ctx context.Context) (state.Unlock, error) {
	s.lockCalls++
	if s.onLock != nil {
		if err := s.onLock(); err != nil {
			return nil, err
		}
	}
	unlock, err := s.Store.Lock(ctx)
	if err != nil {
		return nil, err
	}
	return func() error {
		s.unlockCalls++
		if s.onUnlock != nil {
			if err := s.onUnlock(); err != nil {
				return err
			}
		}
		return unlock()
	}, nil
}

func (s *fakeEngineStore) LoadBuilds(ctx context.Context) (state.BuildsFile, error) {
	s.loadBuildsCalls++
	if s.onLoadBuilds != nil {
		if err := s.onLoadBuilds(); err != nil {
			return state.BuildsFile{}, err
		}
	}
	return s.Store.LoadBuilds(ctx)
}

func (s *fakeEngineStore) SaveBuilds(ctx context.Context, file state.BuildsFile) error {
	s.saveBuildsCalls++
	if s.onSaveBuilds != nil {
		if err := s.onSaveBuilds(file); err != nil {
			return err
		}
	}
	return s.Store.SaveBuilds(ctx, file)
}

func (s *fakeEngineStore) LoadImages(ctx context.Context) (state.ImagesFile, error) {
	s.loadImagesCalls++
	if s.onLoadImages != nil {
		if err := s.onLoadImages(); err != nil {
			return state.ImagesFile{}, err
		}
	}
	if s.loadImagesResult != nil {
		return *s.loadImagesResult, nil
	}
	return s.Store.LoadImages(ctx)
}

func (s *fakeEngineStore) SaveImages(ctx context.Context, file state.ImagesFile) error {
	s.saveImagesCalls++
	if s.onSaveImages != nil {
		if err := s.onSaveImages(file); err != nil {
			return err
		}
	}
	return s.Store.SaveImages(ctx, file)
}

func (s *fakeEngineStore) AppendEvent(ctx context.Context, event state.Event) error {
	s.appendCalls++
	s.events = append(s.events, event)
	if s.onAppendEvent != nil {
		if err := s.onAppendEvent(event); err != nil {
			return err
		}
	}
	return s.Store.AppendEvent(ctx, event)
}

type fakeEngineZFS struct {
	datasets      map[string]bool
	properties    map[string]map[string]string
	snapshots     map[string]map[string]bool
	errors        map[string]error
	calls         []string
	onClone       func(ctx context.Context, snapshot, target string) error
	onSnapshot    func(ctx context.Context, dataset, snapshot string) error
	onRename      func(ctx context.Context, from, to string) error
	onDestroy     func(ctx context.Context, dataset string) error
	onUnmount     func(ctx context.Context, dataset string) error
	onSetProperty func(ctx context.Context, dataset, key, value string) error
	onGetProperty func(ctx context.Context, dataset, key string) (string, error)
	onDiff        func(ctx context.Context, snapshot, dataset string) ([]string, error)
}

func newFakeEngineZFS() *fakeEngineZFS {
	return &fakeEngineZFS{
		datasets:   make(map[string]bool),
		properties: make(map[string]map[string]string),
		snapshots:  make(map[string]map[string]bool),
		errors:     make(map[string]error),
	}
}

func (z *fakeEngineZFS) record(call string) {
	z.calls = append(z.calls, call)
}

func (z *fakeEngineZFS) fail(key string, err error) {
	z.errors[key] = err
}

func (z *fakeEngineZFS) setProperty(dataset, key, value string) {
	if z.properties[dataset] == nil {
		z.properties[dataset] = make(map[string]string)
	}
	z.properties[dataset][key] = value
}

func (z *fakeEngineZFS) addSnapshot(dataset, snapshot string) {
	if z.snapshots[dataset] == nil {
		z.snapshots[dataset] = make(map[string]bool)
	}
	z.snapshots[dataset][snapshot] = true
	z.datasets[dataset] = true
}

func (z *fakeEngineZFS) property(dataset, key string) string {
	return z.properties[dataset][key]
}

func (z *fakeEngineZFS) EnsureDataset(_ context.Context, name string) (bool, error) {
	z.record("ensure:" + name)
	if err := z.errors["ensure:"+name]; err != nil {
		return false, err
	}
	if z.datasets[name] {
		return false, nil
	}
	z.datasets[name] = true
	return true, nil
}

func (z *fakeEngineZFS) Exists(_ context.Context, name string) (bool, error) {
	z.record("exists:" + name)
	if err := z.errors["exists"]; err != nil {
		return false, err
	}
	return z.datasets[name], nil
}

func (z *fakeEngineZFS) List(context.Context) ([]string, error) {
	z.record("list")
	if err := z.errors["list"]; err != nil {
		return nil, err
	}
	names := make([]string, 0, len(z.datasets))
	for name := range z.datasets {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (z *fakeEngineZFS) Snapshot(ctx context.Context, dataset, snapshot string) error {
	z.record("snapshot:" + dataset + "@" + snapshot)
	if err := z.errors["snapshot"]; err != nil {
		return err
	}
	if z.onSnapshot != nil {
		if err := z.onSnapshot(ctx, dataset, snapshot); err != nil {
			return err
		}
	}
	z.addSnapshot(dataset, snapshot)
	return nil
}

func (z *fakeEngineZFS) SnapshotExists(_ context.Context, dataset, snapshot string) (bool, error) {
	z.record("snapshot-exists:" + dataset + "@" + snapshot)
	if err := z.errors["snapshot-exists"]; err != nil {
		return false, err
	}
	return z.snapshots[dataset][snapshot], nil
}

func (z *fakeEngineZFS) ListSnapshots(_ context.Context, dataset string) ([]string, error) {
	z.record("list-snapshots:" + dataset)
	if err := z.errors["list-snapshots"]; err != nil {
		return nil, err
	}
	names := make([]string, 0, len(z.snapshots[dataset]))
	for name := range z.snapshots[dataset] {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (z *fakeEngineZFS) Clone(ctx context.Context, snapshot, target string) error {
	z.record("clone:" + snapshot + ":" + target)
	if err := z.errors["clone"]; err != nil {
		return err
	}
	if z.onClone != nil {
		if err := z.onClone(ctx, snapshot, target); err != nil {
			return err
		}
	}
	z.datasets[target] = true
	return nil
}

func (z *fakeEngineZFS) Diff(ctx context.Context, snapshot, dataset string) ([]string, error) {
	z.record("diff:" + snapshot + ":" + dataset)
	if z.onDiff != nil {
		return z.onDiff(ctx, snapshot, dataset)
	}
	return nil, errors.New("dataset diff unavailable")
}

func (z *fakeEngineZFS) Mount(_ context.Context, dataset string) error {
	z.record("mount:" + dataset)
	if err := z.errors["mount:"+dataset]; err != nil {
		return err
	}
	z.setProperty(dataset, "mounted", "yes")
	return nil
}

func (z *fakeEngineZFS) Unmount(ctx context.Context, dataset string, force bool) error {
	z.record(fmt.Sprintf("unmount:%s:%t", dataset, force))
	if err := z.errors["unmount"]; err != nil {
		return err
	}
	if z.onUnmount != nil {
		if err := z.onUnmount(ctx, dataset); err != nil {
			return err
		}
	}
	z.setProperty(dataset, "mounted", "no")
	return nil
}

func (z *fakeEngineZFS) Destroy(ctx context.Context, dataset string, recursive bool) error {
	z.record(fmt.Sprintf("destroy:%s:%t", dataset, recursive))
	if err := z.errors["destroy"]; err != nil {
		return err
	}
	if z.onDestroy != nil {
		if err := z.onDestroy(ctx, dataset); err != nil {
			return err
		}
	}
	delete(z.datasets, dataset)
	delete(z.properties, dataset)
	delete(z.snapshots, dataset)
	return nil
}

func (z *fakeEngineZFS) Rename(ctx context.Context, from, to string) error {
	z.record("rename:" + from + ":" + to)
	if err := z.errors["rename"]; err != nil {
		return err
	}
	if z.onRename != nil {
		if err := z.onRename(ctx, from, to); err != nil {
			return err
		}
	}
	if z.datasets[from] {
		delete(z.datasets, from)
		z.datasets[to] = true
	}
	if properties, ok := z.properties[from]; ok {
		z.properties[to] = properties
		delete(z.properties, from)
	}
	if snapshots, ok := z.snapshots[from]; ok {
		z.snapshots[to] = snapshots
		delete(z.snapshots, from)
	}
	return nil
}

func (z *fakeEngineZFS) GetProperty(ctx context.Context, dataset, key string) (string, error) {
	z.record("get:" + dataset + ":" + key)
	if z.onGetProperty != nil {
		value, err := z.onGetProperty(ctx, dataset, key)
		if err != nil || value != "" {
			return value, err
		}
	}
	if err := z.errors["get:"+dataset+":"+key]; err != nil {
		return "", err
	}
	if err := z.errors["get:"+dataset]; err != nil {
		return "", err
	}
	return z.properties[dataset][key], nil
}

func (z *fakeEngineZFS) SetProperty(ctx context.Context, dataset, key, value string) error {
	z.record("set:" + dataset + ":" + key + "=" + value)
	if err := z.errors["set:"+dataset+":"+key]; err != nil {
		return err
	}
	if err := z.errors["set"]; err != nil {
		return err
	}
	if z.onSetProperty != nil {
		if err := z.onSetProperty(ctx, dataset, key, value); err != nil {
			return err
		}
	}
	z.setProperty(dataset, key, value)
	return nil
}

type fakeLayerPublisher struct {
	createErr         error
	snapshotErr       error
	publishErr        error
	publishNotRenamed bool
	destroyErr        error
	onCreate          func(ctx context.Context, parentSnapshot, workDataset string) error
	onSnapshot        func(ctx context.Context, dataset, snapshot string) error
	onPublish         func(ctx context.Context, workDataset, layerDataset, layerIdentity, parent, mode string) error
	onDestroy         func(ctx context.Context, dataset string) error
	createCalls       []string
	snapCalls         []string
	publishCalls      []string
	destroyCalls      []string
}

func (p *fakeLayerPublisher) CreateWorkingClone(ctx context.Context, parentSnapshot, workDataset string) error {
	p.createCalls = append(p.createCalls, parentSnapshot+" -> "+workDataset)
	if p.onCreate != nil {
		if err := p.onCreate(ctx, parentSnapshot, workDataset); err != nil {
			return err
		}
	}
	return p.createErr
}

func (p *fakeLayerPublisher) Snapshot(ctx context.Context, dataset, snapshot string) error {
	p.snapCalls = append(p.snapCalls, dataset+"@"+snapshot)
	if p.onSnapshot != nil {
		if err := p.onSnapshot(ctx, dataset, snapshot); err != nil {
			return err
		}
	}
	return p.snapshotErr
}

func (p *fakeLayerPublisher) Publish(ctx context.Context, workDataset, layerDataset, layerIdentity, parent, mode string) (bool, error) {
	p.publishCalls = append(p.publishCalls, strings.Join([]string{workDataset, layerDataset, layerIdentity, parent, mode}, "|"))
	renamed := !p.publishNotRenamed
	if p.onPublish != nil {
		if err := p.onPublish(ctx, workDataset, layerDataset, layerIdentity, parent, mode); err != nil {
			return renamed, err
		}
	}
	if p.publishErr != nil {
		return renamed, p.publishErr
	}
	return true, nil
}

func (p *fakeLayerPublisher) DestroyWorking(ctx context.Context, dataset string) error {
	p.destroyCalls = append(p.destroyCalls, dataset)
	if p.onDestroy != nil {
		if err := p.onDestroy(ctx, dataset); err != nil {
			return err
		}
	}
	return p.destroyErr
}

type fakeBuildJail struct {
	runResult    BuildJailResult
	runErr       error
	removeErr    error
	unmountErr   error
	specs        []BuildJailSpec
	runCalls     int
	removeCalls  int
	unmountCalls []string
	onRun        func(ctx context.Context, spec BuildJailSpec) (BuildJailResult, error)
	onRemove     func(ctx context.Context, name string) error
}

func (j *fakeBuildJail) Run(ctx context.Context, spec BuildJailSpec) (BuildJailResult, error) {
	j.runCalls++
	j.specs = append(j.specs, spec)
	if j.onRun != nil {
		return j.onRun(ctx, spec)
	}
	return j.runResult, j.runErr
}

func (j *fakeBuildJail) Remove(ctx context.Context, name string) error {
	j.removeCalls++
	if j.onRemove != nil {
		if err := j.onRemove(ctx, name); err != nil {
			return err
		}
	}
	return j.removeErr
}

func (j *fakeBuildJail) Unmount(_ context.Context, path string) error {
	j.unmountCalls = append(j.unmountCalls, path)
	return j.unmountErr
}

type fakeAddressLeaser struct {
	address    string
	acquireErr error
	releaseErr error
	acquired   []string
	released   []string
	onAcquire  func(ctx context.Context, id string) (string, error)
	onRelease  func(ctx context.Context, id, address string) error
}

func (l *fakeAddressLeaser) Acquire(ctx context.Context, id string) (string, error) {
	l.acquired = append(l.acquired, id)
	if l.onAcquire != nil {
		return l.onAcquire(ctx, id)
	}
	if l.acquireErr != nil {
		return "", l.acquireErr
	}
	return l.address, nil
}

func (l *fakeAddressLeaser) Release(ctx context.Context, id, address string) error {
	l.released = append(l.released, id+":"+address)
	if l.onRelease != nil {
		return l.onRelease(ctx, id, address)
	}
	return l.releaseErr
}

type fakeReconcileService struct {
	err   error
	calls int
}

func (r *fakeReconcileService) Reconcile(context.Context) ([]jail.Jail, error) {
	r.calls++
	return nil, r.err
}

func errBoom() error { return errors.New("boom") }

package command

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/spf13/viper"
)

type fakeVolumeHelper struct {
	createRecord jail.Volume
	createErr    error
	createCalls  int
	createOption volume.CreateOptions
	removeRecord jail.Volume
	removeErr    error
	removeRefs   []string
	pruneReport  volume.PruneReport
	pruneErr     error
	pruneRefs    []string
}

func (f *fakeVolumeHelper) Create(
	_ context.Context, options volume.CreateOptions,
) (jail.Volume, error) {
	f.createCalls++
	f.createOption = options
	return f.createRecord, f.createErr
}

func (f *fakeVolumeHelper) Remove(_ context.Context, ref string) (jail.Volume, error) {
	f.removeRefs = append(f.removeRefs, ref)
	return f.removeRecord, f.removeErr
}

func (f *fakeVolumeHelper) Prune(_ context.Context, refs []string) (volume.PruneReport, error) {
	f.pruneRefs = append([]string(nil), refs...)
	return f.pruneReport, f.pruneErr
}

type fakeVolumeStore struct {
	state.Store
	lockErr     error
	loadVolErr  error
	saveVolErr  error
	loadJailErr error
	appendErr   error
	volumes     state.VolumesFile
	jails       state.JailsFile
	events      []state.Event
	lockCalls   int
	saveCalls   int
}

func newFakeVolumeStore() *fakeVolumeStore {
	return &fakeVolumeStore{}
}

func (s *fakeVolumeStore) Lock(context.Context) (state.Unlock, error) {
	s.lockCalls++
	if s.lockErr != nil {
		return nil, s.lockErr
	}
	return func() error { return nil }, nil
}

func (s *fakeVolumeStore) LoadVolumes(context.Context) (state.VolumesFile, error) {
	if s.loadVolErr != nil {
		return state.VolumesFile{}, s.loadVolErr
	}
	file := s.volumes
	file.SchemaVersion = state.VolumesSchemaVersion
	file.Volumes = append([]jail.Volume(nil), s.volumes.Volumes...)
	return file, nil
}

func (s *fakeVolumeStore) SaveVolumes(_ context.Context, file state.VolumesFile) error {
	s.saveCalls++
	if s.saveVolErr != nil {
		return s.saveVolErr
	}
	file.SchemaVersion = state.VolumesSchemaVersion
	file.Volumes = append([]jail.Volume(nil), file.Volumes...)
	s.volumes = file
	return nil
}

func (s *fakeVolumeStore) LoadJails(context.Context) (state.JailsFile, error) {
	if s.loadJailErr != nil {
		return state.JailsFile{}, s.loadJailErr
	}
	file := s.jails
	file.SchemaVersion = state.JailsSchemaVersion
	file.Jails = append([]jail.Jail(nil), s.jails.Jails...)
	return file, nil
}

func (s *fakeVolumeStore) AppendEvent(_ context.Context, event state.Event) error {
	if s.appendErr != nil {
		return s.appendErr
	}
	s.events = append(s.events, event)
	return nil
}

func TestVolumeAdminFactoryHelperErrors(t *testing.T) {
	resetLifecycleHelperSeams(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	boom := errors.New("boom")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := volumeAdminFactory(); !errors.Is(err, boom) {
		t.Fatalf("helper client error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newLifecycleVolumeClient = func(*helper.Client, string) (*helper.ClientVolume, error) {
		return nil, boom
	}
	if _, err := volumeAdminFactory(); !errors.Is(err, boom) {
		t.Fatalf("volume client error = %v", err)
	}
	newLifecycleVolumeClient = helper.NewVolumeClient
	service, err := volumeAdminFactory()
	if err != nil || service == nil {
		t.Fatalf("volumeAdminFactory = %v, %v", service, err)
	}
}

func TestHelperVolumeAdminCreateAndRollback(t *testing.T) {
	ctx := context.Background()
	created := jail.Volume{
		ID: "a1b2c3d4e5", Name: "data", Driver: "local",
		Dataset: "tank/harry/volumes/data", Mountpoint: "/tank/harry/volumes/data",
	}
	store := newFakeVolumeStore()
	client := &fakeVolumeHelper{createRecord: created}
	admin := &helperVolumeAdmin{client: client, store: store, datasetRoot: "tank/harry"}
	record, err := admin.Create(ctx, volume.CreateOptions{Name: "data", Driver: "local"})
	if err != nil || record.Name != "data" || len(store.volumes.Volumes) != 1 ||
		len(store.events) != 1 || store.events[0].Action != "volume.create" ||
		store.events[0].Subject != created.ID {
		t.Fatalf("Create = %+v err=%v volumes=%+v events=%+v", record, err, store.volumes, store.events)
	}
	boom := errors.New("boom")
	client.createErr = boom
	if _, err := admin.Create(ctx, volume.CreateOptions{}); !errors.Is(err, boom) {
		t.Fatalf("helper create error = %v", err)
	}
	client.createErr = nil

	// Duplicate name in local state rolls back the helper volume.
	store.volumes.Volumes = []jail.Volume{created}
	client.createRecord = created
	client.removeRefs = nil
	if _, err := admin.Create(ctx, volume.CreateOptions{Name: "data"}); !errors.Is(err, volume.ErrAlreadyExists) ||
		len(client.removeRefs) != 1 || client.removeRefs[0] != created.ID {
		t.Fatalf("duplicate create error=%v removed=%v", err, client.removeRefs)
	}
	// Duplicate ID in local state also rolls back.
	store.volumes.Volumes = []jail.Volume{{ID: created.ID, Name: "other"}}
	client.createRecord = created
	client.removeRefs = nil
	if _, err := admin.Create(ctx, volume.CreateOptions{}); !errors.Is(err, volume.ErrAlreadyExists) ||
		len(client.removeRefs) != 1 {
		t.Fatalf("duplicate id error=%v removed=%v", err, client.removeRefs)
	}
	// Duplicate name with a different ID also rolls back.
	store.volumes.Volumes = []jail.Volume{{ID: "ffffffffff", Name: created.Name}}
	client.createRecord = created
	client.removeRefs = nil
	if _, err := admin.Create(ctx, volume.CreateOptions{}); !errors.Is(err, volume.ErrAlreadyExists) ||
		len(client.removeRefs) != 1 || !strings.Contains(err.Error(), "data") {
		t.Fatalf("duplicate name error=%v removed=%v", err, client.removeRefs)
	}

	for _, testCase := range []struct {
		name    string
		arrange func(*fakeVolumeStore)
	}{
		{"lock", func(s *fakeVolumeStore) { s.lockErr = boom }},
		{"load volumes", func(s *fakeVolumeStore) { s.loadVolErr = boom }},
		{"save volumes", func(s *fakeVolumeStore) { s.saveVolErr = boom }},
		{"append event", func(s *fakeVolumeStore) { s.appendErr = boom }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			s := newFakeVolumeStore()
			arrangeErr := &fakeVolumeHelper{createRecord: created}
			testCase.arrange(s)
			admin := &helperVolumeAdmin{client: arrangeErr, store: s}
			if _, err := admin.Create(ctx, volume.CreateOptions{}); !errors.Is(err, boom) {
				t.Fatalf("Create error = %v", err)
			}
			if len(arrangeErr.removeRefs) != 1 || arrangeErr.removeRefs[0] != created.ID {
				t.Fatalf("rollback removes = %v", arrangeErr.removeRefs)
			}
			if testCase.name == "append event" && len(s.volumes.Volumes) != 0 {
				t.Fatalf("append failure did not restore local volumes: %+v", s.volumes)
			}
		})
	}
}

func TestHelperVolumeAdminRemoveAllAndErrors(t *testing.T) {
	ctx := context.Background()
	alpha := jail.Volume{ID: "aaaaaaaaa1", Name: "alpha"}
	beta := jail.Volume{ID: "bbbbbbbbb2", Name: "beta"}
	store := newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{alpha, beta}
	store.jails.Jails = []jail.Jail{
		{ID: "c1c2c3c4c5", Name: "one", Mounts: []jail.Mount{{VolumeName: "alpha"}}},
		{ID: "d1d2d3d4d5", Name: "two", Mounts: []jail.Mount{{VolumeName: "alpha"}}},
	}
	client := &fakeVolumeHelper{}
	admin := &helperVolumeAdmin{client: client, store: store}
	removed, err := admin.RemoveAll(ctx, []string{"beta"})
	if err != nil || len(removed) != 1 || removed[0].Name != "beta" ||
		len(client.removeRefs) != 1 || client.removeRefs[0] != beta.ID ||
		len(store.volumes.Volumes) != 1 || len(store.events) != 1 ||
		store.events[0].Action != "volume.rm" || store.events[0].Subject != beta.ID {
		t.Fatalf("RemoveAll = %+v err=%v client=%v volumes=%+v events=%+v",
			removed, err, client.removeRefs, store.volumes, store.events)
	}

	boom := errors.New("boom")
	client.removeErr = boom
	removed, err = admin.RemoveAll(ctx, []string{"alpha", "missing"})
	if !errors.Is(err, volume.ErrInUse) || !errors.Is(err, volume.ErrNotFound) || len(removed) != 0 {
		t.Fatalf("RemoveAll in-use/missing = %+v, %v", removed, err)
	}
	if !strings.Contains(err.Error(), "alpha is referenced by") {
		t.Fatalf("in-use error = %v", err)
	}
	client.removeErr = nil
	store.volumes.Volumes = append(store.volumes.Volumes, beta)
	client.removeErr = boom
	removed, err = admin.RemoveAll(ctx, []string{"beta"})
	if !errors.Is(err, boom) || len(removed) != 0 || len(store.volumes.Volumes) != 2 {
		t.Fatalf("helper remove failure = %+v, %v", removed, err)
	}
	client.removeErr = nil

	// Ambiguous local reference.
	ambiguous := jail.Volume{ID: "dddddddddd", Name: "other"}
	store.volumes.Volumes = []jail.Volume{{ID: "dddddddddd", Name: "first"}, ambiguous}
	store.jails.Jails = nil
	if _, err := admin.RemoveAll(ctx, []string{"dddddddddd"}); !errors.Is(err, volume.ErrAmbiguous) {
		t.Fatalf("ambiguous error = %v", err)
	}
	store.loadVolErr = boom
	if _, err := admin.RemoveAll(ctx, []string{"beta"}); !errors.Is(err, boom) {
		t.Fatalf("load error = %v", err)
	}
	store.loadVolErr = nil
	store.loadJailErr = boom
	if _, err := admin.RemoveAll(ctx, []string{"beta"}); !errors.Is(err, boom) {
		t.Fatalf("jails load error = %v", err)
	}
	store.loadJailErr = nil
	store.volumes.Volumes = []jail.Volume{beta}
	store.jails.Jails = nil
	store.saveVolErr = boom
	if _, err := admin.RemoveAll(ctx, []string{beta.Name}); !errors.Is(err, boom) {
		t.Fatalf("record removal error = %v", err)
	}
}

func TestHelperVolumeAdminPrunePaths(t *testing.T) {
	ctx := context.Background()
	anonA := jail.Volume{ID: "aaaaaaaaa1", Name: "volume-a", Anonymous: true}
	anonB := jail.Volume{ID: "bbbbbbbbb2", Name: "volume-b", Anonymous: true}
	store := newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{anonB, anonA}
	client := &fakeVolumeHelper{}
	admin := &helperVolumeAdmin{client: client, store: store, datasetRoot: "tank/harry"}

	if candidates, err := admin.PlanPrune(ctx, volume.PruneOptions{}); err != nil || len(candidates) != 2 {
		t.Fatalf("PlanPrune = %+v, %v", candidates, err)
	}
	if _, err := admin.Prune(ctx, volume.PruneOptions{}); !errors.Is(err, volume.ErrPruneConfirmationRequired) {
		t.Fatalf("confirmation requirement = %v", err)
	}
	if _, err := admin.Prune(ctx, volume.PruneOptions{
		Force: true, Filter: "bad",
	}); !errors.Is(err, volume.ErrInvalidOptions) {
		t.Fatalf("invalid filter = %v", err)
	}
	empty := &helperVolumeAdmin{client: client, store: newFakeVolumeStore()}
	if report, err := empty.Prune(ctx, volume.PruneOptions{Force: true}); err != nil || len(report.Removed) != 0 {
		t.Fatalf("empty prune = %+v, %v", report, err)
	}

	confirmErr := errors.New("confirm")
	options := volume.PruneOptions{
		Interactive: true, Confirm: func(context.Context, []jail.Volume) (bool, error) { return false, confirmErr },
	}
	if _, err := admin.Prune(ctx, options); !errors.Is(err, confirmErr) {
		t.Fatalf("confirm error = %v", err)
	}
	options.Confirm = func(context.Context, []jail.Volume) (bool, error) { return false, nil }
	if report, err := admin.Prune(ctx, options); err != nil || len(report.Removed) != 0 || len(client.pruneRefs) != 0 {
		t.Fatalf("declined prune = %+v, %v refs=%v", report, err, client.pruneRefs)
	}

	boom := errors.New("prune")
	options.Confirm = func(context.Context, []jail.Volume) (bool, error) { return true, nil }
	client.pruneReport = volume.PruneReport{
		Removed: []jail.Volume{{ID: anonA.ID}, {ID: "ffffffffff"}},
		Failed:  []string{anonB.ID, "unknown"},
	}
	client.pruneErr = boom
	report, err := admin.Prune(ctx, options)
	if !errors.Is(err, boom) || len(client.pruneRefs) != 2 ||
		client.pruneRefs[0] != anonA.ID || client.pruneRefs[1] != anonB.ID ||
		len(report.Removed) != 2 || report.Removed[0].ID != anonA.ID ||
		report.Removed[1].ID != "ffffffffff" ||
		len(report.Failed) != 2 || report.Failed[0] != "volume-b" || report.Failed[1] != "unknown" {
		t.Fatalf("Prune = %+v err=%v refs=%v", report, err, client.pruneRefs)
	}
	remaining := map[string]bool{}
	for _, record := range store.volumes.Volumes {
		remaining[record.ID] = true
	}
	if remaining[anonA.ID] || !remaining[anonB.ID] {
		t.Fatalf("local volumes after prune = %+v", store.volumes.Volumes)
	}

	// Empty helper report still succeeds without local mutations.
	store.volumes.Volumes = []jail.Volume{anonA}
	client.pruneReport = volume.PruneReport{}
	client.pruneErr = nil
	if report, err := admin.Prune(ctx, volume.PruneOptions{Force: true}); err != nil ||
		len(report.Removed) != 0 || len(store.volumes.Volumes) != 1 {
		t.Fatalf("empty client prune = %+v, %v volumes=%+v", report, err, store.volumes)
	}

	// Local removal failure is joined with the helper result.
	store.volumes.Volumes = []jail.Volume{anonA}
	client.pruneReport = volume.PruneReport{Removed: []jail.Volume{{ID: anonA.ID}}}
	store.appendErr = boom
	if report, err := admin.Prune(ctx, volume.PruneOptions{Force: true}); !errors.Is(err, boom) ||
		len(report.Removed) != 1 {
		t.Fatalf("record failure prune = %+v, %v", report, err)
	}
}

func TestHelperVolumeAdminCleanupJail(t *testing.T) {
	ctx := context.Background()
	anon := jail.Volume{ID: "aaaaaaaaa1", Name: "volume-a", Anonymous: true}
	anonB := jail.Volume{ID: "ccccccccc3", Name: "volume-b", Anonymous: true}
	named := jail.Volume{ID: "bbbbbbbbb2", Name: "data"}
	store := newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{anon, named, anonB}
	store.jails.Jails = []jail.Jail{
		{ID: "other", Name: "db", Mounts: []jail.Mount{{VolumeName: "other-volume"}}},
	}
	client := &fakeVolumeHelper{pruneReport: volume.PruneReport{
		Removed: []jail.Volume{{ID: anon.ID}, {ID: anonB.ID}},
	}}
	admin := &helperVolumeAdmin{client: client, store: store}
	if err := admin.CleanupJail(ctx, jail.Jail{}); err != nil {
		t.Fatalf("no mounts cleanup = %v", err)
	}
	if err := admin.CleanupJail(ctx, jail.Jail{Mounts: []jail.Mount{
		{VolumeName: "data"}, {VolumeName: "volume-a"}, {VolumeName: "volume-b"},
	}}); err != nil {
		t.Fatalf("cleanup = %v", err)
	}
	if len(client.pruneRefs) != 2 || client.pruneRefs[0] != anon.ID || client.pruneRefs[1] != anonB.ID ||
		len(store.volumes.Volumes) != 1 || store.volumes.Volumes[0].Name != "data" ||
		len(store.events) != 2 || store.events[0].Action != "volume.rm" {
		t.Fatalf("cleanup refs=%v volumes=%+v events=%+v",
			client.pruneRefs, store.volumes, store.events)
	}
	// Referenced anonymous and named volumes are retained.
	store.volumes.Volumes = []jail.Volume{anon, named}
	store.jails.Jails = []jail.Jail{{ID: "ref", Mounts: []jail.Mount{{VolumeName: "volume-a"}}}}
	client.pruneRefs = nil
	if err := admin.CleanupJail(ctx, jail.Jail{Mounts: []jail.Mount{{VolumeName: "volume-a"}}}); err != nil ||
		len(client.pruneRefs) != 0 {
		t.Fatalf("referenced cleanup = %v refs=%v", err, client.pruneRefs)
	}
	store.jails.Jails = nil
	store.volumes.Volumes = []jail.Volume{anon}
	client.pruneRefs = nil
	boom := errors.New("boom")
	client.pruneErr = boom
	if err := admin.CleanupJail(ctx, jail.Jail{Mounts: []jail.Mount{{VolumeName: "volume-a"}}}); !errors.Is(err, boom) {
		t.Fatalf("cleanup helper error = %v", err)
	}
	store.loadVolErr = boom
	if err := admin.CleanupJail(ctx, jail.Jail{Mounts: []jail.Mount{{VolumeName: "volume-a"}}}); !errors.Is(err, boom) {
		t.Fatalf("cleanup load error = %v", err)
	}
}

func TestHelperVolumeAdminRecordRemovalErrors(t *testing.T) {
	ctx := context.Background()
	record := jail.Volume{ID: "aaaaaaaaa1", Name: "data"}
	boom := errors.New("boom")
	if err := (&helperVolumeAdmin{store: newFakeVolumeStore()}).recordRemoval(ctx, nil, "volume.rm"); err != nil {
		t.Fatalf("empty recordRemoval = %v", err)
	}
	for _, testCase := range []struct {
		name    string
		arrange func(*fakeVolumeStore)
	}{
		{"lock", func(s *fakeVolumeStore) { s.lockErr = boom }},
		{"load", func(s *fakeVolumeStore) { s.loadVolErr = boom }},
		{"save", func(s *fakeVolumeStore) { s.saveVolErr = boom }},
		{"event", func(s *fakeVolumeStore) { s.appendErr = boom }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store := newFakeVolumeStore()
			store.volumes.Volumes = []jail.Volume{record}
			testCase.arrange(store)
			admin := &helperVolumeAdmin{store: store}
			if err := admin.recordRemoval(ctx, []jail.Volume{record}, "volume.rm"); !errors.Is(err, boom) {
				t.Fatalf("recordRemoval error = %v", err)
			}
		})
	}
}

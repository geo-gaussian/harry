package volume

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type pruneZFS struct {
	zfs.Manager
	destroyed []string
	fail      map[string]error
}

func (f *pruneZFS) Destroy(_ context.Context, dataset string, recursive bool) error {
	if !recursive {
		return errors.New("prune destroy was not recursive")
	}
	f.destroyed = append(f.destroyed, dataset)
	return f.fail[dataset]
}
func pruneTestVolume(id, name string, anonymous bool) jail.Volume {
	record := existingVolume(id, name)
	record.Anonymous = anonymous
	return record
}
func volumeNames(records []jail.Volume) string {
	names := make([]string, 0, len(records))
	for _, record := range records {
		names = append(names, record.Name)
	}
	return strings.Join(names, ",")
}
func pruneCheck(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
func TestParseAndMatchPruneFilters(t *testing.T) {
	for _, testCase := range []struct {
		input string
		want  pruneFilter
	}{
		{"", pruneFilter{}}, {"dangling=true", pruneFilter{dangling: "true"}}, {"name=data", pruneFilter{name: "data"}},
		{"driver=local", pruneFilter{driver: "local"}},
		{"label=env=dev", pruneFilter{hasLabel: true, labelKey: "env", labelValue: "dev",
			hasLabelValue: true}},
	} {
		got, err := parsePruneFilter(testCase.input)
		pruneCheck(t, err == nil && got == testCase.want, "parsePruneFilter(%q) = %+v, %v", testCase.input, got, err)
	}
	for _, input := range []string{
		" dangling=true", "dangling", "dangling=yes", "name=-bad", "label==dev", "skip=true",
	} {
		_, err := parsePruneFilter(input)
		pruneCheck(t, errors.Is(err, ErrInvalidOptions), "parsePruneFilter(%q) error = %v", input, err)
	}
	record := pruneTestVolume("a1b2c3d4e5", "data", true)
	record.Driver, record.Labels = "zfs", map[string]string{"env": "dev"}
	record.CreatedAt = volumeTestTime
	now := volumeTestTime.Add(2 * time.Hour)
	untilFilter, err := parsePruneFilterAt("until=1h", now)
	pruneCheck(t, err == nil && untilFilter.hasUntil && untilFilter.until.Equal(volumeTestTime.Add(time.Hour)),
		"until filter = %+v, %v", untilFilter, err)
	for _, value := range []string{"2026-12-24T10:00:00Z", "2026-12-24T10:00:00.5Z", "2026-12-24"} {
		if _, err := parsePruneFilterAt("until="+value, now); err != nil {
			t.Errorf("parsePruneFilterAt(until=%s) error: %v", value, err)
		}
	}
	for _, input := range []string{"until=bad", "until=0s", "until=-1h"} {
		_, err := parsePruneFilterAt(input, now)
		pruneCheck(t, errors.Is(err, ErrInvalidOptions), "parsePruneFilterAt(%q) error = %v", input, err)
	}
	for _, testCase := range []struct {
		filter pruneFilter
		inUse  bool
		want   bool
	}{
		{pruneFilter{}, false, true}, {pruneFilter{dangling: "true"}, true, false},
		{pruneFilter{name: "other"}, false, false},
		{pruneFilter{hasUntil: true, until: now.Add(-3 * time.Hour)}, false, false},
		{pruneFilter{hasUntil: true, until: now}, false, true},
		{pruneFilter{hasLabel: true, labelKey: "env", labelValue: "dev", hasLabelValue: true}, false, true},
	} {
		got := testCase.filter.matches(record, testCase.inUse)
		pruneCheck(t, got == testCase.want, "matches(%+v, %v) = %v, want %v",
			testCase.filter, testCase.inUse, got, testCase.want)
	}
}

func TestPlanPruneFiltersAndErrors(t *testing.T) {
	store := newFakeVolumeStore()
	alpha := pruneTestVolume("a1b2c3d4e5", "alpha", true)
	beta := pruneTestVolume("b1b2c3d4e5", "beta", false)
	alpha.CreatedAt = volumeTestTime.Add(-2 * time.Hour)
	beta.CreatedAt = volumeTestTime.Add(-2 * time.Hour)
	store.volumes.Volumes = []jail.Volume{beta, alpha}
	service := newVolumeTestService(store, &pruneZFS{})
	selected, err := service.PlanPrune(context.Background(), PruneOptions{Filter: "until=1h"})
	pruneCheck(t, err == nil && volumeNames(selected) == "alpha",
		"PlanPrune = %q, %v", volumeNames(selected), err)
	selected, err = service.PlanPrune(context.Background(), PruneOptions{All: true, Filter: "name=beta"})
	pruneCheck(t, err == nil && volumeNames(selected) == "beta",
		"PlanPrune named = %q, %v", volumeNames(selected), err)

	if _, err := service.PlanPrune(context.Background(), PruneOptions{Filter: "bad"}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("PlanPrune invalid filter error = %v", err)
	}
	boom := errors.New("boom")
	for _, testCase := range []struct {
		name  string
		setup func(*fakeVolumeStore)
	}{
		{"lock", func(s *fakeVolumeStore) { s.lockErr = boom }},
		{"volumes", func(s *fakeVolumeStore) { s.loadVolumesErr = boom }},
		{"jails", func(s *fakeVolumeStore) { s.loadJailsErr = boom }},
	} {
		store := newFakeVolumeStore()
		testCase.setup(store)
		_, err := newVolumeTestService(store, &pruneZFS{}).PlanPrune(context.Background(), PruneOptions{})
		pruneCheck(t, errors.Is(err, boom), "%s PlanPrune error = %v", testCase.name, err)
	}
}
func TestPruneValidationConfirmationAndErrors(t *testing.T) {
	boom := errors.New("boom")
	store := newFakeVolumeStore()
	service := newVolumeTestService(store, &pruneZFS{})
	_, err := service.Prune(context.Background(), PruneOptions{Force: true, Filter: "skip=true"})
	pruneCheck(t, errors.Is(err, ErrInvalidOptions), "invalid filter error = %v", err)
	_, err = service.Prune(context.Background(), PruneOptions{})
	pruneCheck(t, errors.Is(err, ErrPruneConfirmationRequired), "non-interactive error = %v", err)
	pruneCheck(t, store.lockCalls == 0, "failed validation locked state %d times", store.lockCalls)
	for _, testCase := range []struct {
		name  string
		setup func(*fakeVolumeStore)
	}{
		{"lock", func(s *fakeVolumeStore) { s.lockErr = boom }},
		{"volumes", func(s *fakeVolumeStore) { s.loadVolumesErr = boom }},
	} {
		store := newFakeVolumeStore()
		testCase.setup(store)
		_, err := newVolumeTestService(store, &pruneZFS{}).Prune(context.Background(), PruneOptions{Force: true})
		pruneCheck(t, errors.Is(err, boom), "%s prune error = %v", testCase.name, err)
	}
	store = newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{pruneTestVolume("a1b2c3d4e5", "named", false)}
	report, err := newVolumeTestService(store, &pruneZFS{}).Prune(context.Background(), PruneOptions{Force: true})
	pruneCheck(t, err == nil && len(report.Removed) == 0 && len(report.Failed) == 0 && store.saveCalls == 0,
		"no-candidate report=%+v err=%v saveCalls=%d", report, err, store.saveCalls)
	for _, testCase := range []struct {
		name    string
		confirm func(context.Context, []jail.Volume) (bool, error)
		wantErr error
	}{
		{"error", func(context.Context, []jail.Volume) (bool, error) { return false, boom }, boom},
		{"declined", func(context.Context, []jail.Volume) (bool, error) { return false, nil }, nil},
	} {
		store := newFakeVolumeStore()
		store.volumes.Volumes = []jail.Volume{pruneTestVolume("a1b2c3d4e5", "alpha", true)}
		report, err := newVolumeTestService(store, &pruneZFS{}).Prune(context.Background(), PruneOptions{
			Interactive: true, Confirm: testCase.confirm,
		})
		pruneCheck(t, (testCase.wantErr != nil && errors.Is(err, testCase.wantErr)) ||
			(testCase.wantErr == nil && err == nil), "%s confirm error = %v", testCase.name, err)
		pruneCheck(t, len(report.Removed) == 0 && store.saveCalls == 0 && len(store.events) == 0,
			"%s confirm mutated state: report=%+v saveCalls=%d", testCase.name, report, store.saveCalls)
	}
}
func TestPruneSelectsUnusedAndProtectsReferences(t *testing.T) {
	records := []jail.Volume{
		pruneTestVolume("d1b2c3d4e5", "delta", false), pruneTestVolume("b1b2c3d4e5", "beta", true),
		pruneTestVolume("c1b2c3d4e5", "gamma", false), pruneTestVolume("a1b2c3d4e5", "alpha", true),
	}
	records[3].Labels = map[string]string{"env": "prod"}
	jails := []jail.Jail{
		{ID: "bbbbbbbbbb", Name: "web", Mounts: []jail.Mount{{VolumeName: "beta"}}},
		{ID: "cccccccccc", Name: "db", Mounts: []jail.Mount{{VolumeName: "delta"}}},
	}
	for _, testCase := range []struct {
		all                            bool
		filter, wantRemoved, wantSaved string
	}{
		{false, "", "alpha", "delta,beta,gamma"}, {true, "", "alpha,gamma", "delta,beta"},
		{true, "label=env=prod", "alpha", "delta,beta,gamma"},
	} {
		store := newFakeVolumeStore()
		store.volumes.Volumes = append([]jail.Volume(nil), records...)
		store.jails.Jails = append([]jail.Jail(nil), jails...)
		datasets := &pruneZFS{}
		report, err := newVolumeTestService(store, datasets).Prune(context.Background(), PruneOptions{
			All: testCase.all, Filter: testCase.filter, Force: true,
		})
		pruneCheck(t, err == nil && volumeNames(report.Removed) == testCase.wantRemoved && len(report.Failed) == 0,
			"prune(%v,%q) report=%+v err=%v", testCase.all, testCase.filter, report, err)
		pruneCheck(t, volumeNames(store.saved.Volumes) == testCase.wantSaved &&
			len(datasets.destroyed) == len(report.Removed) && len(store.events) == len(report.Removed),
			"prune(%v,%q) saved=%s destroyed=%v events=%+v",
			testCase.all, testCase.filter, volumeNames(store.saved.Volumes), datasets.destroyed, store.events)
		for _, event := range store.events {
			pruneCheck(t, event.Action == "volume.prune" && event.Outcome == "success" && event.Detail["name"] != "",
				"prune event = %+v", event)
		}
	}
	store := newFakeVolumeStore()
	alpha := pruneTestVolume("a1b2c3d4e5", "alpha", true)
	alpha.Labels = map[string]string{"env": "prod"}
	beta := pruneTestVolume("b1b2c3d4e5", "beta", true)
	boom := errors.New("destroy alpha")
	store.volumes.Volumes = []jail.Volume{beta, alpha}
	report, err := newVolumeTestService(store, &pruneZFS{fail: map[string]error{alpha.Dataset: boom}}).
		Prune(context.Background(), PruneOptions{All: true, Filter: "label=env=prod", Force: true})
	pruneCheck(t, errors.Is(err, boom) && len(report.Removed) == 0 && strings.Join(report.Failed, ",") == "alpha" &&
		len(store.volumes.Volumes) == 2 && store.saveCalls == 0,
		"filtered failure report=%+v err=%v saveCalls=%d", report, err, store.saveCalls)
	store = newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{beta, alpha}
	report, err = newVolumeTestService(store, &pruneZFS{fail: map[string]error{alpha.Dataset: boom}}).
		Prune(context.Background(), PruneOptions{All: true, Force: true})
	pruneCheck(t, errors.Is(err, boom) && volumeNames(report.Removed) == "beta" &&
		strings.Join(report.Failed, ",") == "alpha" && volumeNames(store.saved.Volumes) == "alpha" &&
		len(store.events) == 1 && store.events[0].Subject == beta.ID && store.events[0].Action == "volume.prune",
		"partial failure report=%+v err=%v saved=%s events=%+v",
		report, err, volumeNames(store.saved.Volumes), store.events)
}
func TestCleanupMountsAndCleanupJail(t *testing.T) {
	store := newFakeVolumeStore()
	alpha := pruneTestVolume("a1b2c3d4e5", "alpha", true)
	beta := pruneTestVolume("b1b2c3d4e5", "beta", true)
	gamma := pruneTestVolume("c1b2c3d4e5", "gamma", false)
	delta := pruneTestVolume("d1b2c3d4e5", "delta", true)
	store.volumes.Volumes = []jail.Volume{delta, gamma, beta, alpha}
	datasets := &pruneZFS{}
	service := newVolumeTestService(store, datasets)
	report, err := service.CleanupMounts(context.Background(), []jail.Mount{
		{Type: jail.MountTypeVolume, VolumeName: "alpha"}, {Type: jail.MountTypeVolume, VolumeName: "beta"},
		{Type: jail.MountTypeVolume, VolumeName: "beta"}, {Type: jail.MountTypeVolume, VolumeName: "gamma"},
		{Type: jail.MountTypeBind, Source: "/host"}, {Type: jail.MountTypeVolume, VolumeName: "missing"},
	})
	pruneCheck(t, err == nil && volumeNames(report.Removed) == "alpha,beta" && len(report.Failed) == 0 &&
		volumeNames(store.saved.Volumes) == "delta,gamma" &&
		len(datasets.destroyed) == 2 && len(store.events) == 2 &&
		store.events[0].Action == "volume.rm" && store.events[0].Subject == alpha.ID &&
		store.events[0].Detail["name"] == "alpha",
		"cleanup report=%+v err=%v saved=%s destroyed=%v events=%+v",
		report, err, volumeNames(store.saved.Volumes), datasets.destroyed, store.events)
	store = newFakeVolumeStore()
	service = newVolumeTestService(store, &pruneZFS{})
	report, err = service.CleanupMounts(context.Background(), nil)
	pruneCheck(t, err == nil && len(report.Removed) == 0 && store.lockCalls == 0,
		"empty cleanup report=%+v err=%v lockCalls=%d", report, err, store.lockCalls)
	store.volumes.Volumes = []jail.Volume{gamma}
	service = newVolumeTestService(store, &pruneZFS{})
	report, err = service.CleanupMounts(context.Background(), []jail.Mount{{VolumeName: "gamma"}})
	pruneCheck(t, err == nil && len(report.Removed) == 0 && store.saveCalls == 0,
		"named cleanup report=%+v err=%v saveCalls=%d", report, err, store.saveCalls)
	store.volumes.Volumes = []jail.Volume{pruneTestVolume("a1b2c3d4e5", "alpha", true)}
	service = newVolumeTestService(store, &pruneZFS{})
	err = service.CleanupJail(context.Background(), jail.Jail{Mounts: []jail.Mount{{VolumeName: "alpha"}}})
	pruneCheck(t, err == nil && len(store.saved.Volumes) == 0, "CleanupJail err=%v remaining=%s",
		err, volumeNames(store.saved.Volumes))
	for _, testCase := range []struct {
		name  string
		setup func(*fakeVolumeStore)
	}{
		{"lock", func(s *fakeVolumeStore) { s.lockErr = errors.New("boom") }},
		{"volumes", func(s *fakeVolumeStore) { s.loadVolumesErr = errors.New("boom") }},
		{"jails", func(s *fakeVolumeStore) { s.loadJailsErr = errors.New("boom") }},
	} {
		store := newFakeVolumeStore()
		testCase.setup(store)
		_, err := newVolumeTestService(store, &pruneZFS{}).CleanupMounts(context.Background(),
			[]jail.Mount{{VolumeName: "alpha"}})
		pruneCheck(t, err != nil, "%s cleanup returned no error", testCase.name)
	}
}

package lifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type devfsJailStub struct {
	jail.Manager
	calls  int
	path   string
	failAt int
}

func (s *devfsJailStub) Unmount(_ context.Context, path string) error {
	s.calls++
	s.path = path
	if s.failAt > 0 && s.calls >= s.failAt {
		return errors.New("not mounted")
	}
	return nil
}

func TestUnmountDevfsClearsStackedMountsAndIgnoresInvalidTargets(t *testing.T) {
	cases := []struct {
		name       string
		jails      jail.Manager
		mountpoint string
		wantCalls  int
	}{
		{name: "nil manager", jails: nil, mountpoint: "/jails/demo", wantCalls: 0},
		{name: "unusable mountpoint", jails: &devfsJailStub{}, mountpoint: "legacy", wantCalls: 0},
		{name: "immediate error", jails: &devfsJailStub{failAt: 1}, mountpoint: "/jails/demo", wantCalls: 1},
		{name: "stacked mounts", jails: &devfsJailStub{failAt: 3}, mountpoint: "/jails/demo", wantCalls: 3},
		{name: "bounded cleanup", jails: &devfsJailStub{}, mountpoint: "/jails/demo", wantCalls: maxDevfsUnmounts},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			unmountDevfs(context.Background(), testCase.jails, testCase.mountpoint)
			if testCase.jails == nil {
				return
			}
			stub := testCase.jails.(*devfsJailStub)
			if stub.calls != testCase.wantCalls {
				t.Fatalf("unmount calls = %d, want %d", stub.calls, testCase.wantCalls)
			}
			if testCase.wantCalls > 0 && stub.path != filepath.Join(testCase.mountpoint, "dev") {
				t.Errorf("unmount path = %q", stub.path)
			}
		})
	}
}

func TestUnmountDatasetDevfsResolvesMountpointAndSkipsInvalidInputs(t *testing.T) {
	boom := errors.New("zfs get")
	cases := []struct {
		name        string
		jails       jail.Manager
		datasets    zfs.Manager
		dataset     string
		wantCalls   int
		wantMounted bool
	}{
		{name: "nil jails", jails: nil, datasets: &fakeRunZFS{mountpoint: "/jails/demo"}, dataset: "zroot/jails/demo"},
		{name: "nil datasets", jails: &devfsJailStub{}, datasets: nil, dataset: "zroot/jails/demo"},
		{name: "empty dataset", jails: &devfsJailStub{}, datasets: &fakeRunZFS{mountpoint: "/jails/demo"}},
		{
			name: "property error", jails: &devfsJailStub{},
			datasets: &fakeRunZFS{getErrAt: "mountpoint", getErr: boom},
			dataset:  "zroot/jails/demo",
		},
		{
			name: "unusable mountpoint", jails: &devfsJailStub{},
			datasets: &fakeRunZFS{mountpoint: "none"}, dataset: "zroot/jails/demo",
		},
		{
			name: "mounted dataset", jails: &devfsJailStub{failAt: 1},
			datasets: &fakeRunZFS{mountpoint: "/jails/demo"},
			dataset:  "zroot/jails/demo", wantCalls: 1, wantMounted: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			unmountDatasetDevfs(context.Background(), testCase.jails, testCase.datasets, testCase.dataset)
			if testCase.jails == nil {
				return
			}
			stub := testCase.jails.(*devfsJailStub)
			if stub.calls != testCase.wantCalls {
				t.Fatalf("unmount calls = %d, want %d", stub.calls, testCase.wantCalls)
			}
			if testCase.wantMounted && stub.path != "/jails/demo/dev" {
				t.Errorf("unmount path = %q", stub.path)
			}
		})
	}
}

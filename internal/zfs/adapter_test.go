package zfs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func fakeResponse(stderr string) runner.Response {
	return runner.Response{ExitCode: 1, Stderr: []byte(stderr)}
}

func TestNewReturnsTheAdapter(t *testing.T) {
	var adapter Manager = New(runner.NewFake())
	if adapter == nil {
		t.Fatal("New returned nil")
	}
}

func TestEnsureDatasetCreatesAMissingDataset(t *testing.T) {
	fake := runner.NewFake(
		fakeResponse("cannot open 'zroot/azkaban': dataset does not exist\n"),
		runner.Response{},
	)

	created, err := New(fake).EnsureDataset(context.Background(), "zroot/azkaban")
	if err != nil {
		t.Fatalf("EnsureDataset error: %v", err)
	}
	if !created {
		t.Error("EnsureDataset reported created = false")
	}

	calls := fake.Calls()
	if len(calls) != 2 {
		t.Fatalf("recorded %d calls, want 2", len(calls))
	}
	if strings.Join(calls[1].Args, " ") != "create -p zroot/azkaban" {
		t.Errorf("create args = %v", calls[1].Args)
	}
}

func TestEnsureDatasetLeavesAnExistingDatasetAlone(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: []byte("zroot/azkaban\n")})

	created, err := New(fake).EnsureDataset(context.Background(), "zroot/azkaban")
	if err != nil {
		t.Fatalf("EnsureDataset error: %v", err)
	}
	if created {
		t.Error("EnsureDataset reported created = true")
	}
	if len(fake.Calls()) != 1 {
		t.Errorf("recorded %d calls, want only the existence check", len(fake.Calls()))
	}
}

func TestEnsureDatasetToleratesAConcurrentCreator(t *testing.T) {
	fake := runner.NewFake(
		fakeResponse("cannot open 'zroot/azkaban': dataset does not exist\n"),
		fakeResponse("cannot create 'zroot/azkaban': dataset already exists\n"),
	)

	created, err := New(fake).EnsureDataset(context.Background(), "zroot/azkaban")
	if err != nil {
		t.Fatalf("EnsureDataset error: %v", err)
	}
	if created {
		t.Error("EnsureDataset reported created = true for an existing dataset")
	}
}

func TestEnsureDatasetReportsAnExistenceError(t *testing.T) {
	fake := runner.NewFake(fakeResponse("cannot open 'zroot': I/O error\n"))

	if _, err := New(fake).EnsureDataset(context.Background(), "zroot/azkaban"); err == nil {
		t.Fatal("EnsureDataset returned no error")
	}
}

func TestEnsureDatasetReportsACreateError(t *testing.T) {
	fake := runner.NewFake(
		fakeResponse("cannot open 'zroot/azkaban': dataset does not exist\n"),
		fakeResponse("cannot create 'zroot/azkaban': permission denied\n"),
	)

	_, err := New(fake).EnsureDataset(context.Background(), "zroot/azkaban")
	if !errors.Is(err, ErrPermission) {
		t.Fatalf("EnsureDataset error = %v, want ErrPermission", err)
	}
}

func TestExists(t *testing.T) {
	cases := []struct {
		name      string
		response  runner.Response
		want      bool
		wantError bool
	}{
		{name: "present", response: runner.Response{Stdout: []byte("zroot\n")}, want: true},
		{
			name:     "missing",
			response: fakeResponse("cannot open 'zroot': dataset does not exist\n"),
			want:     false,
		},
		{
			name:      "unexpected failure",
			response:  fakeResponse("cannot open 'zroot': I/O error\n"),
			wantError: true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := New(runner.NewFake(testCase.response)).Exists(context.Background(), "zroot")
			if testCase.wantError {
				if err == nil {
					t.Fatal("Exists returned no error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Exists error: %v", err)
			}
			if got != testCase.want {
				t.Errorf("Exists = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestList(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: []byte("zroot\nzroot/azkaban\n\n")})

	datasets, err := New(fake).List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(datasets) != 2 || datasets[1] != "zroot/azkaban" {
		t.Errorf("List = %v, want two datasets", datasets)
	}
}

func TestListReportsAFailure(t *testing.T) {
	fake := runner.NewFake(fakeResponse("cannot list datasets: I/O error\n"))

	if _, err := New(fake).List(context.Background()); err == nil {
		t.Fatal("List returned no error")
	}
}

func TestReadCommandsBuildTheirArguments(t *testing.T) {
	cases := []struct {
		name     string
		response runner.Response
		call     func(*Adapter) error
		want     string
	}{
		{
			name:     "exists",
			response: runner.Response{Stdout: []byte("tank/img\n")},
			call: func(a *Adapter) error {
				_, err := a.Exists(context.Background(), "tank/img")
				return err
			},
			want: "list -H -p -o name tank/img",
		},
		{
			name:     "list",
			response: runner.Response{Stdout: []byte("tank/img\n")},
			call: func(a *Adapter) error {
				_, err := a.List(context.Background())
				return err
			},
			want: "list -H -p -o name",
		},
		{
			name:     "get property",
			response: runner.Response{Stdout: []byte("yes\n")},
			call: func(a *Adapter) error {
				_, err := a.GetProperty(context.Background(), "tank/img", "mounted")
				return err
			},
			want: "get -H -p -o value mounted tank/img",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake(testCase.response)
			if err := testCase.call(New(fake)); err != nil {
				t.Fatalf("command error: %v", err)
			}
			calls := fake.Calls()
			if len(calls) != 1 {
				t.Fatalf("recorded %d calls, want 1", len(calls))
			}
			if got := strings.Join(calls[0].Args, " "); got != testCase.want {
				t.Errorf("args = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestMutatingCommandsBuildTheirArguments(t *testing.T) {
	cases := []struct {
		name string
		call func(*Adapter) error
		want string
	}{
		{
			name: "snapshot",
			call: func(a *Adapter) error { return a.Snapshot(context.Background(), "tank/img", "base") },
			want: "snapshot tank/img@base",
		},
		{
			name: "clone",
			call: func(a *Adapter) error { return a.Clone(context.Background(), "tank/img@base", "tank/clone") },
			want: "clone tank/img@base tank/clone",
		},
		{
			name: "mount",
			call: func(a *Adapter) error { return a.Mount(context.Background(), "tank/img") },
			want: "mount tank/img",
		},
		{
			name: "unmount",
			call: func(a *Adapter) error { return a.Unmount(context.Background(), "tank/img", false) },
			want: "unmount tank/img",
		},
		{
			name: "unmount force",
			call: func(a *Adapter) error { return a.Unmount(context.Background(), "tank/img", true) },
			want: "unmount -f tank/img",
		},
		{
			name: "destroy",
			call: func(a *Adapter) error { return a.Destroy(context.Background(), "tank/clone", false) },
			want: "destroy tank/clone",
		},
		{
			name: "destroy recursively",
			call: func(a *Adapter) error { return a.Destroy(context.Background(), "tank/clone", true) },
			want: "destroy -r tank/clone",
		},
		{
			name: "rename",
			call: func(a *Adapter) error { return a.Rename(context.Background(), "tank/old", "tank/new") },
			want: "rename tank/old tank/new",
		},
		{
			name: "set property",
			call: func(a *Adapter) error {
				return a.SetProperty(context.Background(), "tank/img", "harry-potter:identity", "freebsd:14.5")
			},
			want: "set harry-potter:identity=freebsd:14.5 tank/img",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake()
			if err := testCase.call(New(fake)); err != nil {
				t.Fatalf("command error: %v", err)
			}
			calls := fake.Calls()
			if len(calls) != 1 {
				t.Fatalf("recorded %d calls, want 1", len(calls))
			}
			if got := strings.Join(calls[0].Args, " "); got != testCase.want {
				t.Errorf("args = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestMutatingCommandsReportFailures(t *testing.T) {
	cases := map[string]func(*Adapter) error{
		"snapshot": func(a *Adapter) error { return a.Snapshot(context.Background(), "tank/img", "base") },
		"clone":    func(a *Adapter) error { return a.Clone(context.Background(), "tank/img@base", "tank/clone") },
		"mount":    func(a *Adapter) error { return a.Mount(context.Background(), "tank/img") },
		"unmount":  func(a *Adapter) error { return a.Unmount(context.Background(), "tank/img", false) },
		"destroy":  func(a *Adapter) error { return a.Destroy(context.Background(), "tank/clone", false) },
		"rename":   func(a *Adapter) error { return a.Rename(context.Background(), "a", "b") },
		"set":      func(a *Adapter) error { return a.SetProperty(context.Background(), "a", "k", "v") },
		"get":      func(a *Adapter) error { _, err := a.GetProperty(context.Background(), "a", "k"); return err },
	}

	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			fake := runner.NewFake(fakeResponse("cannot operate: I/O error\n"))
			if err := call(New(fake)); err == nil {
				t.Fatal("command returned no error")
			}
		})
	}
}

func TestGetPropertyTrimsTheValue(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: []byte(" 1\n")})

	value, err := New(fake).GetProperty(context.Background(), "tank/img", "harry-potter:encoding")
	if err != nil {
		t.Fatalf("GetProperty error: %v", err)
	}
	if value != "1" {
		t.Errorf("GetProperty = %q, want %q", value, "1")
	}
}

func TestRunReportsAnExecutionError(t *testing.T) {
	boom := errors.New("exec failed")
	fake := runner.NewFake(runner.Response{Err: boom})

	if _, err := New(fake).List(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want %v", err, boom)
	}
}

func TestRunErrorsIncludeTheOperationAndDataset(t *testing.T) {
	cases := map[string]error{
		"not-found.txt":       ErrNotFound,
		"no-such-dataset.txt": ErrNotFound,
		"busy.txt":            ErrBusy,
		"exists.txt":          ErrExists,
		"permission.txt":      ErrPermission,
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			stderr := fixture(t, name)
			fake := runner.NewFake(runner.Response{ExitCode: 1, Stderr: stderr})
			_, err := New(fake).run(context.Background(), "destroy", "-r", "tank/clone")
			if !errors.Is(err, want) {
				t.Fatalf("run error = %v, want %v", err, want)
			}
			for _, text := range []string{"destroy -r tank/clone", strings.TrimSpace(string(stderr))} {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("run error %q does not contain %q", err, text)
				}
			}
		})
	}

	stderr := fixture(t, "unexpected.txt")
	fake := runner.NewFake(runner.Response{ExitCode: 1, Stderr: stderr})
	_, err := New(fake).run(context.Background(), "destroy", "-r", "tank/clone")
	if err == nil {
		t.Fatal("run returned no error")
	}
	for _, text := range []string{"destroy -r tank/clone", "I/O error"} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("run error %q does not contain %q", err, text)
		}
	}
}

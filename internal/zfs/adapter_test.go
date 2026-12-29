package zfs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/geo-gaussian/harry/internal/runner"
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
		fakeResponse("cannot open 'zroot/harry': dataset does not exist\n"),
		runner.Response{},
	)

	created, err := New(fake).EnsureDataset(context.Background(), "zroot/harry")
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
	if strings.Join(calls[1].Args, " ") != "create -p zroot/harry" {
		t.Errorf("create args = %v", calls[1].Args)
	}
}

func TestEnsureDatasetLeavesAnExistingDatasetAlone(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: []byte("zroot/harry\n")})

	created, err := New(fake).EnsureDataset(context.Background(), "zroot/harry")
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
		fakeResponse("cannot open 'zroot/harry': dataset does not exist\n"),
		fakeResponse("cannot create 'zroot/harry': dataset already exists\n"),
	)

	created, err := New(fake).EnsureDataset(context.Background(), "zroot/harry")
	if err != nil {
		t.Fatalf("EnsureDataset error: %v", err)
	}
	if created {
		t.Error("EnsureDataset reported created = true for an existing dataset")
	}
}

func TestEnsureDatasetReportsAnExistenceError(t *testing.T) {
	fake := runner.NewFake(fakeResponse("cannot open 'zroot': I/O error\n"))

	if _, err := New(fake).EnsureDataset(context.Background(), "zroot/harry"); err == nil {
		t.Fatal("EnsureDataset returned no error")
	}
}

func TestEnsureDatasetReportsACreateError(t *testing.T) {
	fake := runner.NewFake(
		fakeResponse("cannot open 'zroot/harry': dataset does not exist\n"),
		fakeResponse("cannot create 'zroot/harry': permission denied\n"),
	)

	_, err := New(fake).EnsureDataset(context.Background(), "zroot/harry")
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
	fake := runner.NewFake(runner.Response{Stdout: []byte("zroot\nzroot/harry\n\n")})

	datasets, err := New(fake).List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(datasets) != 2 || datasets[1] != "zroot/harry" {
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
				return a.SetProperty(context.Background(), "tank/img", "harry:identity", "freebsd:14.5")
			},
			want: "set harry:identity=freebsd:14.5 tank/img",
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

func TestDestroySnapshotCommandsAndFailure(t *testing.T) {
	fake := runner.NewFake(fakeResponse("cannot destroy 'tank/img@tmp': dataset does not exist\n"))
	adapter := New(fake)
	if err := adapter.DestroySnapshot(context.Background(), "tank/img", "tmp"); err != nil {
		t.Fatalf("DestroySnapshot not-found error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") != "destroy tank/img@tmp" {
		t.Fatalf("calls = %+v", calls)
	}
	fake = runner.NewFake(fakeResponse("cannot destroy 'tank/img@tmp': permission denied\n"))
	adapter = New(fake)
	if err := adapter.DestroySnapshot(context.Background(), "tank/img", "tmp"); !errors.Is(err, ErrPermission) {
		t.Fatalf("DestroySnapshot error = %v, want ErrPermission", err)
	}
}

type streamRunner struct {
	sendResult    runner.Result
	sendErr       error
	receiveResult runner.Result
	receiveErr    error
	mu            sync.Mutex
	calls         []string
}

func (r *streamRunner) recordCall(args []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, strings.Join(args, " "))
}

func (r *streamRunner) recordedCalls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func (r *streamRunner) Run(context.Context, string, ...string) (runner.Result, error) {
	return runner.Result{}, nil
}
func (r *streamRunner) RunInput(_ context.Context, stdin io.Reader, _ string, args ...string) (runner.Result, error) {
	r.recordCall(args)
	_, _ = io.Copy(io.Discard, stdin)
	return r.receiveResult, r.receiveErr
}
func (r *streamRunner) RunAttached(context.Context, string, ...string) (runner.Result, error) {
	return runner.Result{}, nil
}
func (r *streamRunner) Stream(context.Context, io.Writer, string, ...string) (runner.Result, error) {
	return runner.Result{}, nil
}
func (r *streamRunner) RunStream(
	context.Context, io.Reader, io.Writer, io.Writer, string, ...string,
) (runner.Result, error) {
	return runner.Result{}, nil
}

func (r *streamRunner) RunOutput(
	_ context.Context,
	stdout, _ io.Writer,
	_ string,
	args ...string,
) (runner.Result, error) {
	r.recordCall(args)
	if r.sendErr != nil {
		return runner.Result{}, r.sendErr
	}
	if len(r.sendResult.Stdout) > 0 {
		_, _ = stdout.Write(r.sendResult.Stdout)
	}
	return r.sendResult, nil
}

func TestSendReceiveStreamsAndReportsFailures(t *testing.T) {
	adapter := &Adapter{runner: &streamRunner{sendResult: runner.Result{Stdout: []byte("stream")}}, binary: DefaultBinary}
	if err := adapter.SendReceive(context.Background(), "tank/jail@layer", "tank/layers/abc"); err != nil {
		t.Fatalf("SendReceive error: %v", err)
	}
	recorder := adapter.runner.(*streamRunner)
	calls := recorder.recordedCalls()
	for _, want := range []string{"receive -F tank/layers/abc", "send -p tank/jail@layer"} {
		found := false
		for _, call := range calls {
			if call == want {
				found = true
			}
		}
		if !found {
			t.Errorf("missing call %q in %+v", want, calls)
		}
	}
	cases := []struct {
		name   string
		stream *streamRunner
		want   error
	}{
		{
			name:   "send exit",
			stream: &streamRunner{sendResult: runner.Result{ExitCode: 1, Stderr: []byte("permission denied")}},
			want:   ErrPermission,
		},
		{name: "send error", stream: &streamRunner{sendErr: errors.New("boom")}, want: errors.New("boom")},
		{
			name:   "receive exit",
			stream: &streamRunner{receiveResult: runner.Result{ExitCode: 1, Stderr: []byte("dataset does not exist")}},
			want:   ErrNotFound,
		},
		{name: "receive error", stream: &streamRunner{receiveErr: errors.New("boom")}, want: errors.New("boom")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			adapter := &Adapter{runner: testCase.stream, binary: DefaultBinary}
			err := adapter.SendReceive(context.Background(), "tank/jail@layer", "tank/layers/abc")
			if err == nil {
				t.Fatal("SendReceive returned no error")
			}
			if testCase.want.Error() != "boom" && !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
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

	value, err := New(fake).GetProperty(context.Background(), "tank/img", "harry:encoding")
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

func TestSnapshotExistsAndListSnapshots(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: []byte("tank/img@base\n")},
		fakeResponse("cannot open 'tank/img@missing': dataset does not exist\n"),
		fakeResponse("cannot open 'tank/img@boom': I/O error\n"),
	)
	adapter := New(fake)
	exists, err := adapter.SnapshotExists(context.Background(), "tank/img", "base")
	if err != nil || !exists {
		t.Fatalf("SnapshotExists present = %v, %v", exists, err)
	}
	exists, err = adapter.SnapshotExists(context.Background(), "tank/img", "missing")
	if err != nil || exists {
		t.Fatalf("SnapshotExists missing = %v, %v", exists, err)
	}
	if _, err := adapter.SnapshotExists(context.Background(), "tank/img", "boom"); err == nil {
		t.Fatal("SnapshotExists returned no error for an unexpected failure")
	}
	calls := fake.Calls()
	if len(calls) != 3 || strings.Join(calls[0].Args, " ") != "list -H -p -o name tank/img@base" {
		t.Errorf("snapshot exists calls = %+v", calls)
	}
}

func TestListSnapshotsFromFixtureAndErrors(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "zfs", "synthetic", "zfs-snapshots.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	fake := runner.NewFake(
		runner.Response{Stdout: data},
		runner.Response{Stdout: []byte("hp-test/harry/images/image@base\nother/dataset@skip\n\n")},
		fakeResponse("cannot list snapshots: I/O error\n"),
	)
	adapter := New(fake)
	names, err := adapter.ListSnapshots(context.Background(), "hp-test/harry/images/image")
	if err != nil || len(names) != 1 || names[0] != "base" {
		t.Fatalf("ListSnapshots fixture = %v, %v", names, err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") !=
		"list -H -p -o name -t snapshot -d 1 hp-test/harry/images/image" {
		t.Errorf("ListSnapshots args = %+v", calls)
	}
	names, err = adapter.ListSnapshots(context.Background(), "hp-test/harry/images/image")
	if err != nil || len(names) != 1 || names[0] != "base" {
		t.Fatalf("ListSnapshots filter = %v, %v", names, err)
	}
	if _, err := adapter.ListSnapshots(context.Background(), "hp-test/harry/images/image"); err == nil {
		t.Fatal("ListSnapshots returned no error for a failure")
	}
}

func TestListFromTheCapturedFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "zfs", "14.5-RELEASE", "zfs-list.txt"))
	if err != nil {
		t.Fatalf("read captured fixture: %v", err)
	}
	adapter := New(runner.NewFake(runner.Response{Stdout: data}))

	names, err := adapter.List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(names) != 2 || names[0] != "hp-test" || names[1] != "hp-test/harry" {
		t.Errorf("names = %v, want the captured test pool", names)
	}
}

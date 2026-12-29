package jail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/runner"
)

func jlsEntryJSON(jid int, hostname, path, ip string) string {
	return fmt.Sprintf(`{"jid":%d,"ipv4":%q,"hostname":%q,"path":%q}`, jid, ip, hostname, path)
}

func jlsJSON(entries ...string) string {
	return `{"__version":"2","jail-information":{"jail":[` + strings.Join(entries, ",") + `]}}`
}

func TestNewAdapterDefaults(t *testing.T) {
	adapter := New(runner.NewFake())
	if adapter.runner == nil {
		t.Error("runner is nil")
	}
	if adapter.jailBinary != DefaultJailBinary || adapter.jlsBinary != DefaultJLSBinary ||
		adapter.jexecBinary != DefaultJExecBinary {
		t.Error("binary paths are not the defaults")
	}
	if adapter.mkdirAll == nil || adapter.writeFile == nil {
		t.Error("filesystem seam is nil")
	}
}

func TestStartWritesTheConfigAndReturnsTheJID(t *testing.T) {
	params := validJailParams(t)
	params.ConfigPath = filepath.Join(t.TempDir(), "jails", "a1b2c3d4e5.conf")
	fake := runner.NewFake(
		runner.Response{},
		runner.Response{Stdout: []byte(jlsJSON(jlsEntryJSON(7, "demo", params.Path, "10.0.0.2")))},
	)
	adapter := New(fake)

	jid, err := adapter.Start(context.Background(), params)
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	if jid != 7 {
		t.Errorf("JID = %d, want 7", jid)
	}

	config, err := os.ReadFile(params.ConfigPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !strings.Contains(string(config), "demo {") {
		t.Errorf("config = %q", config)
	}
	if strings.Contains(string(config), "\tpersist;\n") {
		t.Errorf("entry-point start config must not persist after the workload exits:\n%s", config)
	}
	info, err := os.Stat(params.ConfigPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %o, want 600", info.Mode().Perm())
	}

	calls := fake.Calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	if calls[0].Name != DefaultJailBinary || strings.Join(calls[0].Args, " ") != "-f "+params.ConfigPath+" -c" {
		t.Errorf("jail call = %+v", calls[0])
	}
	if calls[1].Name != DefaultJLSBinary || strings.Join(calls[1].Args, " ") != "--libxo=json -j demo" {
		t.Errorf("jls call = %+v", calls[1])
	}
}

func TestStartReportsARenderFailure(t *testing.T) {
	params := validJailParams(t)
	params.Name = "bad name"
	fake := runner.NewFake()
	adapter := New(fake)

	if _, err := adapter.Start(context.Background(), params); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Start error = %v, want ErrInvalidParams", err)
	}
	if len(fake.Calls()) != 0 {
		t.Error("a render failure ran a host command")
	}
}

func TestStartReportsAConfigDirectoryFailure(t *testing.T) {
	boom := errors.New("boom")
	adapter := New(runner.NewFake())
	adapter.mkdirAll = func(string, os.FileMode) error { return boom }

	if _, err := adapter.Start(context.Background(), validJailParams(t)); !errors.Is(err, boom) {
		t.Fatalf("Start error = %v, want %v", err, boom)
	}
}

func TestStartReportsAConfigWriteFailure(t *testing.T) {
	boom := errors.New("boom")
	adapter := New(runner.NewFake())
	adapter.writeFile = func(string, []byte) error { return boom }

	if _, err := adapter.Start(context.Background(), validJailParams(t)); !errors.Is(err, boom) {
		t.Fatalf("Start error = %v, want %v", err, boom)
	}
}

func TestStartReportsJailFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name     string
		response runner.Response
		want     error
		wantText string
	}{
		{name: "runner", response: runner.Response{Err: boom}, want: boom},
		{
			name: "exists",
			response: runner.Response{
				ExitCode: capturedExitCode(t, "jail-exists.exit"),
				Stderr:   capturedFixture(t, "jail-exists.txt"),
			},
			want:     ErrExists,
			wantText: "already exists",
		},
		{
			name:     "permission",
			response: runner.Response{ExitCode: 1, Stderr: syntheticFixture(t, "permission-denied.txt")},
			want:     ErrPermission,
			wantText: "Operation not permitted",
		},
		{
			name:     "generic",
			response: runner.Response{ExitCode: 1, Stderr: []byte("bad config")},
			wantText: "bad config",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake(testCase.response)
			adapter := New(fake)
			_, err := adapter.Start(context.Background(), validJailParams(t))
			if err == nil {
				t.Fatal("Start returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("Start error = %v, want %v", err, testCase.want)
			}
			if testCase.wantText != "" && !strings.Contains(err.Error(), testCase.wantText) {
				t.Errorf("Start error = %v, want %q", err, testCase.wantText)
			}
			if len(fake.Calls()) != 1 {
				t.Errorf("calls = %d, want only jail", len(fake.Calls()))
			}
		})
	}
}

func TestStartReportsJLSFailures(t *testing.T) {
	boom := errors.New("boom")
	params := validJailParams(t)
	cases := []struct {
		name     string
		response runner.Response
		want     error
		wantText string
	}{
		{name: "runner", response: runner.Response{Err: boom}, want: boom},
		{name: "generic", response: runner.Response{ExitCode: 1, Stderr: []byte("no jail")}, wantText: "no jail"},
		{
			name:     "permission",
			response: runner.Response{ExitCode: 1, Stderr: syntheticFixture(t, "permission-denied.txt")},
			want:     ErrPermission,
			wantText: "Operation not permitted",
		},
		{name: "bad json", response: runner.Response{Stdout: []byte("{")}},
		{name: "version", response: runner.Response{Stdout: []byte(`{"__version":"3","jail-information":{"jail":[]}}`)}},
		{
			name: "multiple",
			response: runner.Response{Stdout: []byte(jlsJSON(
				jlsEntryJSON(1, "demo", params.Path, "10.0.0.2"),
				jlsEntryJSON(2, "demo", params.Path, "10.0.0.2"),
			))},
		},
		{
			name:     "zero jid",
			response: runner.Response{Stdout: []byte(jlsJSON(jlsEntryJSON(0, "demo", params.Path, "10.0.0.2")))},
			wantText: "invalid JID",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake(runner.Response{}, testCase.response)
			adapter := New(fake)
			_, err := adapter.Start(context.Background(), params)
			if err == nil {
				t.Fatal("Start returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("Start error = %v, want %v", err, testCase.want)
			}
			if testCase.wantText != "" && !strings.Contains(err.Error(), testCase.wantText) {
				t.Errorf("Start error = %v, want %q", err, testCase.wantText)
			}
		})
	}
}

func TestStartAcceptsAJailThatExitedBeforeJLS(t *testing.T) {
	params := validJailParams(t)
	fake := runner.NewFake(
		runner.Response{},
		runner.Response{Stdout: []byte(jlsJSON())},
	)
	jid, err := New(fake).Start(context.Background(), params)
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	if jid != 0 {
		t.Errorf("jid = %d, want 0 for an already-exited jail", jid)
	}
}

func TestStartAcceptsAJailNotFoundByJLS(t *testing.T) {
	params := validJailParams(t)
	fake := runner.NewFake(
		runner.Response{},
		runner.Response{
			ExitCode: capturedExitCode(t, "jls-missing.exit"),
			Stderr:   capturedFixture(t, "jls-missing.txt"),
		},
	)
	jid, err := New(fake).Start(context.Background(), params)
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	if jid != 0 {
		t.Errorf("jid = %d, want 0 for an already-exited jail", jid)
	}
}

func TestList(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: []byte(jlsJSON(
		jlsEntryJSON(1, "demo", "/zroot/harry/jails/a1b2c3d4e5", "10.0.0.2"),
		jlsEntryJSON(2, "web", "/zroot/harry/jails/bbbbbbbbbb", "10.0.0.3"),
	))})
	adapter := New(fake)

	runtimes, err := adapter.List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(runtimes) != 2 {
		t.Fatalf("runtimes = %+v", runtimes)
	}
	if runtimes[0] != (Runtime{JID: 1, Name: "demo", Path: "/zroot/harry/jails/a1b2c3d4e5", IP: "10.0.0.2"}) {
		t.Errorf("runtime[0] = %+v", runtimes[0])
	}
	if runtimes[1].Name != "web" || runtimes[1].JID != 2 {
		t.Errorf("runtime[1] = %+v", runtimes[1])
	}
}

func TestListReportsFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name     string
		response runner.Response
		want     error
		wantText string
	}{
		{name: "runner", response: runner.Response{Err: boom}, want: boom},
		{name: "generic", response: runner.Response{ExitCode: 1, Stderr: []byte("jls failed")}, wantText: "jls failed"},
		{
			name:     "permission",
			response: runner.Response{ExitCode: 1, Stderr: syntheticFixture(t, "permission-denied.txt")},
			want:     ErrPermission,
			wantText: "Operation not permitted",
		},
		{name: "bad json", response: runner.Response{Stdout: []byte("{")}},
		{name: "version", response: runner.Response{Stdout: []byte(`{"__version":"1","jail-information":{"jail":[]}}`)}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			adapter := New(runner.NewFake(testCase.response))
			_, err := adapter.List(context.Background())
			if err == nil {
				t.Fatal("List returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("List error = %v, want %v", err, testCase.want)
			}
			if testCase.wantText != "" && !strings.Contains(err.Error(), testCase.wantText) {
				t.Errorf("List error = %v, want %q", err, testCase.wantText)
			}
		})
	}
}

func TestExec(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: []byte("captured")},
		runner.Response{ExitCode: 3},
	)
	adapter := New(fake)
	command := []string{"/bin/sh", "-c", "exit 3"}

	result, err := adapter.Exec(context.Background(), "demo", command, false)
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if string(result.Stdout) != "captured" {
		t.Errorf("Stdout = %q", result.Stdout)
	}

	result, err = adapter.Exec(context.Background(), "demo", command, true)
	if err != nil {
		t.Fatalf("attached Exec error: %v", err)
	}
	if result.ExitCode != 3 {
		t.Errorf("ExitCode = %d, want 3", result.ExitCode)
	}

	calls := fake.Calls()
	if len(calls) != 2 || calls[0].Name != DefaultJExecBinary {
		t.Fatalf("calls = %+v", calls)
	}
	if strings.Join(calls[0].Args, " ") != "demo /bin/sh -c exit 3" {
		t.Errorf("exec args = %v", calls[0].Args)
	}
}

func TestExecRejectsInvalidParameters(t *testing.T) {
	adapter := New(runner.NewFake())
	if _, err := adapter.Exec(context.Background(), "", []string{"/bin/sh"}, false); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Exec empty ref error = %v", err)
	}
	if _, err := adapter.Exec(context.Background(), "demo", nil, false); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Exec empty command error = %v", err)
	}
}

func TestExecReportsRunnerFailures(t *testing.T) {
	boom := errors.New("boom")
	adapter := New(runner.NewFake(runner.Response{Err: boom}))

	_, err := adapter.Exec(context.Background(), "demo", []string{"/bin/sh"}, false)
	if !errors.Is(err, boom) {
		t.Fatalf("Exec error = %v, want %v", err, boom)
	}
	if !strings.Contains(err.Error(), "executing in jail demo") {
		t.Errorf("Exec error = %v, want the jail context", err)
	}
}

type blockingRunner struct{}

func (blockingRunner) Run(ctx context.Context, _ string, _ ...string) (runner.Result, error) {
	<-ctx.Done()
	return runner.Result{}, ctx.Err()
}

func (blockingRunner) RunInput(ctx context.Context, _ io.Reader, _ string, _ ...string) (runner.Result, error) {
	<-ctx.Done()
	return runner.Result{}, ctx.Err()
}

func (blockingRunner) RunAttached(ctx context.Context, _ string, _ ...string) (runner.Result, error) {
	<-ctx.Done()
	return runner.Result{}, ctx.Err()
}

func (blockingRunner) Stream(ctx context.Context, _ io.Writer, _ string, _ ...string) (runner.Result, error) {
	<-ctx.Done()
	return runner.Result{}, ctx.Err()
}

func (blockingRunner) RunOutput(ctx context.Context, _, _ io.Writer, _ string, _ ...string) (runner.Result, error) {
	<-ctx.Done()
	return runner.Result{}, ctx.Err()
}

func (blockingRunner) RunStream(
	ctx context.Context, _ io.Reader, _, _ io.Writer, _ string, _ ...string,
) (runner.Result, error) {
	<-ctx.Done()
	return runner.Result{}, ctx.Err()
}

func TestStopHonoursTheTimeout(t *testing.T) {
	adapter := New(blockingRunner{})
	err := adapter.Stop(context.Background(), "demo", "SIGTERM", 10*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop error = %v, want context.DeadlineExceeded", err)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("Stop error = %v, want a timeout message", err)
	}
}

func TestStopAndRemove(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name     string
		method   string
		response runner.Response
		want     error
		wantText string
	}{
		{name: "stop success", method: "stop", response: runner.Response{}},
		{name: "remove success", method: "remove", response: runner.Response{}},
		{
			name:   "stop missing",
			method: "stop",
			response: runner.Response{
				ExitCode: capturedExitCode(t, "jail-remove-missing.exit"),
				Stderr:   capturedFixture(t, "jail-remove-missing.txt"),
			},
			want:     ErrNotFound,
			wantText: "not found",
		},
		{
			name:   "remove missing",
			method: "remove",
			response: runner.Response{
				ExitCode: capturedExitCode(t, "jail-remove-missing.exit"),
				Stderr:   capturedFixture(t, "jail-remove-missing.txt"),
			},
			want:     ErrNotFound,
			wantText: "not found",
		},
		{
			name:     "stop permission",
			method:   "stop",
			response: runner.Response{ExitCode: 1, Stderr: syntheticFixture(t, "permission-denied.txt")},
			want:     ErrPermission,
			wantText: "Operation not permitted",
		},
		{
			name:     "remove permission",
			method:   "remove",
			response: runner.Response{ExitCode: 1, Stderr: syntheticFixture(t, "permission-denied.txt")},
			want:     ErrPermission,
			wantText: "Operation not permitted",
		},
		{name: "stop runner", method: "stop", response: runner.Response{Err: boom}, want: boom},
		{name: "remove runner", method: "remove", response: runner.Response{Err: boom}, want: boom},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			adapter := New(runner.NewFake(testCase.response))
			var err error
			if testCase.method == "stop" {
				err = adapter.Stop(context.Background(), "demo", "SIGTERM", time.Second)
			} else {
				err = adapter.Remove(context.Background(), "demo")
			}
			if testCase.want == nil && testCase.wantText == "" {
				if err != nil {
					t.Fatalf("%s error: %v", testCase.method, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("%s returned no error", testCase.method)
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("%s error = %v, want %v", testCase.method, err, testCase.want)
			}
			if testCase.wantText != "" && !strings.Contains(err.Error(), testCase.wantText) {
				t.Errorf("%s error = %v, want %q", testCase.method, err, testCase.wantText)
			}
		})
	}
}

func TestStopAndRemoveRejectAnEmptyReference(t *testing.T) {
	adapter := New(runner.NewFake())
	if err := adapter.Stop(context.Background(), "", "", 0); !errors.Is(err, ErrInvalidParams) {
		t.Errorf("Stop error = %v", err)
	}
	if err := adapter.Remove(context.Background(), ""); !errors.Is(err, ErrInvalidParams) {
		t.Errorf("Remove error = %v", err)
	}
}

func TestWriteConfigReplacesTheFileAndForcesMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "demo.conf")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatalf("write old config: %v", err)
	}
	if err := writeConfig(path, []byte("new")); err != nil {
		t.Fatalf("writeConfig error: %v", err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(contents) != "new" {
		t.Errorf("contents = %q", contents)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestWriteConfigReportsFailures(t *testing.T) {
	missingParent := filepath.Join(t.TempDir(), "missing", "demo.conf")
	if err := writeConfig(missingParent, []byte("x")); err == nil {
		t.Fatal("writeConfig returned no error for a missing parent")
	}

	directory := filepath.Join(t.TempDir(), "not-empty")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "child"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write child: %v", err)
	}
	if err := writeConfig(directory, []byte("x")); err == nil {
		t.Fatal("writeConfig returned no error for a non-empty directory")
	}
}

func TestUnmountRunsUmountForce(t *testing.T) {
	fake := runner.NewFake(runner.Response{})
	adapter := New(fake)

	if err := adapter.Unmount(context.Background(), "/zroot/jails/demo/dev"); err != nil {
		t.Fatalf("Unmount error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Name != DefaultUmountBinary ||
		strings.Join(calls[0].Args, " ") != "-f /zroot/jails/demo/dev" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestUnmountReportsFailures(t *testing.T) {
	boom := errors.New("boom")
	adapter := New(runner.NewFake(runner.Response{Err: boom}))
	if err := adapter.Unmount(context.Background(), "/path"); !errors.Is(err, boom) {
		t.Fatalf("Unmount error = %v, want boom", err)
	}

	adapter = New(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("not mounted")}))
	if err := adapter.Unmount(context.Background(), "/path"); err == nil ||
		!strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("Unmount error = %v", err)
	}

	adapter = New(runner.NewFake())
	if err := adapter.Unmount(context.Background(), ""); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Unmount error = %v, want ErrInvalidParams", err)
	}
}

type recordedCall struct {
	method string
	name   string
	args   []string
}

type recordingRunner struct {
	calls     []recordedCall
	responses []runner.Response
}

func (r *recordingRunner) record(method, name string, args ...string) (runner.Result, error) {
	r.calls = append(r.calls, recordedCall{
		method: method,
		name:   name,
		args:   append([]string(nil), args...),
	})
	response := runner.Response{}
	if len(r.responses) > 0 {
		response = r.responses[0]
		r.responses = r.responses[1:]
	}
	return runner.Result{
		Stdout:   response.Stdout,
		Stderr:   response.Stderr,
		ExitCode: response.ExitCode,
	}, response.Err
}

func (r *recordingRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	return r.record("Run", name, args...)
}

func (r *recordingRunner) RunInput(_ context.Context, _ io.Reader, name string, args ...string) (runner.Result, error) {
	return r.record("RunInput", name, args...)
}

func (r *recordingRunner) RunAttached(_ context.Context, name string, args ...string) (runner.Result, error) {
	return r.record("RunAttached", name, args...)
}

func (r *recordingRunner) Stream(_ context.Context, _ io.Writer, name string, args ...string) (runner.Result, error) {
	return r.record("Stream", name, args...)
}

func (r *recordingRunner) RunOutput(
	_ context.Context,
	_, _ io.Writer,
	name string,
	args ...string,
) (runner.Result, error) {
	return r.record("RunOutput", name, args...)
}

func (r *recordingRunner) RunStream(
	_ context.Context,
	_ io.Reader,
	_, _ io.Writer,
	name string,
	args ...string,
) (runner.Result, error) {
	return r.record("RunStream", name, args...)
}

func TestAdapterBuildsJailCommands(t *testing.T) {
	params := validJailParams(t)
	jlsResponse := runner.Response{Stdout: []byte(jlsJSON(jlsEntryJSON(7, "demo", params.Path, "10.0.0.2")))}
	command := []string{"/bin/sh", "-c", "exit 3"}

	cases := []struct {
		name      string
		responses []runner.Response
		run       func(*Adapter) error
		want      []recordedCall
	}{
		{
			name:      "start",
			responses: []runner.Response{{}, jlsResponse},
			run: func(a *Adapter) error {
				_, err := a.Start(context.Background(), params)
				return err
			},
			want: []recordedCall{
				{method: "Run", name: DefaultJailBinary, args: []string{"-f", params.ConfigPath, "-c"}},
				{method: "Run", name: DefaultJLSBinary, args: []string{"--libxo=json", "-j", "demo"}},
			},
		},
		{
			name:      "list",
			responses: []runner.Response{{Stdout: []byte(jlsJSON())}},
			run: func(a *Adapter) error {
				_, err := a.List(context.Background())
				return err
			},
			want: []recordedCall{
				{
					method: "Run",
					name:   DefaultJLSBinary,
					args:   []string{"--libxo=json", "jid", "name", "host.hostname", "path", "ip4.addr"},
				},
			},
		},
		{
			name:      "exec",
			responses: []runner.Response{{ExitCode: 3}},
			run: func(a *Adapter) error {
				_, err := a.Exec(context.Background(), "demo", command, false)
				return err
			},
			want: []recordedCall{
				{method: "Run", name: DefaultJExecBinary, args: append([]string{"demo"}, command...)},
			},
		},
		{
			name:      "attached exec",
			responses: []runner.Response{{ExitCode: 3}},
			run: func(a *Adapter) error {
				_, err := a.Exec(context.Background(), "demo", command, true)
				return err
			},
			want: []recordedCall{
				{method: "RunAttached", name: DefaultJExecBinary, args: append([]string{"demo"}, command...)},
			},
		},
		{
			name:      "stop",
			responses: []runner.Response{{}},
			run: func(a *Adapter) error {
				return a.Stop(context.Background(), "demo", "SIGTERM", time.Second)
			},
			want: []recordedCall{
				{method: "Run", name: DefaultJailBinary, args: []string{"-r", "demo"}},
			},
		},
		{
			name:      "remove",
			responses: []runner.Response{{}},
			run: func(a *Adapter) error {
				return a.Remove(context.Background(), "demo")
			},
			want: []recordedCall{
				{method: "Run", name: DefaultJailBinary, args: []string{"-r", "demo"}},
			},
		},
		{
			name:      "unmount",
			responses: []runner.Response{{}},
			run: func(a *Adapter) error {
				return a.Unmount(context.Background(), "/zroot/jails/demo/dev")
			},
			want: []recordedCall{
				{method: "Run", name: DefaultUmountBinary, args: []string{"-f", "/zroot/jails/demo/dev"}},
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recording := &recordingRunner{responses: testCase.responses}
			adapter := New(recording)
			if err := testCase.run(adapter); err != nil {
				t.Fatalf("%s error: %v", testCase.name, err)
			}

			if len(recording.calls) != len(testCase.want) {
				t.Fatalf("calls = %+v, want %d", recording.calls, len(testCase.want))
			}
			for i, want := range testCase.want {
				got := recording.calls[i]
				if got.method != want.method {
					t.Errorf("call %d method = %q, want %q", i, got.method, want.method)
				}
				if got.name != want.name {
					t.Errorf("call %d binary = %q, want %q", i, got.name, want.name)
				}
				if strings.Join(got.args, " ") != strings.Join(want.args, " ") {
					t.Errorf("call %d args = %v, want %v", i, got.args, want.args)
				}
			}
		})
	}
}

func TestListFromTheCapturedJLS(t *testing.T) {
	adapter := New(runner.NewFake(runner.Response{Stdout: capturedFixture(t, "jls.json")}))

	runtimes, err := adapter.List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(runtimes) != 1 {
		t.Fatalf("runtimes = %+v, want one jail", runtimes)
	}
	runtime := runtimes[0]
	if runtime.JID <= 0 {
		t.Errorf("JID = %d, want a positive JID", runtime.JID)
	}
	if runtime.Name != "hp-fixture" {
		t.Errorf("Name = %q, want hp-fixture", runtime.Name)
	}
	if runtime.Path == "" {
		t.Error("Path is empty")
	}
}

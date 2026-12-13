package jail

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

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
				{method: "Run", name: DefaultJLSBinary, args: []string{"--libxo=json"}},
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

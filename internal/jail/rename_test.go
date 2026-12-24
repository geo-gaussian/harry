package jail

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func TestRenameRunsJailModifyByJID(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: []byte(jlsJSON(jlsEntryJSON(7, "demo", "/zroot/jails/a1b2c3d4e5", "10.0.0.2")))},
		runner.Response{},
	)
	adapter := New(fake)

	if err := adapter.Rename(context.Background(), "demo", "renamed"); err != nil {
		t.Fatalf("Rename error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
	if calls[0].Name != DefaultJLSBinary || strings.Join(calls[0].Args, " ") != "--libxo=json -j demo" {
		t.Errorf("lookup call = %+v", calls[0])
	}
	if calls[1].Name != DefaultJailBinary || strings.Join(calls[1].Args, " ") != "-m jid=7 name=renamed" {
		t.Errorf("rename call = %+v", calls[1])
	}
}

func TestRenameRejectsInvalidParameters(t *testing.T) {
	fake := runner.NewFake()
	adapter := New(fake)
	for _, testCase := range []struct {
		ref, name string
	}{
		{ref: "", name: "valid"},
		{ref: "demo", name: "bad name"},
	} {
		if err := adapter.Rename(context.Background(), testCase.ref, testCase.name); !errors.Is(err, ErrInvalidParams) {
			t.Errorf("Rename(%q, %q) error = %v, want ErrInvalidParams", testCase.ref, testCase.name, err)
		}
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("invalid rename ran host commands: %+v", fake.Calls())
	}
}

func TestRenameReportsHostFailures(t *testing.T) {
	boom := errors.New("boom")
	jlsOK := runner.Response{Stdout: []byte(jlsJSON(jlsEntryJSON(7, "demo", "/zroot/jails/a1b2c3d4e5", "10.0.0.2")))}
	cases := []struct {
		name       string
		responses  []runner.Response
		want       error
		wantString string
	}{
		{
			name:       "jid lookup error",
			responses:  []runner.Response{{Err: boom}},
			want:       boom,
			wantString: "resolving jail demo for rename",
		},
		{
			name:       "missing jail",
			responses:  []runner.Response{{ExitCode: 1, Stderr: capturedFixture(t, "jls-missing.txt")}},
			want:       ErrNotFound,
			wantString: "not found",
		},
		{
			name:       "jail runner error",
			responses:  []runner.Response{jlsOK, {Err: boom}},
			want:       boom,
			wantString: "renaming jail demo",
		},
		{
			name:       "jail command failure",
			responses:  []runner.Response{jlsOK, {ExitCode: 1, Stderr: []byte("jail: name already exists")}},
			want:       ErrExists,
			wantString: "already exists",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			adapter := New(runner.NewFake(testCase.responses...))
			err := adapter.Rename(context.Background(), "demo", "renamed")
			if err == nil {
				t.Fatal("Rename returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("Rename error = %v, want %v", err, testCase.want)
			}
			if !strings.Contains(err.Error(), testCase.wantString) {
				t.Errorf("Rename error = %v, want %q", err, testCase.wantString)
			}
		})
	}
}

func TestListUsesTheKernelJailName(t *testing.T) {
	body := `{"__version":"2","jail-information":{"jail":[` +
		`{"jid":"3","name":"kernel-name","host.hostname":"custom.example","path":"/zroot/root","ip4.addr":["10.0.0.5"]},` +
		`{"jid":4,"host.hostname":"host-only","path":"/zroot/other","ip4.addr":"10.0.0.6"}` +
		`]}}`
	fake := runner.NewFake(runner.Response{Stdout: []byte(body)})
	runtimes, err := New(fake).List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(runtimes) != 2 {
		t.Fatalf("runtimes = %+v", runtimes)
	}
	if runtimes[0] != (Runtime{JID: 3, Name: "kernel-name", Path: "/zroot/root", IP: "10.0.0.5"}) {
		t.Errorf("runtime[0] = %+v", runtimes[0])
	}
	if runtimes[1] != (Runtime{JID: 4, Name: "host-only", Path: "/zroot/other", IP: "10.0.0.6"}) {
		t.Errorf("runtime[1] = %+v", runtimes[1])
	}
	calls := fake.Calls()
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") != "--libxo=json jid name host.hostname path ip4.addr" {
		t.Errorf("List call = %+v", calls)
	}
}

func TestListRejectsMalformedExplicitParameters(t *testing.T) {
	for _, body := range []string{
		`{"__version":"2","jail-information":{"jail":[{"jid":3,"name":"demo","ip4.addr":{"bad":true}}]}}`,
		`{"__version":"2","jail-information":{"jail":[{"jid":"bad","name":"demo"}]}}`,
		`{"__version":"2","jail-information":{"jail":[{"jid":{},"name":"demo"}]}}`,
	} {
		_, err := New(runner.NewFake(runner.Response{Stdout: []byte(body)})).List(context.Background())
		if err == nil || !strings.Contains(err.Error(), "parsing jls JSON") {
			t.Fatalf("List error = %v for %s, want a parse error", err, body)
		}
	}
}

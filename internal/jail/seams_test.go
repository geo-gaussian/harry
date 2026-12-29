package jail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/runner"
)

type configOwnerManager struct {
	Manager
	owns bool
}

func (m configOwnerManager) OwnsJailConfig() bool { return m.owns }

func TestConfigPathRenameAndStartScript(t *testing.T) {
	validDir := t.TempDir()
	path, err := ConfigPath(validDir, "demo")
	if err != nil || path != filepath.Join(validDir, "demo.conf") {
		t.Fatalf("ConfigPath = %q, %v", path, err)
	}
	for _, tc := range []struct{ dir, name string }{
		{"", "demo"}, {"relative", "demo"}, {validDir + "/../x", "demo"},
		{validDir, "bad name"}, {"", ""},
	} {
		if _, err := ConfigPath(tc.dir, tc.name); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("ConfigPath(%q, %q) = %v", tc.dir, tc.name, err)
		}
	}
	if got, changed := RenameConfigHeader([]byte("demo {\n}\n"), "demo", "new"); !changed ||
		string(got) != "new {\n}\n" {
		t.Fatalf("prefix rename = %q, %v", got, changed)
	}
	if got, changed := RenameConfigHeader([]byte("# c\n\ndemo {\n}\n"), "demo", "new"); !changed ||
		string(got) != "# c\n\nnew {\n}\n" {
		t.Fatalf("line rename = %q, %v", got, changed)
	}
	if got, changed := RenameConfigHeader([]byte("other {\n}\n"), "demo", "new"); changed ||
		string(got) != "other {\n}\n" {
		t.Fatalf("unmatched rename = %q, %v", got, changed)
	}
	for _, root := range []string{"", "relative", validDir + "/../x"} {
		if err := WriteStartScript(root, []byte("script")); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("WriteStartScript(%q) = %v", root, err)
		}
	}
	if err := WriteStartScript(filepath.Join(validDir, "missing"), []byte("x")); err == nil {
		t.Fatal("missing start-script root accepted")
	}
	root := t.TempDir()
	target := filepath.Join(root, strings.TrimPrefix(DefaultStartScript, "/"))
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteStartScript(root, []byte("script")); err == nil {
		t.Fatal("start-script write into directory succeeded")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := WriteStartScript(root, []byte("script")); err != nil {
		t.Fatalf("WriteStartScript = %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "script" {
		t.Fatalf("start script = %q, %v", data, err)
	}
}

func TestAdapterExecStreamAndLogWriter(t *testing.T) {
	ctx := context.Background()
	adapter := New(runner.NewFake())
	if _, err := adapter.ExecStream(ctx, "", []string{"true"}, nil, nil, nil); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("empty ref ExecStream = %v", err)
	}
	if _, err := adapter.ExecStream(ctx, "demo", nil, nil, nil, nil); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("empty command ExecStream = %v", err)
	}
	boom := errors.New("boom")
	adapter = New(runner.NewFake(runner.Response{Err: boom}))
	if _, err := adapter.ExecStream(ctx, "demo", []string{"true"}, nil, nil, nil); !errors.Is(err, boom) {
		t.Fatalf("ExecStream error = %v", err)
	}
	adapter = New(runner.NewFake(runner.Response{Stdout: []byte("out"), Stderr: []byte("err"), ExitCode: 2}))
	var stdout, stderr bytes.Buffer
	result, err := adapter.ExecStream(ctx, "demo", []string{"true"}, strings.NewReader("in"), &stdout, &stderr)
	if err != nil || result.ExitCode != 2 || stdout.String() != "out" || stderr.String() != "err" {
		t.Fatalf("ExecStream = %+v out=%q err=%q err=%v", result, stdout.String(), stderr.String(), err)
	}

	params := validJailParams(t)
	params.ConfigPath = filepath.Join(t.TempDir(), "jails", "demo.conf")
	params.LogPath = ""
	var log bytes.Buffer
	params.LogWriter = &log
	fake := runner.NewFake(runner.Response{
		Stdout: []byte("out"), Stderr: []byte("err"),
	}, runner.Response{Stdout: []byte(jlsJSON(jlsEntryJSON(4, "demo", params.Path, params.IP4Addr)))})
	adapter = New(fake)
	jid, err := adapter.Start(ctx, params)
	if err != nil || jid != 4 || log.String() != "outerr" {
		t.Fatalf("Start with log writer = %d, %v log=%q", jid, err, log.String())
	}
	calls := fake.Calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestJailSeamsAndTopValidation(t *testing.T) {
	if OwnsConfig(nil) || OwnsConfig(configOwnerManager{owns: false}) ||
		!OwnsConfig(configOwnerManager{owns: true}) {
		t.Fatal("OwnsConfig did not honour the ConfigOwner seam")
	}
	valid := []struct {
		in   []string
		want string
	}{
		{nil, "-ax"}, {[]string{"-ax"}, "-ax"}, {[]string{"-o", "pid,args"}, "-o pid,args"},
		{[]string{"-o" + "pid,args"}, "-o" + "pid,args"}, {[]string{"-p", "123"}, "-p 123"},
	}
	for _, tc := range valid {
		got, err := ValidateTopArgs(tc.in)
		if err != nil || strings.Join(got, " ") != tc.want {
			t.Fatalf("ValidateTopArgs(%v) = %v, %v", tc.in, got, err)
		}
	}
	for _, args := range [][]string{
		{""}, {strings.Repeat("x", 65)}, {"-o\n"}, {"--format", "json"}, {"json"},
		{"-"}, {"-Q"}, {"-o"}, {"-o", "-x"}, {"-o" + "bad!"}, {"-o", "a b"},
	} {
		if _, err := ValidateTopArgs(args); err == nil {
			t.Fatalf("ValidateTopArgs(%v) succeeded", args)
		}
	}
	runtime := Runtime{JID: 3, Name: "demo", Path: "/root", IP: "10.0.0.2"}
	raw, err := json.Marshal(runtime)
	if err != nil || !strings.Contains(string(raw), `"jid":3`) {
		t.Fatalf("runtime JSON = %s, %v", raw, err)
	}
}

package jailfile

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestComposeAllInstructions(t *testing.T) {
	source := string(readFixture(t, "parser/all-instructions.dockerfile"))
	instructions := mustParse(t, source, ModeDocker)
	config, err := Compose(jail.ImageConfig{}, instructions)
	if err != nil {
		t.Fatalf("Compose error: %v", err)
	}
	if config.Env["A"] != "1" || config.Env["B"] != "two words" || config.Env["LEGACY"] != "legacy value" {
		t.Errorf("Env = %+v", config.Env)
	}
	if !reflect.DeepEqual(config.Expose, []string{"80/tcp", "53/udp"}) {
		t.Errorf("Expose = %v", config.Expose)
	}
	if config.WorkDir != "/app/sub" {
		t.Errorf("WorkDir = %q", config.WorkDir)
	}
	if config.User != "1000:1000" || config.UserID == nil || config.GroupID == nil ||
		*config.UserID != 1000 || *config.GroupID != 1000 {
		t.Errorf("User = %q, ids = %v/%v", config.User, config.UserID, config.GroupID)
	}
	if !reflect.DeepEqual(config.Shell, []string{"/bin/sh", "-c"}) {
		t.Errorf("Shell = %v", config.Shell)
	}
	if config.Labels["com.example.name"] != "demo" || config.Labels["org.opencontainers.image.title"] != "Demo" {
		t.Errorf("Labels = %+v", config.Labels)
	}
	if config.Maintainer != "Jane Doe <jane@example.com>" {
		t.Errorf("Maintainer = %q", config.Maintainer)
	}
	if config.Entrypoint == nil || config.Entrypoint.Form != jail.CommandExec ||
		!reflect.DeepEqual(config.Entrypoint.Args, []string{"/init"}) {
		t.Errorf("Entrypoint = %+v", config.Entrypoint)
	}
	if config.Cmd == nil || config.Cmd.Form != jail.CommandShell || config.Cmd.Command != "echo hi" {
		t.Errorf("Cmd = %+v", config.Cmd)
	}
	if !reflect.DeepEqual(config.Volumes, []string{"/data"}) || config.StopSignal != "SIGTERM" ||
		!config.HealthcheckCleared || config.Healthcheck != nil {
		t.Errorf("runtime directives = %+v", config)
	}
}

func TestComposeInheritanceAndReset(t *testing.T) {
	base := jail.ImageConfig{
		Env:        map[string]string{"BASE": "1", "OVERRIDE": "old"},
		Labels:     map[string]string{"base": "yes"},
		Expose:     []string{"80/tcp"},
		WorkDir:    "/base",
		Shell:      []string{"/bin/sh", "-c"},
		Entrypoint: &jail.CommandSpec{Form: jail.CommandExec, Args: []string{"/old"}},
		Cmd:        &jail.CommandSpec{Form: jail.CommandExec, Args: []string{"old-cmd"}},
		User:       "root",
	}
	instructions := []Instruction{
		{Kind: "FROM", Line: 1, Args: []string{"freebsd:14.5-RELEASE"}},
		{Kind: "ENV", Line: 2, Args: []string{"OVERRIDE=new", "ADDED=2"}},
		{Kind: "EXPOSE", Line: 3, Args: []string{"80/tcp", "443/tcp", "80/tcp"}},
		{Kind: "LABEL", Line: 4, Args: []string{"base=", "extra=value"}},
		{Kind: "ENTRYPOINT", Line: 5, Form: CommandExec, Args: []string{"/new"}},
	}
	config, err := Compose(base, instructions)
	if err != nil {
		t.Fatalf("Compose error: %v", err)
	}
	if base.Env["OVERRIDE"] != "old" || len(base.Expose) != 1 || base.Cmd == nil {
		t.Errorf("Compose mutated base: %+v", base)
	}
	if config.Env["BASE"] != "1" || config.Env["OVERRIDE"] != "new" || config.Env["ADDED"] != "2" {
		t.Errorf("Env = %+v", config.Env)
	}
	if !reflect.DeepEqual(config.Expose, []string{"80/tcp", "443/tcp"}) {
		t.Errorf("Expose = %v", config.Expose)
	}
	if config.Labels["base"] != "" || config.Labels["extra"] != "value" {
		t.Errorf("Labels = %+v", config.Labels)
	}
	if config.Cmd != nil {
		t.Errorf("child ENTRYPOINT did not reset inherited CMD: %+v", config.Cmd)
	}
	if config.WorkDir != "/base" || config.User != "root" {
		t.Errorf("inherited metadata = %+v", config)
	}

	both := []Instruction{
		{Kind: "CMD", Line: 2, Form: CommandExec, Args: []string{"first"}},
		{Kind: "ENTRYPOINT", Line: 3, Form: CommandExec, Args: []string{"/new"}},
		{Kind: "CMD", Line: 4, Form: CommandShell, Command: "second"},
	}
	config, err = Compose(base, both)
	if err != nil {
		t.Fatalf("Compose both error: %v", err)
	}
	if config.Entrypoint == nil || config.Entrypoint.Args[0] != "/new" ||
		config.Cmd == nil || config.Cmd.Form != jail.CommandShell || config.Cmd.Command != "second" {
		t.Errorf("child commands = %+v / %+v", config.Entrypoint, config.Cmd)
	}

	baseOnly := []Instruction{{Kind: "CMD", Line: 2, Form: CommandExec, Args: []string{"new-cmd"}}}
	config, err = Compose(base, baseOnly)
	if err != nil {
		t.Fatalf("Compose base only error: %v", err)
	}
	if config.Entrypoint == nil || config.Cmd == nil || config.Cmd.Args[0] != "new-cmd" {
		t.Errorf("inherited entrypoint with replaced cmd = %+v / %+v", config.Entrypoint, config.Cmd)
	}
}

func TestComposeUsersWithDatabases(t *testing.T) {
	passwd := []byte("root:x:0:0:root:/root:/bin/sh\nalice:x:1000:1001:Alice:/home/alice:/bin/sh\n")
	group := []byte("wheel:x:0:root\nstaff:x:1000:\n")
	base := jail.ImageConfig{User: "alice:staff", UserID: intPtrValue(1000), GroupID: intPtrValue(1000)}
	named := []Instruction{{Kind: "USER", Line: 2, Args: []string{"alice"}}}
	config, err := Compose(base, named)
	if err != nil {
		t.Fatalf("Compose named error: %v", err)
	}
	if config.User != "alice" || config.UserID != nil || config.GroupID != nil {
		t.Errorf("unresolved named USER = %+v", config)
	}
	config, err = ComposeWithDatabases(base, named, passwd, group)
	if err != nil {
		t.Fatalf("ComposeWithDatabases error: %v", err)
	}
	if config.User != "alice" || config.UserID == nil || config.GroupID == nil ||
		*config.UserID != 1000 || *config.GroupID != 1001 {
		t.Errorf("resolved named USER = %+v", config)
	}
	numericGroup := []Instruction{{Kind: "USER", Line: 2, Args: []string{"1234:staff"}}}
	config, err = Compose(jail.ImageConfig{}, numericGroup)
	if err != nil {
		t.Fatalf("Compose numeric user named group error: %v", err)
	}
	if config.UserID != nil || config.GroupID != nil {
		t.Errorf("unresolved numeric/named USER = %+v", config)
	}
	config, err = ComposeWithDatabases(jail.ImageConfig{}, numericGroup, nil, group)
	if err != nil || *config.UserID != 1234 || *config.GroupID != 1000 {
		t.Errorf("resolved numeric/named USER = %+v, %v", config, err)
	}
	unknown := []Instruction{{Kind: "USER", Line: 2, Args: []string{"bob"}}}
	if _, err := ComposeWithDatabases(jail.ImageConfig{}, unknown, passwd, group); err == nil ||
		!strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), "unknown image user") {
		t.Errorf("unknown user error = %v", err)
	}
	if _, err := ComposeWithDatabases(jail.ImageConfig{}, unknown, []byte("short"), nil); err == nil ||
		!strings.Contains(err.Error(), "line 2") {
		t.Errorf("malformed database error = %v", err)
	}
	invalid := []Instruction{{Kind: "USER", Line: 2, Args: []string{"bad/name"}}}
	if _, err := Compose(jail.ImageConfig{}, invalid); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("invalid user error = %v", err)
	}
}

func TestComposeInstructionErrors(t *testing.T) {
	cases := []struct {
		name         string
		instructions []Instruction
		want         string
	}{
		{name: "ENV no args", instructions: []Instruction{{Kind: "ENV", Line: 2}}, want: "key/value"},
		{
			name:         "ENV no equals",
			instructions: []Instruction{{Kind: "ENV", Line: 2, Args: []string{"A"}}},
			want:         "KEY=value",
		},
		{
			name:         "ENV empty key",
			instructions: []Instruction{{Kind: "ENV", Line: 2, Args: []string{"=x"}}},
			want:         "KEY=value",
		},
		{name: "LABEL no args", instructions: []Instruction{{Kind: "LABEL", Line: 2}}, want: "key/value"},
		{name: "WORKDIR args", instructions: []Instruction{{Kind: "WORKDIR", Line: 2}}, want: "one resolved path"},
		{name: "USER args", instructions: []Instruction{{Kind: "USER", Line: 2}}, want: "one user"},
		{name: "SHELL empty", instructions: []Instruction{{Kind: "SHELL", Line: 2}}, want: "non-empty JSON array"},
		{name: "MAINTAINER args", instructions: []Instruction{{Kind: "MAINTAINER", Line: 2}}, want: "author string"},
		{name: "ENTRYPOINT no form", instructions: []Instruction{{Kind: "ENTRYPOINT", Line: 2}}, want: "exec or shell"},
		{
			name:         "ENTRYPOINT empty exec",
			instructions: []Instruction{{Kind: "ENTRYPOINT", Line: 2, Form: CommandExec}},
			want:         "exec form",
		},
		{
			name:         "CMD empty shell",
			instructions: []Instruction{{Kind: "CMD", Line: 2, Form: CommandShell}},
			want:         "shell form",
		},
		{
			name:         "STOPSIGNAL args",
			instructions: []Instruction{{Kind: "STOPSIGNAL", Line: 2}},
			want:         "one normalized signal",
		},
		{
			name:         "HEALTHCHECK missing",
			instructions: []Instruction{{Kind: "HEALTHCHECK", Line: 2}},
			want:         "normalized active or cleared",
		},
		{name: "HEALTHCHECK both", instructions: []Instruction{{Kind: "HEALTHCHECK", Line: 2,
			Healthcheck:        &jail.Healthcheck{Form: jail.CommandShell, Command: "check", Interval: "30s", Timeout: "30s"},
			HealthcheckCleared: true}}, want: "normalized active or cleared"},
		{name: "unknown", instructions: []Instruction{{Kind: "MYSTERY", Line: 2}}, want: "unknown metadata"},
		{
			name:         "invalid env key",
			instructions: []Instruction{{Kind: "ENV", Line: 2, Args: []string{"1BAD=x"}}},
			want:         "invalid environment",
		},
		{
			name:         "invalid workdir",
			instructions: []Instruction{{Kind: "WORKDIR", Line: 2, Args: []string{"relative"}}},
			want:         "workdir",
		},
		{name: "invalid shell", instructions: []Instruction{{Kind: "SHELL", Line: 2, Args: []string{""}}}, want: "shell"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := Compose(jail.ImageConfig{}, testCase.instructions); err == nil ||
				!strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("Compose error = %v, want %q", err, testCase.want)
			}
		})
	}
}

func TestEffectiveCommandMatrix(t *testing.T) {
	exec := func(args ...string) *jail.CommandSpec {
		return &jail.CommandSpec{Form: jail.CommandExec, Args: args}
	}
	shell := func(text string) *jail.CommandSpec {
		return &jail.CommandSpec{Form: jail.CommandShell, Command: text}
	}
	cases := []struct {
		name    string
		config  jail.ImageConfig
		args    []string
		want    []string
		wantErr bool
	}{
		{name: "none none no args", config: jail.ImageConfig{}, wantErr: true},
		{
			name:   "none none runtime args",
			config: jail.ImageConfig{},
			args:   []string{"echo", "hi"},
			want:   []string{"echo", "hi"},
		},
		{name: "none exec cmd", config: jail.ImageConfig{Cmd: exec("cmd", "p1")}, want: []string{"cmd", "p1"}},
		{
			name:   "none exec cmd runtime args",
			config: jail.ImageConfig{Cmd: exec("cmd", "p1")},
			args:   []string{"runtime"},
			want:   []string{"runtime"},
		},
		{name: "none shell cmd", config: jail.ImageConfig{Cmd: shell("cmd p1")}, want: []string{"/bin/sh", "-c", "cmd p1"}},
		{
			name:   "none shell cmd runtime args",
			config: jail.ImageConfig{Cmd: shell("cmd p1")},
			args:   []string{"runtime"},
			want:   []string{"runtime"},
		},
		{
			name:   "exec entry no cmd",
			config: jail.ImageConfig{Entrypoint: exec("entry", "p1")},
			want:   []string{"entry", "p1"},
		},
		{
			name:   "exec entry runtime args",
			config: jail.ImageConfig{Entrypoint: exec("entry", "p1")},
			args:   []string{"runtime"},
			want:   []string{"entry", "p1", "runtime"},
		},
		{
			name:   "exec entry exec cmd",
			config: jail.ImageConfig{Entrypoint: exec("entry", "p1"), Cmd: exec("cmd", "p2")},
			want:   []string{"entry", "p1", "cmd", "p2"},
		},
		{
			name:   "exec entry exec cmd runtime",
			config: jail.ImageConfig{Entrypoint: exec("entry", "p1"), Cmd: exec("cmd", "p2")},
			args:   []string{"runtime"},
			want:   []string{"entry", "p1", "runtime"},
		},
		{
			name:   "exec entry shell cmd",
			config: jail.ImageConfig{Entrypoint: exec("entry", "p1"), Cmd: shell("cmd p2")},
			want:   []string{"entry", "p1", "/bin/sh", "-c", "cmd p2"},
		},
		{
			name: "custom shell for shell cmd",
			config: jail.ImageConfig{
				Shell: []string{"/bin/bash", "-o", "pipefail", "-c"},
				Cmd:   shell("cmd p1"),
			},
			want: []string{"/bin/bash", "-o", "pipefail", "-c", "cmd p1"},
		},
		{
			name: "custom shell ignored by exec cmd",
			config: jail.ImageConfig{
				Shell: []string{"/bin/bash", "-c"},
				Cmd:   exec("cmd", "p1"),
			},
			want: []string{"cmd", "p1"},
		},
		{
			name: "shell entry ignores cmd and args",
			config: jail.ImageConfig{
				Shell:      []string{"/bin/bash", "-c"},
				Entrypoint: shell("entry p1"),
				Cmd:        exec("cmd", "p1"),
			},
			args: []string{"runtime"},
			want: []string{"/bin/bash", "-c", "entry p1"},
		},
		{
			name: "default shell entry",
			config: jail.ImageConfig{
				Entrypoint: shell("entry p1"),
				Cmd:        exec("cmd"),
			},
			want: []string{"/bin/sh", "-c", "entry p1"},
		},
		{
			name:    "invalid config",
			config:  jail.ImageConfig{Env: map[string]string{"1BAD": "x"}},
			wantErr: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := EffectiveCommand(testCase.config, testCase.args)
			if testCase.wantErr {
				if testCase.name == "none none no args" && !errors.Is(err, ErrNoCommand) {
					t.Errorf("EffectiveCommand error = %v, want ErrNoCommand", err)
				}
				if testCase.name == "invalid config" && (err == nil || errors.Is(err, ErrNoCommand)) {
					t.Errorf("EffectiveCommand config error = %v", err)
				}
				if err == nil {
					t.Fatal("EffectiveCommand returned no error")
				}
				return
			}
			if err != nil {
				t.Fatalf("EffectiveCommand error: %v", err)
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("EffectiveCommand = %v, want %v", got, testCase.want)
			}
		})
	}
}

func intPtrValue(value int) *int { return &value }

package jail

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func intPtr(value int) *int { return &value }

func TestWrapCommandWithoutMetadata(t *testing.T) {
	command := []string{"/bin/echo", "hello"}
	got, err := WrapCommand(command, LaunchOptions{})
	if err != nil {
		t.Fatalf("WrapCommand error: %v", err)
	}
	if !reflect.DeepEqual(got, command) {
		t.Errorf("WrapCommand = %v, want %v", got, command)
	}
	got[0] = "/bin/true"
	if command[0] != "/bin/echo" {
		t.Error("WrapCommand shared the command slice")
	}
	if _, err := WrapCommand(nil, LaunchOptions{}); !errors.Is(err, ErrInvalidParams) {
		t.Errorf("empty command error = %v", err)
	}
	if _, err := WrapCommand([]string{"/bin/echo", "a\nb"}, LaunchOptions{}); !errors.Is(err, ErrInvalidParams) {
		t.Errorf("control argument error = %v", err)
	}
}

func TestWrapCommandAppliesMetadataDeterministically(t *testing.T) {
	script := strings.TrimSpace(execScriptTemplate)
	cases := []struct {
		name    string
		command []string
		options LaunchOptions
		want    []string
	}{
		{
			name:    "environment sorted",
			command: []string{"/bin/echo", "hi"},
			options: LaunchOptions{Env: map[string]string{"B": "two", "A": "1"}},
			want:    []string{"/usr/bin/env", "A=1", "B=two", "/bin/echo", "hi"},
		},
		{
			name:    "root workdir",
			command: []string{"/bin/echo", "hi"},
			options: LaunchOptions{WorkDir: "/app"},
			want:    []string{"/bin/sh", "-c", script, "harry-potter", "/app", "/bin/echo", "hi"},
		},
		{
			name:    "root slash workdir is default",
			command: []string{"/bin/echo", "hi"},
			options: LaunchOptions{WorkDir: "/", UserID: intPtr(0), GroupID: intPtr(0)},
			want:    []string{"/bin/echo", "hi"},
		},
		{
			name:    "numeric user without workdir",
			command: []string{"/bin/echo", "hi"},
			options: LaunchOptions{UserID: intPtr(1000), GroupID: intPtr(1001)},
			want:    []string{"/usr/sbin/chroot", "-u", "1000", "-g", "1001", "/", "/bin/echo", "hi"},
		},
		{
			name:    "numeric user with environment and workdir",
			command: []string{"/bin/echo", "hi"},
			options: LaunchOptions{
				Env:     map[string]string{"HOME": "/home/app"},
				WorkDir: "/work",
				UserID:  intPtr(1000),
				GroupID: intPtr(1001),
			},
			want: []string{
				"/usr/bin/env", "HOME=/home/app",
				"/usr/sbin/chroot", "-u", "1000", "-g", "1001", "/",
				"/bin/sh", "-c", script, "harry-potter", "/work", "/bin/echo", "hi",
			},
		},
		{
			name:    "root user with environment and workdir",
			command: []string{"/bin/echo", "hi"},
			options: LaunchOptions{
				Env:     map[string]string{"A": "1"},
				WorkDir: "/work",
				UserID:  intPtr(0),
				GroupID: intPtr(0),
			},
			want: []string{
				"/usr/bin/env", "A=1",
				"/bin/sh", "-c", script, "harry-potter", "/work", "/bin/echo", "hi",
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := WrapCommand(testCase.command, testCase.options)
			if err != nil {
				t.Fatalf("WrapCommand error: %v", err)
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("WrapCommand = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestWrapCommandRejectsUnsafeMetadata(t *testing.T) {
	cases := []struct {
		name    string
		options LaunchOptions
	}{
		{name: "invalid env key", options: LaunchOptions{Env: map[string]string{"1BAD": "x"}}},
		{name: "env control value", options: LaunchOptions{Env: map[string]string{"A": "bad\nvalue"}}},
		{name: "relative workdir", options: LaunchOptions{WorkDir: "app"}},
		{name: "unclean workdir", options: LaunchOptions{WorkDir: "/app/../x"}},
		{name: "workdir control", options: LaunchOptions{WorkDir: "/app\nx"}},
		{name: "user without group", options: LaunchOptions{UserID: intPtr(1000)}},
		{name: "negative user id", options: LaunchOptions{UserID: intPtr(-1), GroupID: intPtr(1000)}},
		{name: "oversized group id", options: LaunchOptions{UserID: intPtr(1000), GroupID: intPtr(int(uint64(1) << 32))}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := WrapCommand([]string{"/bin/echo"}, testCase.options); !errors.Is(err, ErrInvalidParams) {
				t.Fatalf("WrapCommand error = %v, want ErrInvalidParams", err)
			}
		})
	}
}

func TestRenderStartScriptWithMetadata(t *testing.T) {
	script, err := RenderStartScriptWith([]string{"/app/server", "--port", "8080"}, LaunchOptions{
		Env:     map[string]string{"MODE": "prod", "QUOTE": "a'b"},
		WorkDir: "/app",
		UserID:  intPtr(1001),
		GroupID: intPtr(1002),
	})
	if err != nil {
		t.Fatalf("RenderStartScriptWith error: %v", err)
	}
	text := string(script)
	for _, want := range []string{
		"/usr/bin/env", "MODE=prod", "QUOTE=a", "/usr/sbin/chroot",
		"-u", "1001", "-g", "1002", "/bin/sh", "'harry-potter'", "/app",
		"/app/server", "rm -f /.harry-potter-exit",
		"echo \"$status\" > /.harry-potter-exit",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("script missing %q:\n%s", want, text)
		}
	}
	if _, err := RenderStartScriptWith([]string{"/bin/echo", "bad\narg"}, LaunchOptions{}); !errors.Is(err, ErrInvalidParams) {
		t.Errorf("RenderStartScriptWith control error = %v", err)
	}
	defaultScript, err := RenderStartScriptWith(nil, LaunchOptions{})
	if err != nil || !strings.Contains(string(defaultScript), "'/bin/sh'") {
		t.Errorf("default script = %q, %v", defaultScript, err)
	}
}

func TestParamsLaunchCopiesMetadata(t *testing.T) {
	params := Params{
		Env:     map[string]string{"A": "1"},
		WorkDir: "/app",
		UserID:  intPtr(1000),
		GroupID: intPtr(1001),
	}
	launch := params.Launch()
	launch.Env["A"] = "changed"
	*launch.UserID = 5
	*launch.GroupID = 6
	if params.Env["A"] != "1" || params.WorkDir != "/app" || *params.UserID != 1000 || *params.GroupID != 1001 {
		t.Errorf("Launch shared mutable metadata: %+v", params)
	}
	empty := Params{}.Launch()
	if empty.Env != nil || empty.WorkDir != "" || empty.UserID != nil || empty.GroupID != nil {
		t.Errorf("empty Launch = %+v", empty)
	}
}

func TestRenderConfigValidatesLaunchMetadata(t *testing.T) {
	cases := []func(*Params){
		func(p *Params) { p.Env = map[string]string{"1BAD": "x"} },
		func(p *Params) { p.WorkDir = "relative" },
		func(p *Params) { p.UserID = intPtr(1000) },
	}
	for _, mutate := range cases {
		params := validJailParams(t)
		mutate(&params)
		if _, err := RenderConfig(params); !errors.Is(err, ErrInvalidParams) {
			t.Errorf("RenderConfig error = %v, want ErrInvalidParams", err)
		}
	}
	params := validJailParams(t)
	params.Env = map[string]string{"MODE": "prod"}
	params.WorkDir = "/app"
	params.UserID = intPtr(1000)
	params.GroupID = intPtr(1001)
	if _, err := RenderConfig(params); err != nil {
		t.Errorf("RenderConfig with metadata error: %v", err)
	}
}

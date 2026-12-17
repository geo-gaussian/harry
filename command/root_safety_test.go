package command

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestRootPreRunRefusesMutatingCommandsWithoutRoot(t *testing.T) {
	resetRootState(t)
	isRoot = func() bool { return false }

	for _, name := range []string{"build", "host-setup", "pull", "run", "exec", "stop", "rm", "rmi"} {
		cmd := &cobra.Command{Use: name}
		err := rootPreRun(cmd, nil)
		if !errors.Is(err, ErrRootRequired) {
			t.Errorf("%s: rootPreRun error = %v, want ErrRootRequired", name, err)
		}
		if err == nil || !strings.Contains(err.Error(), "requires root") {
			t.Errorf("%s: error does not explain the privilege requirement: %v", name, err)
		}
	}
}

func TestRootPreRunAllowsReadOnlyCommandsWithoutRoot(t *testing.T) {
	resetRootState(t)
	isRoot = func() bool { return false }

	for _, name := range []string{"ps", "images", "version", "ls"} {
		if err := rootPreRun(&cobra.Command{Use: name}, nil); err != nil {
			t.Errorf("%s: rootPreRun error = %v, want nil", name, err)
		}
	}
}

func TestRootPreRunAllowsRoot(t *testing.T) {
	resetRootState(t)
	isRoot = func() bool { return true }

	if err := rootPreRun(&cobra.Command{Use: "run"}, nil); err != nil {
		t.Fatalf("rootPreRun error: %v", err)
	}
}

func TestRootPreRunReturnsConfigError(t *testing.T) {
	resetRootState(t)
	isRoot = func() bool { return true }
	initErr = errors.New("config")

	if err := rootPreRun(&cobra.Command{Use: "run"}, nil); !errors.Is(err, initErr) {
		t.Fatalf("rootPreRun error = %v, want the config error", err)
	}
}

func TestInitConfigReportsAMalformedExplicitFile(t *testing.T) {
	resetRootState(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("bad: [\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	configFile = path

	initConfig()

	if initErr == nil {
		t.Fatal("initConfig accepted malformed YAML")
	}
	if !strings.Contains(initErr.Error(), path) {
		t.Errorf("error %q does not name %s", initErr, path)
	}
}

func TestInitConfigReportsAMissingExplicitFile(t *testing.T) {
	resetRootState(t)
	path := filepath.Join(t.TempDir(), "missing.yaml")
	configFile = path

	initConfig()

	if initErr == nil {
		t.Fatal("initConfig accepted a missing explicit file")
	}
	if !strings.Contains(initErr.Error(), path) {
		t.Errorf("error %q does not name %s", initErr, path)
	}
}

func TestInitConfigReportsADefaultConfigFailure(t *testing.T) {
	resetRootState(t)
	home := t.TempDir()
	configDir := filepath.Join(home, ".harry-potter")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("bad: [\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("HOME", home)

	initConfig()

	if initErr == nil {
		t.Fatal("initConfig accepted a malformed default file")
	}
	if !strings.Contains(initErr.Error(), "reading configuration") {
		t.Errorf("error %q does not explain the configuration failure", initErr)
	}
}

func TestInitConfigReportsAConfigLoadFailure(t *testing.T) {
	resetRootState(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("zfs:\n  enabled: not-a-boolean\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	configFile = path

	initConfig()

	if initErr == nil {
		t.Fatal("initConfig accepted an invalid configuration")
	}
	if !strings.Contains(initErr.Error(), "decoding configuration") {
		t.Errorf("error %q does not explain the decoding failure", initErr)
	}
}

func TestInitConfigReportsAHomeFailure(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", "")

	initConfig()

	if initErr == nil {
		t.Fatal("initConfig accepted a missing home directory")
	}
	if !strings.Contains(initErr.Error(), "home directory") {
		t.Errorf("error %q does not explain the home failure", initErr)
	}
}

func TestRedactSecrets(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "URL userinfo and query token",
			in:   "fetch https://user:pass@example.com/base.txz?token=abc failed",
			want: "fetch https://***@example.com/base.txz?token=*** failed",
		},
		{name: "password pair", in: "password=hunter2", want: "password=***"},
		{name: "token pair", in: "token: abc, other", want: "token=***, other"},
		{name: "api key pair", in: "api_key=abc", want: "api_key=***"},
		{name: "nothing secret", in: "no secrets here", want: "no secrets here"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := redactSecrets(testCase.in); got != testCase.want {
				t.Errorf("redactSecrets(%q) = %q, want %q", testCase.in, got, testCase.want)
			}
		})
	}
}

func TestExecuteRedactsSecrets(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", t.TempDir())
	exitCode := 0
	exitProcess = func(code int) { exitCode = code }
	stderr := &bytes.Buffer{}
	rootCommand = &cobra.Command{
		Use:           "hp",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("fetch https://user:pass@example.com/base.txz?token=abc failed")
		},
	}
	rootCommand.SetErr(stderr)
	os.Args = []string{"hp"}

	Execute()

	if exitCode != 1 {
		t.Errorf("exitProcess code = %d, want 1", exitCode)
	}
	output := stderr.String()
	if strings.Contains(output, "user:pass") || strings.Contains(output, "token=abc") {
		t.Errorf("error leaked a secret: %q", output)
	}
	if !strings.Contains(output, "https://***@example.com/base.txz?token=***") {
		t.Errorf("error did not keep the redacted context: %q", output)
	}
}

func TestExecuteRefusesMutatingCommandsWithoutRoot(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", t.TempDir())
	isRoot = func() bool { return false }
	exitCode := 0
	exitProcess = func(code int) { exitCode = code }
	stderr := &bytes.Buffer{}
	rootCommand.SetErr(stderr)
	os.Args = []string{"hp", "run", "freebsd:14.5-RELEASE"}

	Execute()

	if exitCode != 1 {
		t.Errorf("exitProcess code = %d, want 1", exitCode)
	}
	if !strings.Contains(stderr.String(), "requires root") {
		t.Errorf("error %q does not explain the privilege requirement", stderr.String())
	}
}

func TestExecuteAllowsReadOnlyCommandsWithoutRoot(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", t.TempDir())
	isRoot = func() bool { return false }
	exitProcess = func(code int) {
		t.Fatalf("exitProcess called with %d for a read-only command", code)
	}
	rootCommand.SetOut(&bytes.Buffer{})
	rootCommand.SetErr(&bytes.Buffer{})
	os.Args = []string{"hp", "version"}

	Execute()
}

func TestExecuteRedactsConfigErrors(t *testing.T) {
	resetRootState(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("bad: [\npassword: hunter2\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	configFile = path
	exitCode := 0
	exitProcess = func(code int) { exitCode = code }
	stderr := &bytes.Buffer{}
	rootCommand.SetErr(stderr)
	os.Args = []string{"hp", "version"}

	Execute()

	if exitCode != 1 {
		t.Errorf("exitProcess code = %d, want 1", exitCode)
	}
	if !strings.Contains(stderr.String(), "reading configuration") {
		t.Errorf("error %q does not explain the configuration failure", stderr.String())
	}
	if strings.Contains(stderr.String(), "hunter2") {
		t.Errorf("error leaked a config secret: %q", stderr.String())
	}
}

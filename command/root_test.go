package command

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// ── shared test helpers ───────────────────────────────────────────────────────

func hasSubcommand(parent *cobra.Command, name string) bool {
	for _, sub := range parent.Commands() {
		if sub.Name() == name {
			return true
		}
	}
	return false
}

func hasFlag(target *cobra.Command, name string) bool {
	return target.Flags().Lookup(name) != nil
}

func hasPersistentFlag(target *cobra.Command, name string) bool {
	return target.PersistentFlags().Lookup(name) != nil
}

func hasAlias(target *cobra.Command, alias string) bool {
	for _, a := range target.Aliases {
		if a == alias {
			return true
		}
	}
	return false
}

// ── tests ─────────────────────────────────────────────────────────────────────

func TestNotImplemented(t *testing.T) {
	sentinel := &cobra.Command{Use: "sentinel"}
	err := notImplemented(sentinel, nil)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "not yet implemented") {
		t.Errorf("error %q missing phrase 'not yet implemented'", err.Error())
	}
	if !strings.Contains(err.Error(), "sentinel") {
		t.Errorf("error %q missing the command name 'sentinel'", err.Error())
	}
}

func TestBinaryName(t *testing.T) {
	if binaryName() == "" {
		t.Error("binaryName() returned an empty string")
	}
}

func TestRootCommandReturnsTheCommandTree(t *testing.T) {
	if RootCommand() != rootCommand {
		t.Error("RootCommand() did not return rootCommand")
	}
}

func TestRootCommandPersistentFlags(t *testing.T) {
	for _, flag := range []string{"config", "verbose"} {
		if !hasPersistentFlag(rootCommand, flag) {
			t.Errorf("persistent flag --%s not registered on rootCommand", flag)
		}
	}
	configFlag := rootCommand.PersistentFlags().Lookup("config")
	if configFlag == nil || configFlag.Usage != "config file (default: $HOME/.harry/config.yaml)" {
		t.Errorf("config flag usage = %q", configFlag.Usage)
	}
}

func TestRootCommandManagementSubcommands(t *testing.T) {
	for _, name := range []string{"jail", "image", "network", "volume", "system", "version"} {
		if !hasSubcommand(rootCommand, name) {
			t.Errorf("management subcommand %q not found on rootCommand", name)
		}
	}
}

// resetRootState restores the package-level command state after a test that
// replaces rootCommand, configFile or exitProcess.
func resetRootState(t *testing.T) {
	t.Helper()

	oldConfigFile := configFile
	oldRootCommand := rootCommand
	oldArgs := os.Args
	oldExitProcess := exitProcess
	oldInitErr := initErr
	oldIsRoot := isRoot
	t.Cleanup(func() {
		configFile = oldConfigFile
		rootCommand = oldRootCommand
		os.Args = oldArgs
		exitProcess = oldExitProcess
		initErr = oldInitErr
		isRoot = oldIsRoot
		rootCommand.SetOut(nil)
		rootCommand.SetErr(nil)
		viper.Reset()
	})

	viper.Reset()
	configFile = ""
	initErr = nil
	isRoot = runningAsRoot
}

func TestInitConfigWithExplicitFile(t *testing.T) {
	resetRootState(t)

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("paths:\n  state: /tmp/hp\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	configFile = path

	initConfig()

	if got := viper.ConfigFileUsed(); got != path {
		t.Errorf("viper.ConfigFileUsed() = %q, want %q", got, path)
	}
}

func TestInitConfigWithHomeDirectory(t *testing.T) {
	resetRootState(t)

	home := t.TempDir()
	configDir := filepath.Join(home, ".harry")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	path := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(path, []byte("paths:\n  state: /tmp/hp\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("HOME", home)

	initConfig()

	if got := viper.ConfigFileUsed(); got != path {
		t.Errorf("viper.ConfigFileUsed() = %q, want %q", got, path)
	}
}

func TestExecuteReturnsOnSuccess(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", t.TempDir())

	exitProcess = func(int) {
		t.Fatal("exitProcess called for a successful command")
	}
	rootCommand = &cobra.Command{
		Use: "hp",
		Run: func(*cobra.Command, []string) {},
	}
	os.Args = []string{"hp"}

	Execute()
}

func TestExecuteExitsOnFailure(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", t.TempDir())

	exitCode := 0
	exitProcess = func(code int) {
		exitCode = code
	}
	rootCommand = &cobra.Command{
		Use:           "hp",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("boom")
		},
	}
	os.Args = []string{"hp"}

	Execute()

	if exitCode != 1 {
		t.Errorf("exitProcess code = %d, want 1", exitCode)
	}
}

func TestExecuteUsesExitCode(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", t.TempDir())

	exitCode := 0
	exitProcess = func(code int) {
		exitCode = code
	}
	rootCommand = &cobra.Command{
		Use:           "hp",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(*cobra.Command, []string) error {
			return &exitStatusError{code: 7}
		},
	}
	os.Args = []string{"hp"}

	Execute()

	if exitCode != 7 {
		t.Errorf("exitProcess code = %d, want 7", exitCode)
	}
}

func TestRootPreRunAllowsMutatingCommandsWithoutRoot(t *testing.T) {
	resetRootState(t)
	isRoot = func() bool { return false }

	for _, name := range []string{
		"build", "create", "host-setup", "pull", "run", "start", "restart", "rename", "pause",
		"unpause", "kill", "cp", "attach", "exec", "stop", "prune", "rm", "rmi", "tag",
	} {
		if err := rootPreRun(&cobra.Command{Use: name}, nil); err != nil {
			t.Errorf("%s: rootPreRun error = %v, want nil", name, err)
		}
	}
}

func TestRootPreRunAllowsReadOnlyCommandsWithoutRoot(t *testing.T) {
	resetRootState(t)
	isRoot = func() bool { return false }

	for _, name := range []string{"ps", "images", "version", "ls", "history", "top"} {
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
	configDir := filepath.Join(home, ".harry")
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
		{name: "credential and environment",
			in:   "Authorization: Bearer abc env=PROFILE=prod client_secret=xyz",
			want: "Authorization=*** env=*** client_secret=***"},
		{name: "secret query",
			in:   "https://example.test/x?client_secret=abc",
			want: "https://example.test/x?client_secret=***"},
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

func TestExecuteMutatingCommandFailsClosedThroughHandlerWithoutRoot(t *testing.T) {
	resetRootState(t)
	t.Setenv("HOME", t.TempDir())
	isRoot = func() bool { return false }
	exitCode := 0
	exitProcess = func(code int) { exitCode = code }
	stderr := &bytes.Buffer{}
	rootCommand = &cobra.Command{
		Use:               "hp",
		PersistentPreRunE: rootPreRun,
		SilenceErrors:     true,
		SilenceUsage:      true,
		RunE: func(*cobra.Command, []string) error {
			return helper.ErrHelperUnavailable
		},
	}
	rootCommand.SetErr(stderr)
	os.Args = []string{"hp", "run", "freebsd:14.5-RELEASE"}

	Execute()

	if exitCode != 1 {
		t.Errorf("exitProcess code = %d, want 1", exitCode)
	}
	if !strings.Contains(stderr.String(), "helper is unavailable") {
		t.Errorf("error %q does not report helper availability", stderr.String())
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

type stubReconciler struct {
	records []jail.Jail
	err     error
	calls   int
}

func (s *stubReconciler) Reconcile(context.Context) ([]jail.Jail, error) {
	s.calls++
	return append([]jail.Jail(nil), s.records...), s.err
}

type sequenceReconciler struct {
	calls  int
	failAt int
	err    error
}

func (s *sequenceReconciler) Reconcile(context.Context) ([]jail.Jail, error) {
	s.calls++
	if s.calls == s.failAt {
		return nil, s.err
	}
	return nil, nil
}

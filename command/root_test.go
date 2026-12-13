package command

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestRootCommandPersistentFlags(t *testing.T) {
	for _, flag := range []string{"config", "verbose"} {
		if !hasPersistentFlag(rootCommand, flag) {
			t.Errorf("persistent flag --%s not registered on rootCommand", flag)
		}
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
	if err := os.WriteFile(path, []byte("data_dir: /tmp/hp\n"), 0o600); err != nil {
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
	configDir := filepath.Join(home, ".harry-potter")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	path := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(path, []byte("data_dir: /tmp/hp\n"), 0o600); err != nil {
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

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func TestDefaultConfigDir(t *testing.T) {
	if DefaultConfigDir == "" {
		t.Error("DefaultConfigDir must not be empty")
	}
}

func TestCleanBreakDefaults(t *testing.T) {
	cases := map[string]struct{ got, want string }{
		"DefaultConfigDir":   {DefaultConfigDir, ".harry"},
		"DefaultDataDir":     {DefaultDataDir, "/var/db/harry"},
		"DefaultLogDir":      {DefaultLogDir, "/var/log/harry"},
		"DefaultTemplateDir": {DefaultTemplateDir, "/var/db/harry/templates"},
		"DefaultZFSDataset":  {DefaultZFSDataset, "zroot/harry"},
		"EnvPrefix":          {EnvPrefix, "HARRY"},
	}
	for name, testCase := range cases {
		if testCase.got != testCase.want {
			t.Errorf("%s = %q, want %q", name, testCase.got, testCase.want)
		}
	}
}

func TestDefaultConstants(t *testing.T) {
	cases := map[string]string{
		"DefaultConfigDir":         DefaultConfigDir,
		"DefaultConfigFile":        DefaultConfigFile,
		"DefaultDataDir":           DefaultDataDir,
		"DefaultLogDir":            DefaultLogDir,
		"DefaultTemplateDir":       DefaultTemplateDir,
		"DefaultZFSPool":           DefaultZFSPool,
		"DefaultZFSDataset":        DefaultZFSDataset,
		"DefaultLoopbackInterface": DefaultLoopbackInterface,
		"DefaultLoopbackSubnet":    DefaultLoopbackSubnet,
		"DefaultExternalInterface": DefaultExternalInterface,
		"EnvPrefix":                EnvPrefix,
	}
	for name, value := range cases {
		if value == "" {
			t.Errorf("constant %s must not be empty", name)
		}
	}
}

func TestDefaultReturnsNonNil(t *testing.T) {
	cfg := Default()
	if cfg == nil {
		t.Fatal("Default() returned nil")
	}
}

func TestDefaultValues(t *testing.T) {
	cfg := Default()
	if cfg.DataDir != DefaultDataDir {
		t.Errorf("Default().DataDir = %q, want %q", cfg.DataDir, DefaultDataDir)
	}
	if cfg.LogDir != DefaultLogDir {
		t.Errorf("Default().LogDir = %q, want %q", cfg.LogDir, DefaultLogDir)
	}
	if !cfg.ZFS.Enabled {
		t.Error("Default().ZFS.Enabled should be true")
	}
	if cfg.ZFS.Pool != DefaultZFSPool {
		t.Errorf("Default().ZFS.Pool = %q, want %q", cfg.ZFS.Pool, DefaultZFSPool)
	}
	if cfg.ZFS.Dataset != DefaultZFSDataset {
		t.Errorf("Default().ZFS.Dataset = %q, want %q", cfg.ZFS.Dataset, DefaultZFSDataset)
	}
	if cfg.Network.LoopbackInterface != "lo1" {
		t.Errorf("Default().Network.LoopbackInterface = %q, want %q", cfg.Network.LoopbackInterface, "lo1")
	}
	if cfg.Network.LoopbackSubnet != "10.0.0.0/24" {
		t.Errorf("Default().Network.LoopbackSubnet = %q, want %q", cfg.Network.LoopbackSubnet, "10.0.0.0/24")
	}
	if cfg.Network.ExternalInterface != "em0" {
		t.Errorf("Default().Network.ExternalInterface = %q, want %q", cfg.Network.ExternalInterface, "em0")
	}
	if cfg.Stop.Signal != DefaultStopSignal {
		t.Errorf("Default().Stop.Signal = %q, want %q", cfg.Stop.Signal, DefaultStopSignal)
	}
	if cfg.Stop.TimeoutSeconds != DefaultStopTimeoutSeconds {
		t.Errorf("Default().Stop.TimeoutSeconds = %d, want %d", cfg.Stop.TimeoutSeconds, DefaultStopTimeoutSeconds)
	}
	if cfg.Templates.Mirror == "" {
		t.Error("Default().Templates.Mirror must not be empty")
	}
}

func TestDir(t *testing.T) {
	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() returned error: %v", err)
	}
	if dir == "" {
		t.Fatal("Dir() returned empty string")
	}
	home, _ := os.UserHomeDir()
	want := filepath.Join(home, ".harry")
	if dir != want {
		t.Errorf("Dir() = %q, want %q", dir, want)
	}
}

func TestDirWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")

	if _, err := Dir(); err == nil {
		t.Fatal("Dir() returned no error with an empty HOME")
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(viper.New())
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.DataDir != DefaultDataDir {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, DefaultDataDir)
	}
	if cfg.Network.LoopbackInterface != DefaultLoopbackInterface {
		t.Errorf("LoopbackInterface = %q, want %q", cfg.Network.LoopbackInterface, DefaultLoopbackInterface)
	}
	if cfg.Network.LoopbackSubnet != DefaultLoopbackSubnet {
		t.Errorf("LoopbackSubnet = %q, want %q", cfg.Network.LoopbackSubnet, DefaultLoopbackSubnet)
	}
	if cfg.Network.ExternalInterface != DefaultExternalInterface {
		t.Errorf("ExternalInterface = %q, want %q", cfg.Network.ExternalInterface, DefaultExternalInterface)
	}
	if cfg.Stop.Signal != DefaultStopSignal {
		t.Errorf("Stop.Signal = %q, want %q", cfg.Stop.Signal, DefaultStopSignal)
	}
	if cfg.Stop.TimeoutSeconds != DefaultStopTimeoutSeconds {
		t.Errorf("Stop.TimeoutSeconds = %d, want %d", cfg.Stop.TimeoutSeconds, DefaultStopTimeoutSeconds)
	}
}

func TestLoadReadsTheFile(t *testing.T) {
	v := viper.New()
	readConfigFile(t, v, `
data_dir: /tmp/hp-state
network:
  loopback_interface: lo2
  loopback_subnet: 10.9.0.0/24
  external_interface: em1
`)

	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.DataDir != "/tmp/hp-state" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/tmp/hp-state")
	}
	if cfg.Network.LoopbackInterface != "lo2" {
		t.Errorf("LoopbackInterface = %q, want %q", cfg.Network.LoopbackInterface, "lo2")
	}
	if cfg.Network.LoopbackSubnet != "10.9.0.0/24" {
		t.Errorf("LoopbackSubnet = %q, want %q", cfg.Network.LoopbackSubnet, "10.9.0.0/24")
	}
	if cfg.Network.ExternalInterface != "em1" {
		t.Errorf("ExternalInterface = %q, want %q", cfg.Network.ExternalInterface, "em1")
	}
	if cfg.ZFS.Dataset != DefaultZFSDataset {
		t.Errorf("ZFS.Dataset = %q, want the default %q", cfg.ZFS.Dataset, DefaultZFSDataset)
	}
}

func TestLoadEnvironmentOverridesTheFile(t *testing.T) {
	v := viper.New()
	readConfigFile(t, v, "network:\n  loopback_interface: lo2\n")
	t.Setenv("HARRY_NETWORK_LOOPBACK_INTERFACE", "lo9")

	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.Network.LoopbackInterface != "lo9" {
		t.Errorf("LoopbackInterface = %q, want the environment value %q", cfg.Network.LoopbackInterface, "lo9")
	}
}

func TestLoadFlagOverridesTheEnvironment(t *testing.T) {
	v := viper.New()
	readConfigFile(t, v, "network:\n  loopback_interface: lo2\n")
	t.Setenv("HARRY_NETWORK_LOOPBACK_INTERFACE", "lo9")

	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String("loopback-interface", "", "loopback interface")
	if err := v.BindPFlag("network.loopback_interface", flags.Lookup("loopback-interface")); err != nil {
		t.Fatalf("BindPFlag error: %v", err)
	}
	if err := flags.Set("loopback-interface", "lo7"); err != nil {
		t.Fatalf("setting the flag: %v", err)
	}

	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.Network.LoopbackInterface != "lo7" {
		t.Errorf("LoopbackInterface = %q, want the flag value %q", cfg.Network.LoopbackInterface, "lo7")
	}
}

func TestLoadIgnoresLegacyEnvironmentPrefix(t *testing.T) {
	v := viper.New()
	readConfigFile(t, v, "network:\n  loopback_interface: lo2\n")
	t.Setenv("HARRY_POTTER_NETWORK_LOOPBACK_INTERFACE", "lo9")

	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.Network.LoopbackInterface != "lo2" {
		t.Errorf("LoopbackInterface = %q, want the file value %q", cfg.Network.LoopbackInterface, "lo2")
	}
}

func TestLoadRejectsAnInvalidValue(t *testing.T) {
	v := viper.New()
	readConfigFile(t, v, "zfs:\n  enabled: not-a-boolean\n")

	if _, err := Load(v); err == nil {
		t.Fatal("Load returned no error for an invalid boolean")
	}
}

func readConfigFile(t *testing.T, v *viper.Viper, contents string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		t.Fatalf("read config: %v", err)
	}
}

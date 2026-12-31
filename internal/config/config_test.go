package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func TestDefaultConfigDirAndDir(t *testing.T) {
	if DefaultConfigDir == "" || DefaultConfigFile == "" || EnvPrefix != "HARRY" {
		t.Fatal("default constants must be set")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir, err := Dir()
	if err != nil || dir != filepath.Join(home, ".harry") {
		t.Fatalf("Dir() = %q, %v", dir, err)
	}
	t.Setenv("HOME", "")
	if _, err := Dir(); err == nil {
		t.Fatal("Dir() returned no error with an empty HOME")
	}
}

func TestDefaultValuesAndAliases(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := Default()
	if cfg.Paths.State != filepath.Join(home, ".harry", "state") ||
		cfg.Paths.Log != filepath.Join(home, ".harry", "logs") {
		t.Fatalf("Paths = %+v", cfg.Paths)
	}
	if cfg.DataDir != cfg.Paths.State || cfg.LogDir != cfg.Paths.Log {
		t.Fatalf("aliases DataDir/LogDir = %q/%q", cfg.DataDir, cfg.LogDir)
	}
	if cfg.ZFS.Dataset != DefaultZFSDataset || cfg.Network.Jail.Interface != "lo1" ||
		cfg.Network.Jail.CIDR != "10.0.0.0/24" || cfg.Network.PublishedInterface != "em0" {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.Network.LoopbackInterface != "lo1" || cfg.Network.LoopbackSubnet != "10.0.0.0/24" ||
		cfg.Network.ExternalInterface != "em0" {
		t.Fatalf("network aliases = %+v", cfg.Network)
	}
	if cfg.Stop.Timeout != 10*time.Second || cfg.Stop.TimeoutSeconds != 10 ||
		cfg.Images.Mirror != DefaultImagesMirror || cfg.Templates.Mirror != DefaultImagesMirror {
		t.Fatalf("stop/images = %+v/%+v", cfg.Stop, cfg.Images)
	}

	t.Setenv("HOME", "")
	fallback := Default()
	if fallback.Paths.State != DefaultStatePath || fallback.Paths.Log != DefaultLogPath {
		t.Fatalf("fallback paths = %+v", fallback.Paths)
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg, err := Load(viper.New())
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.ZFS.Dataset != DefaultZFSDataset || cfg.Network.Jail.Interface != "lo1" ||
		cfg.Network.Jail.CIDR != "10.0.0.0/24" || cfg.Network.PublishedInterface != "em0" ||
		cfg.Stop.Timeout != 10*time.Second || cfg.Images.Mirror != DefaultImagesMirror {
		t.Fatalf("Load() = %+v", cfg)
	}
	if cfg.DataDir != cfg.Paths.State || cfg.LogDir != cfg.Paths.Log || cfg.Templates.Dir != "" {
		t.Fatalf("aliases = %+v", cfg)
	}
}

func TestLoadReadsTheFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state := filepath.Join(home, "state")
	logDir := filepath.Join(home, "logs")
	for _, dir := range []string{state, logDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	v := viper.New()
	readConfigFile(t, v, `paths:
  state: `+state+`
  log: `+logDir+`
zfs:
  dataset: tank/harry
network:
  jail:
    interface: lo2
    cidr: 10.9.0.0/24
  published-interface: em1
stop:
  timeout: 2500ms
images:
  mirror: https://mirror.example.org/freebsd
`)
	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Paths.State != state || cfg.Paths.Log != logDir || cfg.ZFS.Dataset != "tank/harry" ||
		cfg.Network.Jail.Interface != "lo2" || cfg.Network.Jail.CIDR != "10.9.0.0/24" ||
		cfg.Network.PublishedInterface != "em1" || cfg.Stop.Timeout != 2500*time.Millisecond ||
		cfg.Images.Mirror != "https://mirror.example.org/freebsd" {
		t.Fatalf("Load() = %+v", cfg)
	}
	if cfg.DataDir != state || cfg.LogDir != logDir || cfg.Network.LoopbackInterface != "lo2" ||
		cfg.Network.LoopbackSubnet != "10.9.0.0/24" || cfg.Network.ExternalInterface != "em1" ||
		cfg.Stop.TimeoutSeconds != 2 || cfg.Templates.Mirror != cfg.Images.Mirror {
		t.Fatalf("aliases = %+v", cfg)
	}
}

func TestLoadPrecedenceAndMissingFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	v := viper.New()
	path := readConfigFile(t, v, "network:\n  jail:\n    interface: lo2\n")
	t.Setenv("HARRY_NETWORK_JAIL_INTERFACE", "lo9")
	t.Setenv("HARRY_PATHS_STATE", "~/state")
	t.Setenv("HARRY_NETWORK_PUBLISHED_INTERFACE", "em9")
	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Network.Jail.Interface != "lo9" || cfg.Network.PublishedInterface != "em9" ||
		cfg.DataDir != filepath.Join(os.Getenv("HOME"), "state") {
		t.Fatalf("env overrides = %+v", cfg)
	}

	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String("jail-interface", "", "jail interface")
	if err := v.BindPFlag("network.jail.interface", flags.Lookup("jail-interface")); err != nil {
		t.Fatal(err)
	}
	if err := flags.Set("jail-interface", "lo7"); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(v)
	if err != nil || cfg.Network.Jail.Interface != "lo7" {
		t.Fatalf("flag override = %+v, %v", cfg, err)
	}

	t.Setenv("HARRY_POTTER_NETWORK_LOOPBACK_INTERFACE", "legacy")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(v); err == nil || !strings.Contains(err.Error(), "reading configuration") {
		t.Fatalf("Load(missing file) = %v", err)
	}
}

func TestStrictConfigYAML(t *testing.T) {
	if err := validateConfigYAML(nil); err != nil {
		t.Fatalf("empty config = %v", err)
	}
	cases := []struct {
		name string
		body string
		want string
	}{
		{"malformed", "bad: [", "decoding configuration"},
		{"not mapping", "- item", "top-level mapping"},
		{"non-string key", "1: value", "keys must be strings"},
		{"legacy key", "data_dir: /tmp", `legacy key "data_dir"`},
		{"unknown key", "mystery: value", `unknown key "mystery"`},
		{"nested unknown", "paths:\n  other: x", `unknown key "paths.other"`},
		{"duplicate", "paths:\n  state: /a\n  state: /b", "duplicate key"},
		{"non-string value", "stop:\n  timeout: 10", "must be a string"},
		{"non-mapping section", "paths: oops", "must be a mapping"},
		{"nested validation", "network:\n  jail:\n    bad: x", "unknown key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateConfigYAML([]byte(tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateConfigYAML() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLoadRejectsUnknownFileKeyAndReadErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	v := viper.New()
	readConfigFile(t, v, "mystery: /tmp/hp\n")
	if _, err := Load(v); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("Load(unknown key) = %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	v = viper.New()
	v.SetConfigFile(path)
	if err := os.WriteFile(path, []byte("paths:\n  state: /tmp/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(v); err == nil || !strings.Contains(err.Error(), "reading configuration") {
		t.Fatalf("Load(read failure) = %v", err)
	}
}

func TestLoadRejectsLegacyKeys(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	v := viper.New()
	v.Set("zfs.enabled", "true")
	if _, err := Load(v); err == nil || !strings.Contains(err.Error(), "legacy key") {
		t.Fatalf("Load(legacy key) = %v", err)
	}
	t.Setenv("HARRY_DATA_DIR", "/tmp/harry")
	if _, err := Load(viper.New()); err == nil || !strings.Contains(err.Error(), "legacy environment variable") {
		t.Fatalf("Load(legacy env) = %v", err)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cases := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{"empty state", "paths.state", "", "paths.state"},
		{"whitespace state", "paths.state", " /tmp/x ", "paths.state"},
		{"control state", "paths.state", "/tmp/\x00x", "paths.state"},
		{"parent state", "paths.state", "/tmp/../x", "paths.state"},
		{"relative state", "paths.state", "relative", "paths.state"},
		{"log whitespace", "paths.log", "", "paths.log"},
		{"empty dataset", "zfs.dataset", "", "zfs.dataset"},
		{"bad dataset start", "zfs.dataset", "/zroot/harry", "zfs.dataset"},
		{"bad dataset name", "zfs.dataset", "zroot/bad name", "zfs.dataset"},
		{"dataset empty component", "zfs.dataset", "zroot//harry", "zfs.dataset"},
		{"dataset dot component", "zfs.dataset", "zroot/./harry", "zfs.dataset"},
		{"dataset parent component", "zfs.dataset", "zroot/../harry", "zfs.dataset"},
		{"empty interface", "network.jail.interface", "", "network.jail.interface"},
		{"bad interface", "network.jail.interface", "1bad", "network.jail.interface"},
		{"long interface", "network.jail.interface", "abcdefghijklmnop", "network.jail.interface"},
		{"empty cidr", "network.jail.cidr", "", "network.jail.cidr"},
		{"bad cidr", "network.jail.cidr", "not-a-cidr", "network.jail.cidr"},
		{"ipv6 cidr", "network.jail.cidr", "::1/128", "network.jail.cidr"},
		{"wide cidr", "network.jail.cidr", "10.0.0.0/7", "network.jail.cidr"},
		{"narrow cidr", "network.jail.cidr", "10.0.0.0/31", "network.jail.cidr"},
		{"loopback cidr", "network.jail.cidr", "127.0.0.0/8", "network.jail.cidr"},
		{"link local cidr", "network.jail.cidr", "169.254.0.0/16", "network.jail.cidr"},
		{"multicast cidr", "network.jail.cidr", "224.0.0.0/24", "network.jail.cidr"},
		{"unspecified cidr", "network.jail.cidr", "0.0.0.0/8", "network.jail.cidr"},
		{"empty published", "network.published-interface", "", "network.published-interface"},
		{"bad published", "network.published-interface", "bad name", "network.published-interface"},
		{"zero timeout", "stop.timeout", "0", "stop.timeout"},
		{"negative timeout", "stop.timeout", "-1s", "stop.timeout"},
		{"malformed timeout", "stop.timeout", "soon", "stop.timeout"},
		{"empty mirror", "images.mirror", "", "images.mirror"},
		{"spaced mirror", "images.mirror", " https://example.org ", "images.mirror"},
		{"http mirror", "images.mirror", "http://example.org", "images.mirror"},
		{"missing host mirror", "images.mirror", "https:///path", "images.mirror"},
		{"userinfo mirror", "images.mirror", "https://user:pass@example.org", "images.mirror"},
		{"malformed mirror", "images.mirror", "https://%zz", "images.mirror"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := viper.New()
			v.Set(tc.key, tc.value)
			_, err := Load(v)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestUserPathValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Run("home exact", func(t *testing.T) {
		if err := os.Chmod(home, 0o700); err != nil {
			t.Fatal(err)
		}
		got, err := validateUserPath("paths.state", "~")
		if err != nil || got != home {
			t.Fatalf("validateUserPath(~) = %q, %v", got, err)
		}
		if got := expandWithHome("/absolute", home); got != "/absolute" {
			t.Fatalf("expandWithHome(absolute) = %q", got)
		}
	})
	t.Run("home error", func(t *testing.T) {
		t.Setenv("HOME", "")
		if _, err := validateUserPath("paths.state", "~/x"); err == nil || !strings.Contains(err.Error(), "finding home") {
			t.Fatalf("validateUserPath() = %v", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		target := filepath.Join(home, "target")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(home, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if _, err := validateUserPath("paths.state", link); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("symlink error = %v", err)
		}
	})
	t.Run("not directory", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		file := filepath.Join(home, "file")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := validateUserPath("paths.state", file); err == nil || !strings.Contains(err.Error(), "directory") {
			t.Fatalf("file error = %v", err)
		}
	})
	t.Run("unsafe permissions", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		dir := filepath.Join(home, "open")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := validateUserPath("paths.state", dir); err == nil || !strings.Contains(err.Error(), "not private") {
			t.Fatalf("permissions error = %v", err)
		}
	})
	t.Run("lstat error", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		file := filepath.Join(home, "file")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := validateUserPath("paths.state", filepath.Join(file, "child")); err == nil {
			t.Fatal("validateUserPath accepted path below a file")
		}
	})
}

func readConfigFile(t *testing.T, v *viper.Viper, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		t.Fatalf("read config: %v", err)
	}
	return path
}

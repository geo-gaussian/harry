package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
)

const (
	DefaultConfigDir   = ".harry"
	DefaultConfigFile  = "config.yaml"
	DefaultDataDir     = "/var/db/harry"
	DefaultLogDir      = "/var/log/harry"
	DefaultTemplateDir = "/var/db/harry/templates"
	DefaultZFSPool     = "zroot"
	DefaultZFSDataset  = "zroot/azkaban"

	DefaultLoopbackInterface = "lo1"
	DefaultLoopbackSubnet    = "10.0.0.0/24"
	DefaultExternalInterface = "em0"

	DefaultStopSignal         = "SIGTERM"
	DefaultStopTimeoutSeconds = 10

	// EnvPrefix is the prefix for every environment override, so a setting
	// resolves as flag, environment variable, configuration file, default.
	// The clean-break harry names have no legacy harry-potter or
	// HARRY_POTTER_* fallback; the migration guide records the manual move.
	EnvPrefix = "HARRY"
)

type Config struct {
	DataDir   string         `yaml:"data_dir" mapstructure:"data_dir"`
	LogDir    string         `yaml:"log_dir" mapstructure:"log_dir"`
	ZFS       ZFSConfig      `yaml:"zfs" mapstructure:"zfs"`
	Network   NetworkConfig  `yaml:"network" mapstructure:"network"`
	Stop      StopConfig     `yaml:"stop" mapstructure:"stop"`
	Templates TemplateConfig `yaml:"templates" mapstructure:"templates"`
}

type ZFSConfig struct {
	Enabled bool   `yaml:"enabled" mapstructure:"enabled"`
	Pool    string `yaml:"pool" mapstructure:"pool"`
	Dataset string `yaml:"dataset" mapstructure:"dataset"`
}

// NetworkConfig separates the loopback that carries jail addresses from the
// external NIC used only by pf redirects.
type NetworkConfig struct {
	LoopbackInterface string `yaml:"loopback_interface" mapstructure:"loopback_interface"`
	LoopbackSubnet    string `yaml:"loopback_subnet" mapstructure:"loopback_subnet"`
	ExternalInterface string `yaml:"external_interface" mapstructure:"external_interface"`
}

type StopConfig struct {
	Signal         string `yaml:"signal" mapstructure:"signal"`
	TimeoutSeconds int    `yaml:"timeout_seconds" mapstructure:"timeout_seconds"`
}

type TemplateConfig struct {
	Dir    string `yaml:"dir" mapstructure:"dir"`
	Mirror string `yaml:"mirror" mapstructure:"mirror"`
}

// Default returns the built-in configuration.
func Default() *Config {
	return &Config{
		DataDir: DefaultDataDir,
		LogDir:  DefaultLogDir,
		ZFS: ZFSConfig{
			Enabled: true,
			Pool:    DefaultZFSPool,
			Dataset: DefaultZFSDataset,
		},
		Network: NetworkConfig{
			LoopbackInterface: DefaultLoopbackInterface,
			LoopbackSubnet:    DefaultLoopbackSubnet,
			ExternalInterface: DefaultExternalInterface,
		},
		Stop: StopConfig{
			Signal:         DefaultStopSignal,
			TimeoutSeconds: DefaultStopTimeoutSeconds,
		},
		Templates: TemplateConfig{
			Dir:    DefaultTemplateDir,
			Mirror: "https://download.freebsd.org/releases",
		},
	}
}

// Load resolves the configuration from v. The caller has already pointed v at
// the configuration file and read it, so the built-in defaults, the file,
// HARRY_* environment variables and any flag bound with BindPFlag are
// applied in that precedence order.
func Load(v *viper.Viper) (*Config, error) {
	setDefaults(v)
	v.SetEnvPrefix(EnvPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("decoding configuration: %w", err)
	}
	return &cfg, nil
}

// setDefaults registers every known key, so that AllSettings includes it and
// an environment override of a key absent from the file is still resolved.
func setDefaults(v *viper.Viper) {
	defaults := Default()
	v.SetDefault("data_dir", defaults.DataDir)
	v.SetDefault("log_dir", defaults.LogDir)
	v.SetDefault("zfs.enabled", defaults.ZFS.Enabled)
	v.SetDefault("zfs.pool", defaults.ZFS.Pool)
	v.SetDefault("zfs.dataset", defaults.ZFS.Dataset)
	v.SetDefault("network.loopback_interface", defaults.Network.LoopbackInterface)
	v.SetDefault("network.loopback_subnet", defaults.Network.LoopbackSubnet)
	v.SetDefault("network.external_interface", defaults.Network.ExternalInterface)
	v.SetDefault("stop.signal", defaults.Stop.Signal)
	v.SetDefault("stop.timeout_seconds", defaults.Stop.TimeoutSeconds)
	v.SetDefault("templates.dir", defaults.Templates.Dir)
	v.SetDefault("templates.mirror", defaults.Templates.Mirror)
}

func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, DefaultConfigDir), nil
}

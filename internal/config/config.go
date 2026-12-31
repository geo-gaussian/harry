package config

import (
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

const (
	DefaultConfigDir  = ".harry"
	DefaultConfigFile = "config.yaml"

	DefaultStatePath = "~/.harry/state"
	DefaultLogPath   = "~/.harry/logs"

	DefaultZFSDataset         = "zroot/harry"
	DefaultLoopbackInterface  = "lo1"
	DefaultLoopbackSubnet     = "10.0.0.0/24"
	DefaultExternalInterface  = "em0"
	DefaultStopTimeout        = "10s"
	DefaultImagesMirror       = "https://download.freebsd.org/releases"
	DefaultPublishedInterface = DefaultExternalInterface

	// EnvPrefix is the prefix for every environment override, so a setting
	// resolves as flag, environment variable, configuration file, default.
	EnvPrefix = "HARRY"
)

type Config struct {
	Paths   PathsConfig   `yaml:"paths" mapstructure:"paths"`
	ZFS     ZFSConfig     `yaml:"zfs" mapstructure:"zfs"`
	Network NetworkConfig `yaml:"network" mapstructure:"network"`
	Stop    StopConfig    `yaml:"stop" mapstructure:"stop"`
	Images  ImagesConfig  `yaml:"images" mapstructure:"images"`

	// Deprecated Go-only aliases keep existing command factories compiling
	// until their Phase 4 helper cutover. They are never read from YAML or
	// environment variables.
	DataDir   string         `yaml:"-" mapstructure:"-"`
	LogDir    string         `yaml:"-" mapstructure:"-"`
	Templates TemplateConfig `yaml:"-" mapstructure:"-"`
}

type PathsConfig struct {
	State string `yaml:"state" mapstructure:"state"`
	Log   string `yaml:"log" mapstructure:"log"`
}

type ZFSConfig struct {
	Dataset string `yaml:"dataset" mapstructure:"dataset"`
}

type NetworkConfig struct {
	Jail               JailNetworkConfig `yaml:"jail" mapstructure:"jail"`
	PublishedInterface string            `yaml:"published-interface" mapstructure:"published-interface"`

	// Deprecated Go-only aliases until command cutover.
	LoopbackInterface string `yaml:"-" mapstructure:"-"`
	LoopbackSubnet    string `yaml:"-" mapstructure:"-"`
	ExternalInterface string `yaml:"-" mapstructure:"-"`
}

type JailNetworkConfig struct {
	Interface string `yaml:"interface" mapstructure:"interface"`
	CIDR      string `yaml:"cidr" mapstructure:"cidr"`
}

type StopConfig struct {
	Timeout time.Duration `yaml:"timeout" mapstructure:"timeout"`

	// Deprecated Go-only alias until command cutover.
	TimeoutSeconds int `yaml:"-" mapstructure:"-"`
}

type ImagesConfig struct {
	Mirror string `yaml:"mirror" mapstructure:"mirror"`
}

type TemplateConfig struct {
	Dir    string `yaml:"-" mapstructure:"-"`
	Mirror string `yaml:"-" mapstructure:"-"`
}

// Default returns the built-in configuration.
func Default() *Config {
	statePath := DefaultStatePath
	logPath := DefaultLogPath
	if home, err := os.UserHomeDir(); err == nil {
		statePath = expandWithHome(DefaultStatePath, home)
		logPath = expandWithHome(DefaultLogPath, home)
	}
	cfg := &Config{
		Paths: PathsConfig{State: statePath, Log: logPath},
		ZFS:   ZFSConfig{Dataset: DefaultZFSDataset},
		Network: NetworkConfig{
			Jail: JailNetworkConfig{
				Interface: DefaultLoopbackInterface,
				CIDR:      DefaultLoopbackSubnet,
			},
			PublishedInterface: DefaultPublishedInterface,
		},
		Stop:   StopConfig{Timeout: 10 * time.Second},
		Images: ImagesConfig{Mirror: DefaultImagesMirror},
	}
	cfg.applyAliases()
	return cfg
}

// Load resolves configuration from v. The file is checked strictly before the
// built-in defaults, file, HARRY_* environment variables and any flag bound
// with BindPFlag are resolved in that precedence order.
func Load(v *viper.Viper) (*Config, error) {
	if err := validateConfigFile(v.ConfigFileUsed()); err != nil {
		return nil, err
	}
	if err := validateLegacyEnvironment(os.Environ()); err != nil {
		return nil, err
	}
	defaults := Default()
	setDefaults(v, defaults)
	v.SetEnvPrefix(EnvPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	v.AutomaticEnv()
	if err := validateLegacyKeys(v); err != nil {
		return nil, err
	}

	statePath, err := validateUserPath("paths.state", v.GetString("paths.state"))
	if err != nil {
		return nil, err
	}
	logPath, err := validateUserPath("paths.log", v.GetString("paths.log"))
	if err != nil {
		return nil, err
	}
	dataset := v.GetString("zfs.dataset")
	if err := validateDataset(dataset); err != nil {
		return nil, err
	}
	jailInterface := v.GetString("network.jail.interface")
	if err := validateInterface("network.jail.interface", jailInterface); err != nil {
		return nil, err
	}
	jailCIDR := v.GetString("network.jail.cidr")
	if err := validateCIDR(jailCIDR); err != nil {
		return nil, err
	}
	published := v.GetString("network.published-interface")
	if err := validateInterface("network.published-interface", published); err != nil {
		return nil, err
	}
	timeout, err := validateTimeout(v.GetString("stop.timeout"))
	if err != nil {
		return nil, err
	}
	mirror := v.GetString("images.mirror")
	if err := validateMirror(mirror); err != nil {
		return nil, err
	}

	cfg := &Config{
		Paths: PathsConfig{State: statePath, Log: logPath},
		ZFS:   ZFSConfig{Dataset: dataset},
		Network: NetworkConfig{
			Jail: JailNetworkConfig{
				Interface: jailInterface,
				CIDR:      jailCIDR,
			},
			PublishedInterface: published,
		},
		Stop:   StopConfig{Timeout: timeout},
		Images: ImagesConfig{Mirror: mirror},
	}
	cfg.applyAliases()
	return cfg, nil
}

func (c *Config) applyAliases() {
	c.DataDir = c.Paths.State
	c.LogDir = c.Paths.Log
	c.Network.LoopbackInterface = c.Network.Jail.Interface
	c.Network.LoopbackSubnet = c.Network.Jail.CIDR
	c.Network.ExternalInterface = c.Network.PublishedInterface
	c.Templates = TemplateConfig{Mirror: c.Images.Mirror}
	c.Stop.TimeoutSeconds = int(c.Stop.Timeout / time.Second)
}

func setDefaults(v *viper.Viper, defaults *Config) {
	v.SetDefault("paths.state", defaults.Paths.State)
	v.SetDefault("paths.log", defaults.Paths.Log)
	v.SetDefault("zfs.dataset", defaults.ZFS.Dataset)
	v.SetDefault("network.jail.interface", defaults.Network.Jail.Interface)
	v.SetDefault("network.jail.cidr", defaults.Network.Jail.CIDR)
	v.SetDefault("network.published-interface", defaults.Network.PublishedInterface)
	v.SetDefault("stop.timeout", defaults.Stop.Timeout.String())
	v.SetDefault("images.mirror", defaults.Images.Mirror)
}

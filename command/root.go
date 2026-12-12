package command

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	configFile string
	// exitProcess is a seam so tests can exercise Execute's failure path.
	exitProcess = os.Exit
	rootCommand = &cobra.Command{
		Use:   binaryName(),
		Short: "harry-potter — FreeBSD jail lifecycle manager",
		Long: `harry-potter is a command-line tool for managing FreeBSD jails.

It provides a unified interface for creating, configuring, and operating
jails, virtual networks, ZFS-backed snapshots, and base system templates.`,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
)

func Execute() {
	err := rootCommand.Execute()
	if err == nil {
		return
	}

	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) {
		exitProcess(exitErr.ExitCode())
		return
	}

	fmt.Fprintln(rootCommand.ErrOrStderr(), "Error:", err)
	exitProcess(1)
}

func init() {
	cobra.OnInitialize(initConfig)
	rootCommand.PersistentFlags().StringVar(&configFile, "config", "", "config file (default: $HOME/.harry-potter/config.yaml)")
	rootCommand.PersistentFlags().Bool("verbose", false, "enable verbose output")
}

func initConfig() {
	if configFile != "" {
		viper.SetConfigFile(configFile)
	} else {
		home, err := os.UserHomeDir()
		cobra.CheckErr(err)
		viper.AddConfigPath(filepath.Join(home, config.DefaultConfigDir))
		viper.SetConfigType("yaml")
		viper.SetConfigName("config")
	}
	_ = viper.ReadInConfig()

	_, err := config.Load(viper.GetViper())
	cobra.CheckErr(err)
}

func binaryName() string {
	return filepath.Base(os.Args[0])
}

func notImplemented(invoked *cobra.Command, _ []string) error {
	return fmt.Errorf("%q is not yet implemented", invoked.CommandPath())
}

// globalFlag reports the root persistent flags that every command accepts.
func globalFlag(name string) bool {
	return name == "config" || name == "verbose"
}

package command

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// ErrRootRequired reports a mutating command run without privilege.
var ErrRootRequired = errors.New("root privileges required")

// mutatingCommands lists the implemented commands that change host or state.
// Read-only commands stay usable without root.
var mutatingCommands = map[string]bool{
	"build":      true,
	"commit":     true,
	"create":     true,
	"host-setup": true,
	"start":      true,
	"cp":         true,
	"attach":     true,
	"restart":    true,
	"rename":     true,
	"pause":      true,
	"unpause":    true,
	"kill":       true,
	"pull":       true,
	"run":        true,
	"exec":       true,
	"export":     true,
	"import":     true,
	"stop":       true,
	"update":     true,
	"prune":      true,
	"rm":         true,
	"rmi":        true,
	"tag":        true,
}

var (
	configFile string
	initErr    error
	// isRoot is a seam so tests can exercise the privilege check without root.
	isRoot = runningAsRoot
	// exitProcess is a seam so tests can exercise Execute's failure path.
	exitProcess = os.Exit
	rootCommand = &cobra.Command{
		Use:   binaryName(),
		Short: "harry — FreeBSD jail lifecycle manager",
		Long: `harry is a command-line tool for managing FreeBSD jails.

It provides a unified interface for creating, configuring, and operating
jails, virtual networks, ZFS-backed snapshots, and base system templates.`,
		SilenceErrors:     true,
		SilenceUsage:      true,
		PersistentPreRunE: rootPreRun,
	}
)

var (
	urlUserinfoPattern = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s]+@`)
	secretQueryPattern = regexp.MustCompile(`(?i)([?&](?:token|password|secret|key|access_token|api_key)=)[^&\s]+`)
	secretPairPattern  = regexp.MustCompile(`(?i)\b(password|token|secret|api[_-]?key)\s*[=:]\s*[^\s,;]+`)
)

func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := rootCommand.ExecuteContext(ctx)
	if err == nil {
		return
	}

	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) {
		exitProcess(exitErr.ExitCode())
		return
	}

	fmt.Fprintln(rootCommand.ErrOrStderr(), "Error:", redactSecrets(err.Error()))
	exitProcess(1)
}

func rootPreRun(cmd *cobra.Command, _ []string) error {
	if initErr != nil {
		return initErr
	}
	if isRoot() || !mutatingCommands[cmd.Name()] {
		return nil
	}
	return fmt.Errorf("%w: %s requires root; run it as root or with sudo",
		ErrRootRequired, cmd.CommandPath())
}

func init() {
	cobra.OnInitialize(initConfig)
	rootCommand.PersistentFlags().StringVar(&configFile, "config", "", "config file (default: $HOME/.harry/config.yaml)")
	rootCommand.PersistentFlags().Bool("verbose", false, "enable verbose output")
}

func initConfig() {
	initErr = nil
	if configFile != "" {
		viper.SetConfigFile(configFile)
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			initErr = fmt.Errorf("finding the home directory: %w", err)
			return
		}
		viper.AddConfigPath(filepath.Join(home, config.DefaultConfigDir))
		viper.SetConfigType("yaml")
		viper.SetConfigName("config")
	}

	if err := viper.ReadInConfig(); err != nil {
		if configFile != "" {
			initErr = fmt.Errorf("reading configuration %s: %w", configFile, err)
			return
		}
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) {
			initErr = fmt.Errorf("reading configuration: %w", err)
			return
		}
	}

	if _, err := config.Load(viper.GetViper()); err != nil {
		initErr = err
	}
}

// redactSecrets removes URL userinfo, secret query values and secret-like
// key/value pairs from an error before it is printed.
func redactSecrets(message string) string {
	message = urlUserinfoPattern.ReplaceAllString(message, `${1}***@`)
	message = secretQueryPattern.ReplaceAllString(message, `${1}***`)
	message = secretPairPattern.ReplaceAllString(message, `${1}=***`)
	return message
}

func binaryName() string {
	return filepath.Base(os.Args[0])
}

// RootCommand returns the root command tree for documentation generation.
func RootCommand() *cobra.Command {
	return rootCommand
}

func notImplemented(invoked *cobra.Command, _ []string) error {
	return fmt.Errorf("%q is not yet implemented", invoked.CommandPath())
}

// globalFlag reports the root persistent flags that every command accepts.
func globalFlag(name string) bool {
	return name == "config" || name == "verbose"
}

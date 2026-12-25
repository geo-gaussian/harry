package command

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type createService interface {
	Create(ctx context.Context, ref string, options lifecycle.RunOptions) (jail.Jail, error)
}

type startService interface {
	Start(ctx context.Context, refs []string, options lifecycle.StartOptions) ([]jail.Jail, error)
}

type restartService interface {
	Restart(ctx context.Context, refs []string, options lifecycle.RestartOptions) ([]jail.Jail, error)
}

type renameService interface {
	Rename(ctx context.Context, ref, newName string) error
}

type pauseService interface {
	Pause(ctx context.Context, refs []string) error
}

type unpauseService interface {
	Unpause(ctx context.Context, refs []string) error
}

type killService interface {
	Kill(ctx context.Context, refs []string, signal string) error
}

type waitService interface {
	Wait(ctx context.Context, refs []string) ([]int, error)
}

// createFactory is a seam so command tests never touch the host.
var createFactory = func() (createService, lifecycle.RunOptions, error) {
	service, options, err := lifecycleRunner(false)
	if err != nil {
		return nil, lifecycle.RunOptions{}, err
	}
	return service, options, nil
}

// startFactory is a seam so command tests never touch the host.
var startFactory = func() (startService, lifecycle.StartOptions, error) {
	service, _, err := lifecycleRunner(true)
	if err != nil {
		return nil, lifecycle.StartOptions{}, err
	}
	return service, lifecycle.StartOptions{}, nil
}

// restartFactory is a seam so command tests never touch the host.
var restartFactory = func() (restartService, lifecycle.RestartOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, lifecycle.RestartOptions{}, err
	}
	service, _, err := lifecycleRunner(true)
	if err != nil {
		return nil, lifecycle.RestartOptions{}, err
	}
	return service, lifecycle.RestartOptions{
		Timeout: time.Duration(cfg.Stop.TimeoutSeconds) * time.Second,
	}, nil
}

func newLifecycleService() (*lifecycle.LifecycleService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	reconciler, err := reconcileFactory()
	if err != nil {
		return nil, err
	}
	return lifecycle.NewLifecycle(reconciler, jail.New(runner.New()), state.New(cfg.DataDir)), nil
}

var renameFactory = func() (renameService, error) { return newLifecycleService() }
var pauseFactory = func() (pauseService, error) { return newLifecycleService() }
var unpauseFactory = func() (unpauseService, error) { return newLifecycleService() }
var killFactory = func() (killService, error) { return newLifecycleService() }
var waitFactory = func() (waitService, error) { return newLifecycleService() }

func runCreate(invoked *cobra.Command, args []string) error {
	if err := rejectCreateFlags(invoked); err != nil {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("create: an image is required")
	}
	runtimeFlag, _ := invoked.Flags().GetString("runtime")
	mode, err := runtimeMode(runtimeFlag)
	if err != nil {
		return err
	}
	name, _ := invoked.Flags().GetString("name")
	hostname, _ := invoked.Flags().GetString("hostname")
	ip, _ := invoked.Flags().GetString("ip")
	publish, _ := invoked.Flags().GetStringSlice("publish")
	volumes, _ := invoked.Flags().GetStringSlice("volume")
	volumesFrom, _ := invoked.Flags().GetStringSlice("volumes-from")

	reconciler, err := reconcileFactory()
	if err != nil {
		return err
	}
	if _, err := reconciler.Reconcile(invoked.Context()); err != nil {
		return fmt.Errorf("reconciling state: %w", err)
	}
	service, options, err := createFactory()
	if err != nil {
		return err
	}
	options.Name = name
	options.Hostname = hostname
	options.IP = ip
	options.Publish = publish
	options.Volumes = volumes
	options.VolumesFrom = volumesFrom
	options.RuntimeMode = mode
	options.Command = args[1:]
	record, err := service.Create(invoked.Context(), args[0], options)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(invoked.OutOrStdout(), "%s %s\n", record.ID, record.Name)
	return nil
}

func runStart(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("start: a jail is required")
	}
	attach, _ := invoked.Flags().GetBool("attach")
	interactive, _ := invoked.Flags().GetBool("interactive")
	detachKeys, _ := invoked.Flags().GetString("detach-keys")
	if interactive && !attach {
		return fmt.Errorf("start: --interactive requires --attach")
	}
	if detachKeys != "" && !attach {
		return fmt.Errorf("start: --detach-keys requires --attach")
	}
	if attach && len(args) != 1 {
		return fmt.Errorf("start: --attach supports one jail")
	}
	service, options, err := startFactory()
	if err != nil {
		return err
	}
	options.Attach = attach
	options.Interactive = interactive
	options.DetachKeys = detachKeys
	records, err := service.Start(invoked.Context(), args, options)
	writeJailStates(invoked, records)
	return err
}

func runRestart(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("restart: a jail is required")
	}
	service, options, err := restartFactory()
	if err != nil {
		return err
	}
	if invoked.Flags().Changed("signal") {
		options.Signal, _ = invoked.Flags().GetString("signal")
		if options.Signal == "" {
			return fmt.Errorf("restart: --signal must not be empty")
		}
	}
	if invoked.Flags().Changed("time") {
		seconds, _ := invoked.Flags().GetInt("time")
		if seconds <= 0 {
			return fmt.Errorf("restart: --time must be positive")
		}
		options.Timeout = time.Duration(seconds) * time.Second
	}
	records, err := service.Restart(invoked.Context(), args, options)
	writeJailStates(invoked, records)
	return err
}

func runRename(invoked *cobra.Command, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("rename: a jail and a new name are required")
	}
	service, err := renameFactory()
	if err != nil {
		return err
	}
	return service.Rename(invoked.Context(), args[0], args[1])
}

func runPause(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("pause: a jail is required")
	}
	service, err := pauseFactory()
	if err != nil {
		return err
	}
	return service.Pause(invoked.Context(), args)
}

func runUnpause(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("unpause: a jail is required")
	}
	service, err := unpauseFactory()
	if err != nil {
		return err
	}
	return service.Unpause(invoked.Context(), args)
}

func runKill(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("kill: a jail is required")
	}
	signal, _ := invoked.Flags().GetString("signal")
	if invoked.Flags().Changed("signal") && strings.TrimSpace(signal) == "" {
		return fmt.Errorf("kill: --signal must not be empty")
	}
	normalized, err := jail.NormalizeSignal(signal)
	if err != nil {
		return fmt.Errorf("%w: invalid kill signal %q: %v", lifecycle.ErrInvalidOptions, signal, err)
	}
	service, err := killFactory()
	if err != nil {
		return err
	}
	return service.Kill(invoked.Context(), args, normalized)
}

func runWait(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("wait: a jail is required")
	}
	service, err := waitFactory()
	if err != nil {
		return err
	}
	codes, err := service.Wait(invoked.Context(), args)
	if err != nil {
		return err
	}
	for _, code := range codes {
		if _, err := fmt.Fprintln(invoked.OutOrStdout(), code); err != nil {
			return fmt.Errorf("wait: writing exit codes: %w", err)
		}
	}
	return nil
}

func writeJailStates(invoked *cobra.Command, records []jail.Jail) {
	for _, record := range records {
		_, _ = fmt.Fprintf(invoked.OutOrStdout(), "%s %s\n", record.Name, record.State)
	}
}

func rejectCreateFlags(invoked *cobra.Command) error {
	supported := map[string]bool{
		"name":     true,
		"hostname": true,
		"ip":       true,
		"publish":  true,
		"runtime":  true,
	}
	supported["volume"], supported["volumes-from"] = true, true
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && !supported[flag.Name] && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("create: --%s is not supported", unsupported)
	}
	return nil
}

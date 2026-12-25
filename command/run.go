package command

import (
	"context"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// runService is the part of lifecycle.Runner the command needs.
type runService interface {
	Run(ctx context.Context, ref string, options lifecycle.RunOptions) (jail.Jail, error)
}

// devfsRulesetFactory is a seam so command tests never read /etc/devfs.rules.
var devfsRulesetFactory = func() (string, error) {
	return host.DevfsRulesetNumber(host.DevfsRulesPath)
}

// runFactory is a seam so command tests never touch the host.
var runFactory = func() (runService, lifecycle.RunOptions, error) {
	return lifecycleRunner(false)
}

func lifecycleRunner(withReconciler bool) (*lifecycle.Runner, lifecycle.RunOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, lifecycle.RunOptions{}, err
	}
	ruleset, err := devfsRulesetFactory()
	if err != nil {
		return nil, lifecycle.RunOptions{}, err
	}

	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	service := lifecycle.New(
		zfs.New(hostRunner),
		jail.New(hostRunner),
		network.NewLoopback(hostRunner),
		store,
	).WithRedirects(network.NewPF(hostRunner).WithExternalInterface(cfg.Network.ExternalInterface)).
		WithMounts(volume.NewHostMounter(hostRunner)).
		WithLimits(limits.New(hostRunner)).
		WithNetworkRelease(lifecycle.NewNetworkRelease(
			network.NewLoopback(hostRunner),
			network.NewPF(hostRunner),
			store,
			cfg.Network.LoopbackInterface,
			cfg.Network.LoopbackSubnet,
		))
	if withReconciler {
		reconciler, err := reconcileFactory()
		if err != nil {
			return nil, lifecycle.RunOptions{}, err
		}
		service.WithReconciler(reconciler)
	}
	options := lifecycle.RunOptions{
		DatasetRoot:       cfg.ZFS.Dataset,
		DataDir:           cfg.DataDir,
		LogDir:            cfg.LogDir,
		Subnet:            cfg.Network.LoopbackSubnet,
		Interface:         cfg.Network.LoopbackInterface,
		ExternalInterface: cfg.Network.ExternalInterface,
		DevfsRuleset:      ruleset,
	}
	service.WithDefaults(options)
	return service, options, nil
}

func runJail(invoked *cobra.Command, args []string) error {
	if err := rejectRunFlags(invoked); err != nil {
		return err
	}
	detach, _ := invoked.Flags().GetBool("detach")
	tty, _ := invoked.Flags().GetBool("tty")
	if tty && !stdinIsTerminal() {
		return fmt.Errorf("run: --tty requires a terminal")
	}
	if len(args) == 0 {
		return fmt.Errorf("run: an image is required")
	}

	runtimeFlag, _ := invoked.Flags().GetString("runtime")
	mode, err := runtimeMode(runtimeFlag)
	if err != nil {
		return err
	}
	if !detach && mode == jail.RuntimeRunControl {
		return fmt.Errorf("run: attached mode requires the entry-point runtime")
	}
	name, _ := invoked.Flags().GetString("name")
	hostname, _ := invoked.Flags().GetString("hostname")
	ip, _ := invoked.Flags().GetString("ip")
	publish, _ := invoked.Flags().GetStringSlice("publish")
	volumes, _ := invoked.Flags().GetStringSlice("volume")
	volumesFrom, _ := invoked.Flags().GetStringSlice("volumes-from")
	resources, err := readResourceFlags(invoked)
	if err != nil {
		return err
	}
	restart, err := readRestartFlag(invoked)
	if err != nil {
		return err
	}

	reconciler, err := reconcileFactory()
	if err != nil {
		return err
	}
	if _, err := reconciler.Reconcile(invoked.Context()); err != nil {
		return fmt.Errorf("reconciling state: %w", err)
	}

	service, options, err := runFactory()
	if err != nil {
		return err
	}
	options.Name = name
	options.Hostname = hostname
	options.IP = ip
	options.Publish = publish
	options.Volumes = volumes
	options.VolumesFrom = volumesFrom
	options.Resources = resources
	options.RestartPolicy = restart
	options.Attach = !detach
	options.RuntimeMode = mode
	options.Command = args[1:]

	record, err := service.Run(invoked.Context(), args[0], options)
	if err != nil {
		return err
	}
	if !detach {
		if record.ExitCode != nil && *record.ExitCode != 0 {
			return &exitStatusError{code: *record.ExitCode}
		}
		return nil
	}
	// A short-lived entry-point command may have exited before the start
	// returned. Reconcile once so its exit status is recorded immediately.
	if _, err := reconciler.Reconcile(invoked.Context()); err != nil {
		return fmt.Errorf("reconciling state: %w", err)
	}
	fmt.Fprintln(invoked.OutOrStdout(), record.ID)
	return nil
}

func rejectRunFlags(invoked *cobra.Command) error {
	supported := map[string]bool{
		"detach":      true,
		"interactive": true,
		"hostname":    true,
		"name":        true,
		"ip":          true,
		"publish":     true,
		"runtime":     true,
		"tty":         true,
		"cpus":        true,
		"cpuset-cpus": true,
		"memory":      true,
		"memory-swap": true,
		"pids-limit":  true,
		"restart":     true,
	}
	supported["volume"], supported["volumes-from"] = true, true
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && !supported[flag.Name] && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("run: --%s is not supported", unsupported)
	}
	return nil
}

func runtimeMode(value string) (jail.RuntimeMode, error) {
	switch strings.ToLower(value) {
	case "", "ep", "entry-point":
		return jail.RuntimeEntryPoint, nil
	case "rc", "run-control", "run-commands":
		return jail.RuntimeRunControl, nil
	default:
		return "", fmt.Errorf("%w: unknown runtime mode %q", lifecycle.ErrInvalidOptions, value)
	}
}

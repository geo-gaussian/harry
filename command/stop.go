package command

import (
	"context"
	"fmt"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// stopService is the part of lifecycle.StopService the command needs.
type stopService interface {
	StopAll(ctx context.Context, refs []string, options lifecycle.StopOptions) error
}

// stopFactory is a seam so command tests never touch the host.
var stopFactory = func() (stopService, lifecycle.StopOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, lifecycle.StopOptions{}, err
	}

	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	reconciler := lifecycle.NewReconciler(
		jail.New(hostRunner),
		zfs.New(hostRunner),
		store,
	).WithRedirects(network.NewPF(hostRunner))
	reconciler = withBuildReconcile(reconciler, hostRunner, cfg)
	release := lifecycle.NewNetworkRelease(
		network.NewLoopback(hostRunner),
		network.NewPF(hostRunner),
		store,
		cfg.Network.LoopbackInterface,
		cfg.Network.LoopbackSubnet,
	)
	service := lifecycle.NewStop(reconciler, jail.New(hostRunner), zfs.New(hostRunner), store, release)
	return service, lifecycle.StopOptions{
		Timeout: time.Duration(cfg.Stop.TimeoutSeconds) * time.Second,
	}, nil
}

func runStop(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("stop: a jail is required")
	}
	signal := ""
	if invoked.Flags().Changed("signal") {
		raw, _ := invoked.Flags().GetString("signal")
		normalized, err := jail.NormalizeSignal(raw)
		if err != nil {
			return fmt.Errorf("%w: invalid stop signal %q: %v", lifecycle.ErrInvalidOptions, raw, err)
		}
		signal = normalized
	}
	timeoutOverride := time.Duration(0)
	if invoked.Flags().Changed("time") {
		seconds, _ := invoked.Flags().GetInt("time")
		if seconds <= 0 {
			return fmt.Errorf("stop: --time must be positive")
		}
		timeoutOverride = time.Duration(seconds) * time.Second
	}
	service, options, err := stopFactory()
	if err != nil {
		return err
	}
	if signal != "" {
		options.Signal = signal
	}
	if timeoutOverride > 0 {
		options.Timeout = timeoutOverride
	}
	return service.StopAll(invoked.Context(), args, options)
}

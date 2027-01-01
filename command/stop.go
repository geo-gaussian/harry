package command

import (
	"context"
	"fmt"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/spf13/cobra"
)

// stopService is the part of lifecycle.StopService the command needs.
type stopService interface {
	StopAll(ctx context.Context, refs []string, options lifecycle.StopOptions) error
}

// stopFactory is a seam so command tests never touch the host.
var stopFactory = newHelperStopService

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

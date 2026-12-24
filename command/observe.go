package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/observe"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// logService is the part of observe.LogReader the command needs.
type logService interface {
	Read(ctx context.Context, ref string, opts observe.LogOptions, w io.Writer) error
}

// logsFactory is a seam so command tests never touch the host.
var logsFactory = func() (logService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	return observe.NewLogReader(state.New(cfg.DataDir)), nil
}

func runLogs(invoked *cobra.Command, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("logs: one jail is required")
	}
	tailValue, _ := invoked.Flags().GetString("tail")
	tail, err := observe.ParseTail(tailValue)
	if err != nil {
		return fmt.Errorf("logs: %w", err)
	}
	sinceValue, _ := invoked.Flags().GetString("since")
	untilValue, _ := invoked.Flags().GetString("until")
	now := time.Now().UTC()
	since, err := observe.ParseTimeBound(sinceValue, now)
	if err != nil {
		return fmt.Errorf("logs: --since: %w", err)
	}
	until, err := observe.ParseTimeBound(untilValue, now)
	if err != nil {
		return fmt.Errorf("logs: --until: %w", err)
	}
	if !since.IsZero() && !until.IsZero() && since.After(until) {
		return fmt.Errorf("logs: --since must not be after --until")
	}
	follow, _ := invoked.Flags().GetBool("follow")
	timestamps, _ := invoked.Flags().GetBool("timestamps")
	details, _ := invoked.Flags().GetBool("details")

	service, err := logsFactory()
	if err != nil {
		return err
	}
	err = service.Read(invoked.Context(), args[0], observe.LogOptions{
		Follow:     follow,
		Tail:       tail,
		Since:      since,
		Until:      until,
		Timestamps: timestamps,
		Details:    details,
	}, invoked.OutOrStdout())
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

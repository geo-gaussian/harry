package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/format"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/observe"
	"github.com/geo-gaussian/harry-potter/internal/runner"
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

// statsService is the part of observe.StatsReader the command needs.
type statsService interface {
	Stats(ctx context.Context, refs []string, all bool) ([]observe.StatsRecord, error)
}

// statsFactory is a seam so command tests never touch the host.
var statsFactory = func() (statsService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	return observe.NewStatsReader(state.New(cfg.DataDir), jail.New(hostRunner), hostRunner), nil
}

// statsInterval controls the stats sampling period; tests may shorten it.
var statsInterval = time.Second

func statsColumns(noTrunc bool) []format.Column {
	cell := func(value any) string {
		if value == nil {
			return ""
		}
		text := fmt.Sprint(value)
		if !noTrunc && len(text) > 12 {
			return text[:11] + "~"
		}
		return text
	}
	return []format.Column{
		{Header: "ID", Field: "id"},
		{Header: "NAME", Field: "name"},
		{Header: "STATE", Field: "state"},
		{Header: "CPU", Field: "cpu.usage", Format: cell},
		{Header: "CPU LIMIT", Field: "cpu.limit", Format: cell},
		{Header: "MEMORY", Field: "memory.usage", Format: cell},
		{Header: "MEMORY LIMIT", Field: "memory.limit", Format: cell},
		{Header: "PROCESSES", Field: "processes.usage", Format: cell},
		{Header: "PROCESS LIMIT", Field: "processes.limit", Format: cell},
	}
}

func runStats(invoked *cobra.Command, args []string) error {
	all, _ := invoked.Flags().GetBool("all")
	noStream, _ := invoked.Flags().GetBool("no-stream")
	noTrunc, _ := invoked.Flags().GetBool("no-trunc")
	formatValue, _ := invoked.Flags().GetString("format")
	if _, _, err := format.ParseFormat(formatValue); err != nil {
		return fmt.Errorf("stats: %w", err)
	}
	service, err := statsFactory()
	if err != nil {
		return err
	}
	formatter := format.New(statsColumns(noTrunc))
	render := func() error {
		records, err := service.Stats(invoked.Context(), args, all)
		if err != nil {
			return err
		}
		if err := formatter.RenderSpec(invoked.OutOrStdout(), formatValue, records); err != nil {
			return fmt.Errorf("stats: %w", err)
		}
		return nil
	}
	if noStream {
		return render()
	}
	for {
		if err := render(); err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		timer := time.NewTimer(statsInterval)
		select {
		case <-invoked.Context().Done():
			timer.Stop()
			if errors.Is(invoked.Context().Err(), context.Canceled) {
				return nil
			}
			return invoked.Context().Err()
		case <-timer.C:
		}
	}
}

// eventService is the part of observe.EventReader the command needs.
type eventService interface {
	Read(ctx context.Context, opts observe.EventOptions, w io.Writer) error
}

// eventsFactory is a seam so command tests never touch the host.
var eventsFactory = func() (eventService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	return observe.NewEventReader(cfg.DataDir), nil
}

func runEvents(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("events: unexpected arguments")
	}
	filter, _ := invoked.Flags().GetString("filter")
	formatValue, _ := invoked.Flags().GetString("format")
	if _, _, err := format.ParseFormat(formatValue); err != nil {
		return fmt.Errorf("events: %w", err)
	}
	if err := observe.ValidateEventFilter(filter); err != nil {
		return fmt.Errorf("events: %w", err)
	}
	sinceValue, _ := invoked.Flags().GetString("since")
	untilValue, _ := invoked.Flags().GetString("until")
	now := time.Now().UTC()
	since, err := observe.ParseTimeBound(sinceValue, now)
	if err != nil {
		return fmt.Errorf("events: --since: %w", err)
	}
	until, err := observe.ParseTimeBound(untilValue, now)
	if err != nil {
		return fmt.Errorf("events: --until: %w", err)
	}
	if !since.IsZero() && !until.IsZero() && since.After(until) {
		return fmt.Errorf("events: --since must not be after --until")
	}
	service, err := eventsFactory()
	if err != nil {
		return err
	}
	err = service.Read(invoked.Context(), observe.EventOptions{
		Filter: filter,
		Since:  since,
		Until:  until,
		Format: formatValue,
	}, invoked.OutOrStdout())
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type volumeAdminService interface {
	Create(ctx context.Context, options volume.CreateOptions) (jail.Volume, error)
	RemoveAll(ctx context.Context, refs []string) ([]jail.Volume, error)
	Prune(ctx context.Context, options volume.PruneOptions) (volume.PruneReport, error)
}

// volumeAdminFactory is a seam so command tests never touch host storage.
var volumeAdminFactory = func() (volumeAdminService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	return volume.New(state.New(cfg.DataDir), zfs.New(hostRunner), cfg.ZFS.Dataset), nil
}

func runVolumeCreate(invoked *cobra.Command, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("volume create accepts at most one volume name")
	}
	name := ""
	if len(args) == 1 {
		name = args[0]
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("volume create: volume name must not be empty")
		}
	}
	driver, _ := invoked.Flags().GetString("driver")
	labelValues, _ := invoked.Flags().GetStringSlice("label")
	options, _ := invoked.Flags().GetStringToString("opt")
	labels, err := parseVolumeLabels(labelValues)
	if err != nil {
		return fmt.Errorf("volume create: %w", err)
	}
	createOptions := volume.CreateOptions{
		Name: name, Driver: driver, Labels: labels, Options: options,
	}
	if err := volume.ValidateCreateOptions(createOptions); err != nil {
		return fmt.Errorf("volume create: %w", err)
	}
	service, err := volumeAdminFactory()
	if err != nil {
		return err
	}
	record, err := service.Create(invoked.Context(), createOptions)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(invoked.OutOrStdout(), record.Name); err != nil {
		return fmt.Errorf("volume create: writing output: %w", err)
	}
	return nil
}

func parseVolumeLabels(values []string) (map[string]string, error) {
	labels := make(map[string]string, len(values))
	for _, entry := range values {
		if entry == "" {
			return nil, fmt.Errorf("%w: empty volume label", volume.ErrInvalidOptions)
		}
		key, value, _ := strings.Cut(entry, "=")
		if key == "" {
			return nil, fmt.Errorf("%w: volume label needs a key", volume.ErrInvalidOptions)
		}
		labels[key] = value
	}
	return labels, nil
}

func runVolumeRemove(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("volume rm requires at least one volume")
	}
	service, err := volumeAdminFactory()
	if err != nil {
		return err
	}
	removed, removeErr := service.RemoveAll(invoked.Context(), args)
	output := invoked.OutOrStdout()
	for _, record := range removed {
		if _, err := fmt.Fprintln(output, record.Name); err != nil {
			return errors.Join(removeErr, fmt.Errorf("volume rm: writing output: %w", err))
		}
	}
	return removeErr
}

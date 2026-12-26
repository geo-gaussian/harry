package command

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type imagePruneService interface {
	Prune(ctx context.Context, options lifecycle.ImagePruneOptions) (lifecycle.ImagePruneReport, error)
}

var imagePruneFactory = func() (imagePruneService, error) {
	base, err := imagesFactory()
	if err != nil {
		return nil, err
	}
	service, ok := base.(imagePruneService)
	if !ok {
		return nil, fmt.Errorf("image service does not support prune")
	}
	return service, nil
}

type systemPruneService interface {
	Prune(ctx context.Context, options observe.PruneOptions) (observe.PruneReport, error)
}

var systemPruneFactory = func() (systemPruneService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	datasets := zfs.New(hostRunner)
	store := state.New(cfg.DataDir)
	jailManager := jail.New(hostRunner)
	reconciler := lifecycle.NewReconciler(jailManager, datasets, store).
		WithRedirects(network.NewPF(hostRunner))
	reconciler = withBuildReconcile(reconciler, hostRunner, cfg)
	release := lifecycle.NewNetworkRelease(
		network.NewLoopback(hostRunner),
		network.NewPF(hostRunner),
		store,
		cfg.Network.LoopbackInterface,
		cfg.Network.LoopbackSubnet,
	)
	remover := lifecycle.NewRemove(reconciler, jailManager, datasets, store, release).
		WithLimits(limits.New(hostRunner))
	usage := observe.NewSystemReader(store, datasets, hostRunner, host.NewProber(hostRunner), Version)
	return observe.NewSystemPrune(
		lifecycle.NewImages(store, datasets, reconciler),
		lifecycle.NewPrune(reconciler, remover),
		volume.New(store, datasets, cfg.ZFS.Dataset),
		usage,
	), nil
}

func confirmPrune(ctx context.Context, invoked *cobra.Command, prompt string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	fmt.Fprint(invoked.OutOrStdout(), prompt)
	line, err := bufio.NewReader(invoked.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("reading confirmation: %w", err)
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func runImagePrune(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("image prune does not accept arguments")
	}
	all, _ := invoked.Flags().GetBool("all")
	filter, _ := invoked.Flags().GetString("filter")
	force, _ := invoked.Flags().GetBool("force")
	service, err := imagePruneFactory()
	if err != nil {
		return err
	}
	options := lifecycle.ImagePruneOptions{
		All: all, Filter: filter, Force: force, Interactive: stdinIsTerminal(),
	}
	if !force && options.Interactive {
		options.Confirm = func(ctx context.Context, targets []jail.Image) (bool, error) {
			return confirmPrune(ctx, invoked, fmt.Sprintf("Remove %d unused image(s)? [y/N]: ", len(targets)))
		}
	}
	report, pruneErr := service.Prune(invoked.Context(), options)
	writeErr := writeImagePruneReport(invoked.OutOrStdout(), report)
	return errors.Join(pruneErr, writeErr)
}

func writeImagePruneReport(w io.Writer, report lifecycle.ImagePruneReport) error {
	for _, record := range report.Removed {
		if _, err := fmt.Fprintf(w, "image %s\n", shortIdentity(record.Identity)); err != nil {
			return fmt.Errorf("image prune: writing output: %w", err)
		}
	}
	if len(report.Removed) > 0 {
		if _, err := fmt.Fprintf(w, "Reclaimed %s\n", humanSizeBytes(report.ReclaimedBytes)); err != nil {
			return fmt.Errorf("image prune: writing output: %w", err)
		}
	}
	return nil
}

func runSystemPrune(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("system prune does not accept arguments")
	}
	all, _ := invoked.Flags().GetBool("all")
	filter, _ := invoked.Flags().GetString("filter")
	force, _ := invoked.Flags().GetBool("force")
	volumes, _ := invoked.Flags().GetBool("volumes")
	service, err := systemPruneFactory()
	if err != nil {
		return err
	}
	options := observe.PruneOptions{
		All: all, Volumes: volumes, Filter: filter, Force: force, Interactive: stdinIsTerminal(),
	}
	if !force && options.Interactive {
		options.Confirm = func(ctx context.Context, targets []observe.PruneTarget) (bool, error) {
			counts := make(map[string]int)
			for _, target := range targets {
				counts[target.Kind]++
			}
			prompt := fmt.Sprintf("Remove %d resource(s) (%d image(s), %d jail(s), %d volume(s))? [y/N]: ",
				len(targets), counts[observe.PruneKindImage], counts[observe.PruneKindJail],
				counts[observe.PruneKindVolume])
			return confirmPrune(ctx, invoked, prompt)
		}
	}
	report, pruneErr := service.Prune(invoked.Context(), options)
	writeErr := writeSystemPruneReport(invoked.OutOrStdout(), report)
	return errors.Join(pruneErr, writeErr)
}

func writeSystemPruneReport(w io.Writer, report observe.PruneReport) error {
	for _, record := range report.Images {
		if _, err := fmt.Fprintf(w, "image %s\n", shortIdentity(record.Identity)); err != nil {
			return fmt.Errorf("system prune: writing output: %w", err)
		}
	}
	for _, record := range report.Volumes {
		if _, err := fmt.Fprintf(w, "volume %s\n", record.Name); err != nil {
			return fmt.Errorf("system prune: writing output: %w", err)
		}
	}
	for _, record := range report.Jails {
		if _, err := fmt.Fprintf(w, "jail %s %s\n", record.ID, record.Name); err != nil {
			return fmt.Errorf("system prune: writing output: %w", err)
		}
	}
	if len(report.Images)+len(report.Volumes)+len(report.Jails) == 0 {
		return nil
	}
	if !report.ReclaimedKnown {
		if _, err := fmt.Fprintln(w, "Reclaimed unavailable"); err != nil {
			return fmt.Errorf("system prune: writing output: %w", err)
		}
		return nil
	}
	if _, err := fmt.Fprintf(w, "Reclaimed %s\n", humanSizeBytes(report.ReclaimedBytes)); err != nil {
		return fmt.Errorf("system prune: writing output: %w", err)
	}
	return nil
}

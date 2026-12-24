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

// imagesService is the part of lifecycle.ImagesService the commands need.
type imagesService interface {
	List(ctx context.Context) ([]jail.Image, error)
	RemoveAll(ctx context.Context, refs []string) ([]jail.Image, error)
	Tag(ctx context.Context, source, target string) (jail.Image, error)
	History(ctx context.Context, ref string) ([]lifecycle.HistoryEntry, error)
}

// imagesFactory is a seam so command tests never touch the host.
var imagesFactory = func() (imagesService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}

	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	reconciler := lifecycle.NewReconciler(
		jail.New(hostRunner),
		zfs.New(hostRunner),
		store,
	).WithRedirects(network.NewPF(hostRunner))
	reconciler = withBuildReconcile(reconciler, hostRunner, cfg)
	return lifecycle.NewImages(store, zfs.New(hostRunner), reconciler), nil
}

func runImages(invoked *cobra.Command, args []string) error {
	if err := rejectImagesFlags(invoked); err != nil {
		return err
	}
	if len(args) != 0 {
		return fmt.Errorf("images does not accept arguments in Phase 1")
	}

	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	quiet, _ := invoked.Flags().GetBool("quiet")

	service, err := imagesFactory()
	if err != nil {
		return err
	}
	records, err := service.List(invoked.Context())
	if err != nil {
		return err
	}
	outputs := imageOutputs(records)
	if quiet {
		identities := make([]identityOutput, 0, len(outputs))
		values := make([]string, 0, len(outputs))
		for _, output := range outputs {
			identity := imageIdentityValue(output)
			identities = append(identities, identityOutput{Identity: identity})
			values = append(values, identity)
		}
		return renderQuiet(invoked.OutOrStdout(), invoked.Name(), formatValue, values, identityColumns(), identities)
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, imageListColumns(time.Now()), outputs)
}

func runRmi(invoked *cobra.Command, args []string) error {
	if err := rejectRmiFlags(invoked); err != nil {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("rmi needs at least one image reference")
	}

	service, err := imagesFactory()
	if err != nil {
		return err
	}
	removed, removeErr := service.RemoveAll(invoked.Context(), args)
	output := invoked.OutOrStdout()
	for _, record := range removed {
		fmt.Fprintln(output, shortIdentity(record.Identity))
	}
	return removeErr
}

func rejectImagesFlags(invoked *cobra.Command) error {
	for _, name := range []string{"all", "digests", "filter", "no-trunc"} {
		if invoked.Flags().Changed(name) {
			return fmt.Errorf("%s: --%s is not supported", invoked.Name(), name)
		}
	}
	return nil
}

func rejectRmiFlags(invoked *cobra.Command) error {
	for _, name := range []string{"force", "no-prune"} {
		if invoked.Flags().Changed(name) {
			return fmt.Errorf("%s: --%s is not supported in Phase 1", invoked.Name(), name)
		}
	}
	return nil
}

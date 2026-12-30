package command

import (
	"context"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// pullService is the part of image.Puller the command needs.
type pullService interface {
	Pull(ctx context.Context, ref string, options image.PullOptions) (jail.Image, error)
}

var newImageHelperMaterializer = func(
	client *helper.Client,
) (image.Materializer, error) {
	return helper.NewImageClient(client)
}

// pullFactory is a seam so command tests never touch the host.
var pullFactory = func() (pullService, image.PullOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, image.PullOptions{}, err
	}
	client, err := newHelperClient()
	if err != nil {
		return nil, image.PullOptions{}, err
	}
	materializer, err := newImageHelperMaterializer(client)
	if err != nil {
		return nil, image.PullOptions{}, err
	}
	service := image.NewPullerWithMaterializer(state.New(cfg.DataDir), materializer)
	return service, image.PullOptions{
		Mirror:      cfg.Templates.Mirror,
		DatasetRoot: cfg.ZFS.Dataset,
		DataDir:     cfg.DataDir,
	}, nil
}

func runPull(invoked *cobra.Command, args []string) error {
	if err := rejectPullFlags(invoked); err != nil {
		return err
	}
	if len(args) != 1 {
		return fmt.Errorf("pull needs exactly one image reference")
	}

	reconciler, err := reconcileFactory()
	if err != nil {
		return err
	}
	if _, err := reconciler.Reconcile(invoked.Context()); err != nil {
		return fmt.Errorf("reconciling state: %w", err)
	}

	service, options, err := pullFactory()
	if err != nil {
		return err
	}
	options.Progress = invoked.ErrOrStderr()

	record, err := service.Pull(invoked.Context(), args[0], options)
	if err != nil {
		return err
	}

	output := invoked.OutOrStdout()
	fmt.Fprintln(output, shortIdentity(record.Identity))
	fmt.Fprintln(output, record.Dataset)
	return nil
}

func rejectPullFlags(invoked *cobra.Command) error {
	for _, name := range []string{"all-tags", "disable-content-trust", "platform", "quiet"} {
		if invoked.Flags().Changed(name) {
			return fmt.Errorf("pull: --%s is not supported in Phase 1", name)
		}
	}
	return nil
}

// shortIdentity shortens the digest for display without changing the stored
// identity.
func shortIdentity(identity string) string {
	const marker = "@sha256:"
	at := strings.Index(identity, marker)
	if at < 0 {
		return identity
	}
	digest := identity[at+len(marker):]
	if len(digest) > 12 {
		digest = digest[:12]
	}
	return identity[:at+len(marker)] + digest
}

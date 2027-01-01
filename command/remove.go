package command

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/spf13/cobra"
)

// removeService is the part of lifecycle.RemoveService the command needs.
type removeService interface {
	RemoveAllWithOptions(ctx context.Context, refs []string, options lifecycle.RemoveOptions) error
}

// removeFactory is a seam so command tests never touch the host.
var removeFactory = func() (removeService, error) { return newHelperRemoveService() }

func runRemove(invoked *cobra.Command, args []string) error {
	if err := rejectRemoveFlags(invoked); err != nil {
		return err
	}
	volumes, _ := invoked.Flags().GetBool("volumes")
	service, err := removeFactory()
	if err != nil {
		return err
	}
	return service.RemoveAllWithOptions(invoked.Context(), args, lifecycle.RemoveOptions{Volumes: volumes})
}

func rejectRemoveFlags(invoked *cobra.Command) error {
	if invoked.Flags().Changed("force") {
		return fmt.Errorf("%s: --force is not supported", invoked.Name())
	}
	return nil
}

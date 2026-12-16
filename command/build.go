package command

import (
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/spf13/cobra"
)

// buildModeOptions extracts and validates the Phase 2 build-file mode flags.
// Build-engine integration follows in HP-047; rejecting the mutually exclusive
// flags here happens before any file read or host/state mutation.
func buildModeOptions(invoked *cobra.Command) (jailfile.DiscoveryOptions, error) {
	strictDocker, _ := invoked.Flags().GetBool("strict-docker-mode")
	strictBSD, _ := invoked.Flags().GetBool("strict-bsd-mode")
	if err := jailfile.ValidateFlags(strictDocker, strictBSD); err != nil {
		return jailfile.DiscoveryOptions{}, fmt.Errorf("build: %w", err)
	}
	return jailfile.DiscoveryOptions{
		StrictDocker: strictDocker,
		StrictBSD:    strictBSD,
	}, nil
}

func runBuild(invoked *cobra.Command, args []string) error {
	if _, err := buildModeOptions(invoked); err != nil {
		return err
	}
	return notImplemented(invoked, args)
}

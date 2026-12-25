package command

import "github.com/spf13/cobra"

// ── volume shorthands ───────────────────────────────────────────────────────

var volumesCommand = &cobra.Command{
	Use:   "volumes [OPTIONS]",
	Short: volumeListCommand.Short,
	Args:  cobra.NoArgs,
	RunE:  runVolumeList,
}

func configureVolumeShorthands() {
	addVolumeListFlags(volumesCommand)
}

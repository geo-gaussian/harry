package command

import "github.com/spf13/cobra"

// ── system shorthands ────────────────────────────────────────────────────────

var infoCommand = &cobra.Command{
	Use:   "info [OPTIONS]",
	Short: systemInfoCommand.Short,
	Args:  cobra.NoArgs,
	RunE:  runSystemInfo,
}

var inspectCommand = &cobra.Command{
	Use:   "inspect [OPTIONS] NAME|ID [NAME|ID...]",
	Short: "Return low-level information on a jail, image, volume or network",
	Args:  cobra.MinimumNArgs(1),
	RunE:  notImplemented,
}

var searchCommand = &cobra.Command{
	Use:   "search [OPTIONS] TERM",
	Short: "Search the registry for images",
	Args:  cobra.ExactArgs(1),
	RunE:  notImplemented,
}

var loginCommand = &cobra.Command{
	Use:   "login [OPTIONS] [SERVER]",
	Short: "Authenticate to a registry",
	Args:  cobra.MaximumNArgs(1),
	RunE:  notImplemented,
}

var logoutCommand = &cobra.Command{
	Use:   "logout [SERVER]",
	Short: "Log out from a registry",
	Args:  cobra.MaximumNArgs(1),
	RunE:  notImplemented,
}

func configureSystemShorthands() {
	// system shorthands
	infoCommand.Flags().StringP("format", "f", "", "Format output using a custom template")

	inspectCommand.Flags().StringP("format", "f", "", "Format output using a custom template")
	inspectCommand.Flags().BoolP("size", "s", false, "Display total file sizes if the type is jail")

	searchCommand.Flags().StringP("filter", "f", "", "Filter output based on conditions provided")
	searchCommand.Flags().String("format", "", "Format output using a custom template")
	searchCommand.Flags().Int("limit", 25, "Max number of search results")
	searchCommand.Flags().Bool("no-trunc", false, "Don't truncate output")

	loginCommand.Flags().StringP("password", "p", "", "Password")
	loginCommand.Flags().Bool("password-stdin", false, "Take the password from stdin")
	loginCommand.Flags().StringP("username", "u", "", "Username")
}

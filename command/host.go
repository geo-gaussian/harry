package command

import (
	"os"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/host"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// DefaultPFAnchor is the anchor host-setup verifies in the active ruleset.
const DefaultPFAnchor = "harry-potter"

// hostSetupFactory is a seam so the command tests never touch the host.
var hostSetupFactory = func(cmd *cobra.Command) (host.SetupService, host.SetupOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, host.SetupOptions{}, err
	}
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	force, _ := cmd.Flags().GetBool("force")
	yes, _ := cmd.Flags().GetBool("yes")

	hostRunner := runner.New()
	files := host.OSFileWriter{}
	pf := network.NewPF(hostRunner)
	service := host.NewSetup(
		host.NewProber(hostRunner),
		zfs.New(hostRunner),
		network.NewLoopback(hostRunner),
		pf,
		host.NewPFConf(files, pf),
		host.NewDevfsRules(files, host.NewDevfsReloader(hostRunner)),
		files,
		newSetupConfirmer(cmd, dryRun),
		runningAsRoot,
	)
	return service, host.SetupOptions{
		DatasetRoot:    cfg.ZFS.Dataset,
		Loopback:       cfg.Network.LoopbackInterface,
		Subnet:         cfg.Network.LoopbackSubnet,
		DataDir:        cfg.DataDir,
		Anchor:         DefaultPFAnchor,
		PFConfPath:     host.DefaultPFConfPath,
		DevfsRulesPath: host.DevfsRulesPath,
		DryRun:         dryRun,
		Force:          force,
		Yes:            yes,
	}, nil
}

// runningAsRoot is the privilege check the setup service receives.
func runningAsRoot() bool {
	return os.Geteuid() == 0
}

var hostSetupCommand = &cobra.Command{
	Use:   "host-setup",
	Short: "Prepare the host: datasets, loopback, pf and devfs managed blocks",
	Long: `Validate the host, show the exact planned changes and ask for confirmation.

The command checks the FreeBSD release, the dataset hierarchy, the data
directory, the pf anchor and the devfs ruleset, then creates the datasets, the
loopback address, its rc.conf.d block and the delimited harry-potter blocks in
/etc/pf.conf and /etc/devfs.rules when they are absent. Unrelated configuration
is preserved, changed files retain a .pre-harry-potter backup, pf.conf is
validated with pfctl -nf before replacement, and failures roll back. Pass
-y/--yes to skip confirmation; --dry-run writes nothing.`,
	Args: cobra.NoArgs,
	RunE: runHostSetup,
}

func runHostSetup(invoked *cobra.Command, _ []string) error {
	service, options, err := hostSetupFactory(invoked)
	if err != nil {
		return err
	}
	report, err := service.Setup(invoked.Context(), options)
	if err != nil {
		return err
	}
	if options.Yes {
		renderSetupPlan(invoked.OutOrStdout(), report.Checks, report.Changes, report.Warnings, options.DryRun)
	}
	return nil
}

func init() {
	hostSetupCommand.Flags().Bool("dry-run", false, "Report every intended change without applying it")
	hostSetupCommand.Flags().Bool("force", false, "Use a dataset root shared with a pool root or unrelated datasets")
	hostSetupCommand.Flags().BoolP("yes", "y", false, "Apply the planned changes without prompting")
	rootCommand.AddCommand(hostSetupCommand)
}

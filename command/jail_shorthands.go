package command

import "github.com/spf13/cobra"

// ── jail shorthands ──────────────────────────────────────────────────────────

var attachCommand = &cobra.Command{
	Use:   "attach [OPTIONS] JAIL",
	Short: jailAttachCommand.Short,
	Args:  cobra.ExactArgs(1),
	RunE:  runAttach,
}

var commitCommand = &cobra.Command{
	Use:   "commit [OPTIONS] JAIL [REPOSITORY[:TAG]]",
	Short: jailCommitCommand.Short,
	Args:  cobra.RangeArgs(1, 2),
	RunE:  runCommit,
}

var copyCommand = &cobra.Command{
	Use:   "cp [OPTIONS] JAIL:SRC_PATH DEST_PATH|-\tcp [OPTIONS] SRC_PATH|- JAIL:DEST_PATH",
	Short: jailCopyCommand.Short,
	Args:  cobra.ExactArgs(2),
	RunE:  runCopy,
}

var createCommand = &cobra.Command{
	Use:   "create [OPTIONS] IMAGE [COMMAND] [ARG...]",
	Short: jailCreateCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runCreate,
}

var diffCommand = &cobra.Command{
	Use:   "diff JAIL",
	Short: jailDiffCommand.Short,
	Args:  cobra.ExactArgs(1),
	RunE:  runDiff,
}

var eventsCommand = &cobra.Command{
	Use:   "events [OPTIONS]",
	Short: systemEventsCommand.Short,
	Args:  cobra.NoArgs,
	RunE:  runEvents,
}

var execCommand = &cobra.Command{
	Use:   "exec [OPTIONS] JAIL COMMAND [ARG...]",
	Short: jailExecCommand.Short,
	Args:  cobra.MinimumNArgs(2),
	RunE:  runExec,
}

var exportCommand = &cobra.Command{
	Use:   "export [OPTIONS] JAIL",
	Short: jailExportCommand.Short,
	Args:  cobra.ExactArgs(1),
	RunE:  notImplemented,
}

var killCommand = &cobra.Command{
	Use:   "kill [OPTIONS] JAIL [JAIL...]",
	Short: jailKillCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runKill,
}

var logsCommand = &cobra.Command{
	Use:   "logs [OPTIONS] JAIL",
	Short: jailLogsCommand.Short,
	Args:  cobra.ExactArgs(1),
	RunE:  runLogs,
}

var pauseCommand = &cobra.Command{
	Use:   "pause JAIL [JAIL...]",
	Short: jailPauseCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runPause,
}

var portCommand = &cobra.Command{
	Use:   "port JAIL [PRIVATE_PORT[/PROTO]]",
	Short: jailPortCommand.Short,
	Args:  cobra.RangeArgs(1, 2),
	RunE:  runPort,
}

var psCommand = &cobra.Command{
	Use:   "ps [OPTIONS]",
	Short: jailListCommand.Short,
	Args:  cobra.NoArgs,
	RunE:  runList,
}

var renameCommand = &cobra.Command{
	Use:   "rename JAIL NEW_NAME",
	Short: jailRenameCommand.Short,
	Args:  cobra.ExactArgs(2),
	RunE:  runRename,
}

var restartCommand = &cobra.Command{
	Use:   "restart [OPTIONS] JAIL [JAIL...]",
	Short: jailRestartCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runRestart,
}

var removeCommand = &cobra.Command{
	Use:   "rm [OPTIONS] JAIL [JAIL...]",
	Short: jailRemoveCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runRemove,
}

var runCommand = &cobra.Command{
	Use:   "run [OPTIONS] IMAGE [COMMAND] [ARG...]",
	Short: jailRunCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runJail,
}

var startCommand = &cobra.Command{
	Use:   "start [OPTIONS] JAIL [JAIL...]",
	Short: jailStartCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runStart,
}

var statsCommand = &cobra.Command{
	Use:   "stats [OPTIONS] [JAIL...]",
	Short: jailStatsCommand.Short,
	RunE:  runStats,
}

var stopCommand = &cobra.Command{
	Use:   "stop [OPTIONS] JAIL [JAIL...]",
	Short: jailStopCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runStop,
}

var topCommand = &cobra.Command{
	Use:   "top JAIL [ps OPTIONS]",
	Short: jailTopCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runTop,
}

var unpauseCommand = &cobra.Command{
	Use:   "unpause JAIL [JAIL...]",
	Short: jailUnpauseCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runUnpause,
}

var updateCommand = &cobra.Command{
	Use:   "update [OPTIONS] JAIL [JAIL...]",
	Short: jailUpdateCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runUpdate,
}

var waitCommand = &cobra.Command{
	Use:   "wait JAIL [JAIL...]",
	Short: jailWaitCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runWait,
}

func configureJailShorthands() {
	// jail shorthands — reuse shared flag helpers
	addJailRunFlags(runCommand)
	addJailRunFlags(createCommand)
	runCommand.Flags().SetInterspersed(false)
	createCommand.Flags().SetInterspersed(false)
	addJailListFlags(psCommand)
	portCommand.Flags().String("format", "", "Format output using a custom template")
	addJailLogsFlags(logsCommand)
	addJailExecFlags(execCommand)
	execCommand.Flags().SetInterspersed(false)
	addJailStopFlags(stopCommand)
	addJailStopFlags(restartCommand)
	topCommand.Flags().SetInterspersed(false)
	addJailRemoveFlags(removeCommand)

	attachCommand.Flags().String("detach-keys", "", "Override the key sequence for detaching")
	attachCommand.Flags().Bool("no-stdin", false, "Do not attach STDIN")
	attachCommand.Flags().Bool("sig-proxy", true, "Proxy all received signals to the process")

	commitCommand.Flags().StringP("author", "a", "", "Author")
	commitCommand.Flags().StringSliceP("change", "c", nil, "Apply a Jailfile instruction to the created image")
	commitCommand.Flags().StringP("message", "m", "", "Commit message")
	commitCommand.Flags().BoolP("pause", "p", true, "Pause jail during commit")
	diffCommand.Flags().String("format", "", "Format output using a custom template")

	copyCommand.Flags().BoolP("archive", "a", false, "Archive mode (copy all uid/gid information)")
	copyCommand.Flags().BoolP("follow-link", "L", false, "Always follow symbol link in SRC_PATH")
	copyCommand.Flags().BoolP("quiet", "q", false, "Suppress progress output during copy")

	eventsCommand.Flags().StringP("filter", "f", "", "Filter events based on conditions provided")
	eventsCommand.Flags().String("format", "", "Format output using a custom template")
	eventsCommand.Flags().String("since", "", "Show all events created since timestamp")
	eventsCommand.Flags().String("until", "", "Stream events until this timestamp")

	exportCommand.Flags().StringP("output", "o", "", "Write to a file, instead of STDOUT")

	killCommand.Flags().StringP("signal", "s", "SIGKILL", "Signal to send to the jail")

	startCommand.Flags().BoolP("attach", "a", false, "Attach STDOUT/STDERR and forward signals")
	startCommand.Flags().String("detach-keys", "", "Override the key sequence for detaching")
	startCommand.Flags().BoolP("interactive", "i", false, "Attach jail's STDIN")

	statsCommand.Flags().BoolP("all", "a", false, "Show all jails (default shows just running)")
	statsCommand.Flags().String("format", "", "Format output using a custom template")
	statsCommand.Flags().Bool("no-stream", false, "Disable streaming stats and only pull the first result")
	statsCommand.Flags().Bool("no-trunc", false, "Do not truncate output")

	updateCommand.Flags().String("cpus", "", "Number of CPUs (RCTL limit)")
	updateCommand.Flags().String("cpuset-cpus", "", "CPUs in which to allow execution")
	updateCommand.Flags().StringP("memory", "m", "", "Memory limit")
	updateCommand.Flags().String("memory-swap", "", "Swap limit")
	updateCommand.Flags().String("pids-limit", "", "Tune process limits via RCTL")
	updateCommand.Flags().String("restart", "", "Restart policy to apply")
}

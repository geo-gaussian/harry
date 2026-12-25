package command

// Top-level shorthand commands that mirror their management-command equivalents.
// Each delegates to the same RunE as the canonical subcommand and shares its
// flag set via the addJail*/addImage* helpers defined in jail.go and image.go.

func init() {
	configureJailShorthands()
	configureImageShorthands()
	configureSystemShorthands()
	configureVolumeShorthands()

	rootCommand.AddCommand(
		// jail shorthands
		attachCommand,
		commitCommand,
		copyCommand,
		createCommand,
		diffCommand,
		eventsCommand,
		execCommand,
		exportCommand,
		killCommand,
		logsCommand,
		pauseCommand,
		portCommand,
		psCommand,
		renameCommand,
		restartCommand,
		removeCommand,
		runCommand,
		startCommand,
		statsCommand,
		stopCommand,
		topCommand,
		unpauseCommand,
		updateCommand,
		waitCommand,
		// image shorthands
		buildCommand,
		historyCommand,
		imagesCommand,
		importCommand,
		loadCommand,
		pullCommand,
		pushCommand,
		removeImageCommand,
		saveCommand,
		tagCommand,
		// system shorthands
		infoCommand,
		inspectCommand,
		loginCommand,
		logoutCommand,
		searchCommand,
		// volume shorthands
		volumesCommand,
	)
}

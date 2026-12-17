package command

import "github.com/spf13/cobra"

// ── image shorthands ─────────────────────────────────────────────────────────

var buildCommand = &cobra.Command{
	Use:   "build [OPTIONS] PATH | URL | -",
	Short: imageBuildCommand.Short,
	Args:  cobra.MaximumNArgs(1),
	RunE:  runBuild,
}

var historyCommand = &cobra.Command{
	Use:   "history [OPTIONS] IMAGE",
	Short: imageHistoryCommand.Short,
	Args:  cobra.ExactArgs(1),
	RunE:  notImplemented,
}

var imagesCommand = &cobra.Command{
	Use:   "images [OPTIONS]",
	Short: imageListCommand.Short,
	Args:  cobra.NoArgs,
	RunE:  runImages,
}

var importCommand = &cobra.Command{
	Use:   "import [OPTIONS] file|URL|- [REPOSITORY[:TAG]]",
	Short: imageImportCommand.Short,
	Args:  cobra.RangeArgs(1, 2),
	RunE:  notImplemented,
}

var loadCommand = &cobra.Command{
	Use:   "load [OPTIONS]",
	Short: imageLoadCommand.Short,
	RunE:  notImplemented,
}

var pullCommand = &cobra.Command{
	Use:   "pull [OPTIONS] NAME[:TAG|@DIGEST]",
	Short: imagePullCommand.Short,
	Args:  cobra.ExactArgs(1),
	RunE:  runPull,
}

var pushCommand = &cobra.Command{
	Use:   "push [OPTIONS] NAME[:TAG]",
	Short: imagePushCommand.Short,
	Args:  cobra.ExactArgs(1),
	RunE:  notImplemented,
}

var removeImageCommand = &cobra.Command{
	Use:   "rmi [OPTIONS] IMAGE [IMAGE...]",
	Short: imageRemoveCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  runRmi,
}

var saveCommand = &cobra.Command{
	Use:   "save [OPTIONS] IMAGE [IMAGE...]",
	Short: imageSaveCommand.Short,
	Args:  cobra.MinimumNArgs(1),
	RunE:  notImplemented,
}

var tagCommand = &cobra.Command{
	Use:   "tag SOURCE_IMAGE[:TAG] TARGET_IMAGE[:TAG]",
	Short: imageTagCommand.Short,
	Args:  cobra.ExactArgs(2),
	RunE:  notImplemented,
}

func configureImageShorthands() {
	// image shorthands
	addImageBuildFlags(buildCommand)
	addImageListFlags(imagesCommand)

	historyCommand.Flags().String("format", "", "Format output using a custom template")
	historyCommand.Flags().Bool("human", true, "Print sizes and dates in human readable format")
	historyCommand.Flags().Bool("no-trunc", false, "Don't truncate output")
	historyCommand.Flags().BoolP("quiet", "q", false, "Only show image IDs")

	importCommand.Flags().StringSliceP("change", "c", nil, "Apply Jailfile instruction to the created image")
	importCommand.Flags().StringP("message", "m", "", "Set commit message for imported image")
	importCommand.Flags().String("platform", "", "Set platform if image is multi-platform capable")

	loadCommand.Flags().StringP("input", "i", "", "Read from tar archive file, instead of STDIN")
	loadCommand.Flags().BoolP("quiet", "q", false, "Suppress the load output")

	pullCommand.Flags().BoolP("all-tags", "a", false, "Download all tagged images in the repository")
	pullCommand.Flags().Bool("disable-content-trust", true, "Skip image verification")
	pullCommand.Flags().String("platform", "", "Set platform if image is multi-platform capable")
	pullCommand.Flags().BoolP("quiet", "q", false, "Suppress verbose output")

	pushCommand.Flags().BoolP("all-tags", "a", false, "Push all tags of an image to the registry")
	pushCommand.Flags().Bool("disable-content-trust", true, "Skip image signing")
	pushCommand.Flags().BoolP("quiet", "q", false, "Suppress verbose output")

	removeImageCommand.Flags().BoolP("force", "f", false, "Force removal of the image")
	removeImageCommand.Flags().Bool("no-prune", false, "Do not delete untagged parents")

	saveCommand.Flags().StringP("output", "o", "", "Write to a file, instead of STDOUT")
}

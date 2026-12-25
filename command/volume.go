package command

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type volumeService interface {
	List(ctx context.Context) ([]volumeOutputRecord, error)
	Inspect(ctx context.Context, refs []string) ([]volumeOutputRecord, error)
}

// volumeFactory is a seam so command tests never touch host storage.
var volumeFactory = func() (volumeService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	return &stateVolumeService{store: state.New(cfg.DataDir)}, nil
}

var (
	errVolumeNotFound  = errors.New("volume not found")
	errVolumeAmbiguous = errors.New("volume reference is ambiguous")
)

type stateVolumeService struct {
	store state.Store
}

func (s *stateVolumeService) List(ctx context.Context) ([]volumeOutputRecord, error) {
	volumes, jails, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(volumes, func(i, j int) bool { return volumes[i].Name < volumes[j].Name })
	return volumeOutputs(volumes, jails), nil
}

func (s *stateVolumeService) Inspect(ctx context.Context, refs []string) ([]volumeOutputRecord, error) {
	volumes, jails, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	outputs := make([]volumeOutputRecord, 0, len(refs))
	for _, ref := range refs {
		matches := make([]jail.Volume, 0, 1)
		for _, volume := range volumes {
			if volume.Name == ref || volume.ID == ref {
				matches = append(matches, volume)
			}
		}
		switch len(matches) {
		case 0:
			return nil, fmt.Errorf("%w: %s", errVolumeNotFound, ref)
		case 1:
			outputs = append(outputs, volumeOutput(matches[0], jails))
		default:
			return nil, fmt.Errorf("%w: %s", errVolumeAmbiguous, ref)
		}
	}
	return outputs, nil
}

func (s *stateVolumeService) load(ctx context.Context) ([]jail.Volume, []jail.Jail, error) {
	volumes, err := s.store.LoadVolumes(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("loading volumes: %w", err)
	}
	jails, err := s.store.LoadJails(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("loading jails: %w", err)
	}
	return append([]jail.Volume(nil), volumes.Volumes...), append([]jail.Jail(nil), jails.Jails...), nil
}

func runVolumeList(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("volume ls does not accept arguments")
	}
	if invoked.Flags().Changed("cluster") {
		return fmt.Errorf("%s: --cluster is not supported", invoked.Name())
	}
	filterValue, _ := invoked.Flags().GetString("filter")
	filter, err := parseVolumeFilter(filterValue)
	if err != nil {
		return err
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	quiet, _ := invoked.Flags().GetBool("quiet")
	service, err := volumeFactory()
	if err != nil {
		return err
	}
	outputs, err := service.List(invoked.Context())
	if err != nil {
		return err
	}
	outputs = filterVolumeOutputs(outputs, filter)
	if quiet {
		names := make([]nameOutput, 0, len(outputs))
		values := make([]string, 0, len(outputs))
		for _, output := range outputs {
			names = append(names, nameOutput{Name: output.Name})
			values = append(values, output.Name)
		}
		return renderQuiet(invoked.OutOrStdout(), invoked.Name(), formatValue, values, nameColumns(), names)
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, volumeListColumns(), outputs)
}

func runVolumeInspect(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("volume inspect requires at least one volume")
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	service, err := volumeFactory()
	if err != nil {
		return err
	}
	outputs, err := service.Inspect(invoked.Context(), args)
	if err != nil {
		return err
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, volumeInspectColumns(), outputs)
}

var volumeCommand = &cobra.Command{
	Use:     "volume",
	Short:   "Manage volumes",
	Aliases: []string{"vol"},
}

// ── subcommands ──────────────────────────────────────────────────────────────

var volumeCreateCommand = &cobra.Command{
	Use:   "create [OPTIONS] [VOLUME]",
	Short: "Create a volume",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runVolumeCreate,
}

var volumeInspectCommand = &cobra.Command{
	Use:   "inspect [OPTIONS] VOLUME [VOLUME...]",
	Short: "Display detailed information on one or more volumes",
	Args:  cobra.MinimumNArgs(1),
	RunE:  runVolumeInspect,
}

var volumeListCommand = &cobra.Command{
	Use:     "ls [OPTIONS]",
	Aliases: []string{"list"},
	Short:   "List volumes",
	Args:    cobra.NoArgs,
	RunE:    runVolumeList,
}

var volumePruneCommand = &cobra.Command{
	Use:   "prune [OPTIONS]",
	Short: "Remove unused local volumes",
	RunE:  notImplemented,
}

var volumeRemoveCommand = &cobra.Command{
	Use:     "rm [OPTIONS] VOLUME [VOLUME...]",
	Aliases: []string{"remove"},
	Short:   "Remove one or more volumes",
	Args:    cobra.MinimumNArgs(1),
	RunE:    runVolumeRemove,
}

func addVolumeListFlags(target *cobra.Command) {
	target.Flags().String("cluster", "", "Display only cluster volumes and use cluster volume list formatting")
	target.Flags().StringP("filter", "f", "", "Provide filter values (e.g. 'dangling=true')")
	target.Flags().String("format", "", "Format output using a custom template")
	target.Flags().BoolP("quiet", "q", false, "Only display volume names")
}

func init() {
	volumeCreateCommand.Flags().StringP("driver", "d", "local", "Specify volume driver name")
	volumeCreateCommand.Flags().StringSlice("label", nil, "Set metadata for a volume")
	volumeCreateCommand.Flags().StringToStringP("opt", "o", nil, "Set driver specific options")

	volumeInspectCommand.Flags().StringP("format", "f", "", "Format output using a custom template")

	addVolumeListFlags(volumeListCommand)

	volumePruneCommand.Flags().BoolP("all", "a", false, "Remove all unused volumes, not just anonymous ones")
	volumePruneCommand.Flags().String("filter", "", "Provide filter values (e.g. 'label=<label>')")
	volumePruneCommand.Flags().BoolP("force", "f", false, "Do not prompt for confirmation")

	volumeRemoveCommand.Flags().BoolP("force", "f", false, "Force the removal of one or more volumes")

	volumeCommand.AddCommand(
		volumeCreateCommand,
		volumeInspectCommand,
		volumeListCommand,
		volumePruneCommand,
		volumeRemoveCommand,
	)
	rootCommand.AddCommand(volumeCommand)
}

package command

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/format"
	"github.com/geo-gaussian/harry-potter/internal/host"
	"github.com/geo-gaussian/harry-potter/internal/observe"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type systemService interface {
	DiskUsage(ctx context.Context) (observe.DiskUsage, error)
	HostInfo(ctx context.Context) (observe.HostInfo, error)
}

// systemFactory is a seam so command tests never touch the host.
var systemFactory = func() (systemService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	return observe.NewSystemReader(store, zfs.New(hostRunner), hostRunner, host.NewProber(hostRunner), Version), nil
}

var systemCommand = &cobra.Command{
	Use:   "system",
	Short: "Manage harry-potter",
}

// ── subcommands ──────────────────────────────────────────────────────────────

var systemDiskUsageCommand = &cobra.Command{
	Use:   "df [OPTIONS]",
	Short: "Show harry-potter disk usage",
	Args:  cobra.NoArgs,
	RunE:  runSystemDF,
}

var systemEventsCommand = &cobra.Command{
	Use:     "events [OPTIONS]",
	Aliases: []string{"ev"},
	Short:   "Get real time events from the server",
	Args:    cobra.NoArgs,
	RunE:    runEvents,
}

var systemInfoCommand = &cobra.Command{
	Use:   "info [OPTIONS]",
	Short: "Display system-wide information",
	Args:  cobra.NoArgs,
	RunE:  runSystemInfo,
}

var systemPruneCommand = &cobra.Command{
	Use:   "prune [OPTIONS]",
	Short: "Remove unused data",
	RunE:  notImplemented,
}

func init() {
	systemDiskUsageCommand.Flags().String("format", "", "Format output using a custom template")
	systemDiskUsageCommand.Flags().BoolP("verbose", "v", false, "Show detailed information on space usage")

	systemEventsCommand.Flags().StringP("filter", "f", "", "Filter events based on conditions provided")
	systemEventsCommand.Flags().String("format", "", "Format output using a custom template")
	systemEventsCommand.Flags().String("since", "", "Show all events created since timestamp")
	systemEventsCommand.Flags().String("until", "", "Stream events until this timestamp")

	systemInfoCommand.Flags().StringP("format", "f", "", "Format output using a custom template")

	systemPruneCommand.Flags().BoolP("all", "a", false, "Remove all unused images not just dangling ones")
	systemPruneCommand.Flags().String("filter", "", "Provide filter values (e.g. 'label=<key>=<value>')")
	systemPruneCommand.Flags().BoolP("force", "f", false, "Do not prompt for confirmation")
	systemPruneCommand.Flags().Bool("volumes", false, "Prune anonymous volumes")

	systemCommand.AddCommand(
		systemDiskUsageCommand,
		systemEventsCommand,
		systemInfoCommand,
		systemPruneCommand,
	)
	rootCommand.AddCommand(systemCommand)
}

type dfSectionRow struct {
	Section     string `json:"section"`
	Items       string `json:"items"`
	Total       string `json:"total"`
	Reclaimable string `json:"reclaimable"`
	Status      string `json:"status"`
}

type dfItemRow struct {
	Section     string `json:"section"`
	Name        string `json:"name"`
	Size        string `json:"size"`
	Reclaimable string `json:"reclaimable"`
	Status      string `json:"status"`
}

type infoRow struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Status string `json:"status"`
}

func runSystemDF(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("df: unexpected arguments")
	}
	verbose, _ := invoked.Flags().GetBool("verbose")
	formatValue, _ := invoked.Flags().GetString("format")
	if _, _, err := format.ParseFormat(formatValue); err != nil {
		return fmt.Errorf("df: %w", err)
	}
	service, err := systemFactory()
	if err != nil {
		return err
	}
	usage, queryErr := service.DiskUsage(invoked.Context())
	if queryErr != nil && diskUsageEmpty(usage) {
		return queryErr
	}
	if err := renderDiskUsage(invoked.OutOrStdout(), formatValue, usage, verbose); err != nil {
		return fmt.Errorf("df: %w", err)
	}
	return queryErr
}

func diskUsageEmpty(usage observe.DiskUsage) bool {
	return usage.Images.Status == "" && usage.Jails.Status == "" &&
		usage.Layers.Status == "" && usage.Volumes.Status == ""
}

func renderDiskUsage(w io.Writer, formatValue string, usage observe.DiskUsage, verbose bool) error {
	mode, template, err := format.ParseFormat(formatValue)
	if err != nil {
		return err
	}
	if mode != format.ModeTable {
		formatter := format.New(nil)
		formatter.Template = template
		return formatter.Render(w, mode, usage)
	}
	if verbose {
		formatter := format.New([]format.Column{
			{Header: "SECTION", Field: "section"},
			{Header: "NAME", Field: "name"},
			{Header: "SIZE", Field: "size"},
			{Header: "RECLAIMABLE", Field: "reclaimable"},
			{Header: "STATUS", Field: "status"},
		})
		return formatter.Render(w, format.ModeTable, dfItemRows(usage))
	}
	formatter := format.New([]format.Column{
		{Header: "SECTION", Field: "section"},
		{Header: "ITEMS", Field: "items"},
		{Header: "TOTAL", Field: "total"},
		{Header: "RECLAIMABLE", Field: "reclaimable"},
		{Header: "STATUS", Field: "status"},
	})
	return formatter.Render(w, format.ModeTable, dfSectionRows(usage))
}

func dfSectionRows(usage observe.DiskUsage) []dfSectionRow {
	sections := []observe.UsageSection{usage.Images, usage.Jails, usage.Layers, usage.Volumes}
	rows := make([]dfSectionRow, 0, len(sections))
	for _, section := range sections {
		rows = append(rows, dfSectionRow{
			Section: section.Name, Items: strconv.Itoa(len(section.Items)),
			Total: section.Total, Reclaimable: section.Reclaimable, Status: section.Status,
		})
	}
	return rows
}

func dfItemRows(usage observe.DiskUsage) []dfItemRow {
	sections := []observe.UsageSection{usage.Images, usage.Jails, usage.Layers, usage.Volumes}
	rows := make([]dfItemRow, 0)
	for _, section := range sections {
		for _, item := range section.Items {
			reclaimable := "no"
			if item.Reclaimable {
				reclaimable = "yes"
			}
			rows = append(rows, dfItemRow{
				Section: section.Name, Name: item.Name, Size: item.Size,
				Reclaimable: reclaimable, Status: item.Status,
			})
		}
	}
	return rows
}

func runSystemInfo(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("info: unexpected arguments")
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if _, _, err := format.ParseFormat(formatValue); err != nil {
		return fmt.Errorf("info: %w", err)
	}
	service, err := systemFactory()
	if err != nil {
		return err
	}
	info, queryErr := service.HostInfo(invoked.Context())
	if queryErr != nil && info == (observe.HostInfo{}) {
		return queryErr
	}
	if err := renderHostInfo(invoked.OutOrStdout(), formatValue, info); err != nil {
		return fmt.Errorf("info: %w", err)
	}
	return queryErr
}

func renderHostInfo(w io.Writer, formatValue string, info observe.HostInfo) error {
	mode, template, err := format.ParseFormat(formatValue)
	if err != nil {
		return err
	}
	if mode != format.ModeTable {
		formatter := format.New(nil)
		formatter.Template = template
		return formatter.Render(w, mode, info)
	}
	formatter := format.New([]format.Column{
		{Header: "SECTION", Field: "name"},
		{Header: "VALUE", Field: "value"},
		{Header: "STATUS", Field: "status"},
	})
	return formatter.Render(w, format.ModeTable, infoRows(info))
}

func infoRows(info observe.HostInfo) []infoRow {
	entries := []struct {
		name  string
		value observe.InfoValue
	}{
		{"version", info.Version},
		{"release", info.Release},
		{"architecture", info.Architecture},
		{"runtime", info.Runtime},
		{"cpu_model", info.CPUModel},
		{"cpu_count", info.CPUCount},
		{"memory_total", info.MemoryTotal},
		{"zfs", info.ZFS},
		{"jails", info.Jails},
		{"pf", info.PF},
		{"rctl", info.RCTL},
	}
	rows := make([]infoRow, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, infoRow{Name: entry.name, Value: entry.value.Value, Status: entry.value.Status})
	}
	return rows
}

package lifecycle

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/geo-gaussian/harry/internal/jail"
)

// ReconcileService lists corrected jail records.
type ReconcileService interface {
	Reconcile(ctx context.Context) ([]jail.Jail, error)
}

// PS lists jails from reconciled state.
type PS struct {
	reconciler ReconcileService
}

// NewPS returns a ps service over a reconciler.
func NewPS(reconciler ReconcileService) *PS {
	return &PS{reconciler: reconciler}
}

// List returns running and exited records, or every record with all.
func (p *PS) List(ctx context.Context, all bool) ([]jail.Jail, error) {
	records, err := p.reconciler.Reconcile(ctx)
	if err != nil {
		return nil, err
	}

	visible := make([]jail.Jail, 0, len(records))
	for _, record := range records {
		if all || record.State == jail.StateRunning || record.State == jail.StateExited {
			visible = append(visible, record)
		}
	}
	sort.Slice(visible, func(i, j int) bool {
		return visible[i].ID < visible[j].ID
	})
	return visible, nil
}

// Render writes the stable ps table.
func Render(w io.Writer, records []jail.Jail) error {
	ordered := append([]jail.Jail(nil), records...)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].ID < ordered[j].ID
	})

	table := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "ID\tNAME\tIMAGE\tIP\tPORTS\tSTATUS\tRESOURCES\tAPPLIED")
	for _, record := range ordered {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			record.ID,
			record.Name,
			imageName(record.Image),
			dash(record.Address),
			formatPorts(record.Ports),
			stateLabel(record),
			formatResources(record.Resources),
			formatResources(record.AppliedResources),
		)
	}
	return table.Flush()
}

func formatResources(config jail.ResourceConfig) string {
	parts := make([]string, 0, 5)
	if config.CPUs != "" {
		parts = append(parts, "cpus="+config.CPUs)
	}
	if config.CPUSetCPUs != "" {
		parts = append(parts, "cpuset_cpus="+config.CPUSetCPUs)
	}
	if config.Memory != "" {
		parts = append(parts, "memory="+config.Memory)
	}
	if config.MemorySwap != "" {
		parts = append(parts, "memory_swap="+config.MemorySwap)
	}
	if config.PidsLimit > 0 {
		parts = append(parts, "pids_limit="+fmt.Sprint(config.PidsLimit))
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}

func stateLabel(record jail.Jail) string {
	if record.State == jail.StateExited && record.ExitCode != nil {
		return fmt.Sprintf("%s (%d)", record.State, *record.ExitCode)
	}
	return string(record.State)
}

func imageName(image jail.ImageRef) string {
	switch {
	case image.Repository != "" && image.Tag != "":
		return image.Repository + ":" + image.Tag
	case image.Repository != "":
		return image.Repository
	case image.Tag != "":
		return image.Tag
	default:
		return "-"
	}
}

func formatPorts(ports []jail.PortBinding) string {
	if len(ports) == 0 {
		return "-"
	}
	formatted := make([]string, 0, len(ports))
	for _, port := range ports {
		host := port.HostPort
		if port.HostIP != "" && port.HostIP != "0.0.0.0" {
			host = port.HostIP + ":" + host
		}
		protocol := port.Protocol
		if protocol == "" {
			protocol = "tcp"
		}
		formatted = append(formatted, host+"->"+port.JailPort+"/"+protocol)
	}
	return strings.Join(formatted, ",")
}

func dash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

package observe

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

// Unavailable marks a statistic or limit the host could not expose.
const Unavailable = "unavailable"

// ResourceValue carries one measured usage and applied limit pair.
type ResourceValue struct {
	Usage string `json:"usage"`
	Limit string `json:"limit"`
}

// StatsRecord is one jail's sampled resource statistics.
type StatsRecord struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	State     string        `json:"state"`
	CPU       ResourceValue `json:"cpu"`
	Memory    ResourceValue `json:"memory"`
	Processes ResourceValue `json:"processes"`
}

// StatsReader samples jail statistics from persisted records and host ps.
type StatsReader struct {
	store    state.Store
	jails    jail.Manager
	runner   runner.CommandRunner
	psBinary string
}

// NewStatsReader returns a synchronous stats reader.
func NewStatsReader(store state.Store, jails jail.Manager, commandRunner runner.CommandRunner) *StatsReader {
	return &StatsReader{store: store, jails: jails, runner: commandRunner, psBinary: "/bin/ps"}
}

// Stats returns statistics for named jails in argument order, or running (or
// all with all=true) records in deterministic order. Unavailable host fields
// are marked explicitly rather than zero-filled.
func (s *StatsReader) Stats(ctx context.Context, refs []string, all bool) ([]StatsRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := s.store.LoadJails(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading jails: %w", err)
	}
	targets, err := selectStatsTargets(file.Jails, refs, all)
	if err != nil {
		return nil, err
	}
	runtimes := make(map[string]jail.Runtime)
	hasRunning := false
	for _, record := range targets {
		if record.State == jail.StateRunning {
			hasRunning = true
			break
		}
	}
	if hasRunning {
		listed, listErr := s.jails.List(ctx)
		if listErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		} else {
			for _, runtime := range listed {
				runtimes[runtime.Name] = runtime
			}
		}
	}
	results := make([]StatsRecord, 0, len(targets))
	for _, record := range targets {
		result := StatsRecord{
			ID:    record.ID,
			Name:  record.Name,
			State: string(record.State),
			CPU: ResourceValue{
				Usage: Unavailable,
				Limit: firstNonEmpty(record.AppliedResources.CPUs, record.Resources.CPUs, Unavailable),
			},
			Memory: ResourceValue{
				Usage: Unavailable,
				Limit: firstNonEmpty(record.AppliedResources.Memory, record.Resources.Memory, Unavailable),
			},
			Processes: ResourceValue{
				Usage: Unavailable,
				Limit: pidsLimit(record),
			},
		}
		if record.State == jail.StateRunning {
			if runtime, ok := runtimes[record.Name]; ok {
				usage, sampleErr := s.sample(ctx, runtime.JID)
				if sampleErr == nil {
					result.CPU.Usage = usage.cpu
					result.Memory.Usage = usage.memory
					result.Processes.Usage = usage.processes
				} else if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
		}
		results = append(results, result)
	}
	return results, nil
}

func selectStatsTargets(records []jail.Jail, refs []string, all bool) ([]jail.Jail, error) {
	if len(refs) > 0 {
		targets := make([]jail.Jail, 0, len(refs))
		for _, ref := range refs {
			record, ok := resolveJail(records, ref)
			if !ok {
				return nil, fmt.Errorf("%w: %s", ErrJailNotFound, ref)
			}
			targets = append(targets, record)
		}
		return targets, nil
	}
	targets := make([]jail.Jail, 0, len(records))
	for _, record := range records {
		if all || record.State == jail.StateRunning {
			targets = append(targets, record)
		}
	}
	sort.SliceStable(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
	return targets, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return Unavailable
}

func pidsLimit(record jail.Jail) string {
	if record.AppliedResources.PidsLimit > 0 {
		return strconv.FormatInt(record.AppliedResources.PidsLimit, 10)
	}
	if record.Resources.PidsLimit > 0 {
		return strconv.FormatInt(record.Resources.PidsLimit, 10)
	}
	return Unavailable
}

type statsUsage struct {
	cpu, memory, processes string
}

func (s *StatsReader) sample(ctx context.Context, jid int) (statsUsage, error) {
	if jid <= 0 {
		return statsUsage{}, errors.New("jail has no live JID")
	}
	result, err := s.runner.Run(ctx, s.psBinary, "-J", strconv.Itoa(jid), "-o", "%cpu=", "-o", "rss=")
	if err != nil {
		return statsUsage{}, err
	}
	if result.ExitCode != 0 {
		return statsUsage{}, fmt.Errorf("ps exited with status %d", result.ExitCode)
	}
	trimmed := strings.TrimSpace(string(result.Stdout))
	if trimmed == "" {
		return statsUsage{}, errors.New("ps returned no processes")
	}
	var cpuTotal float64
	var memoryTotal int64
	count := 0
	for _, line := range strings.Split(trimmed, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return statsUsage{}, fmt.Errorf("malformed ps output %q", line)
		}
		cpu, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			return statsUsage{}, fmt.Errorf("parsing ps cpu: %w", err)
		}
		memory, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return statsUsage{}, fmt.Errorf("parsing ps memory: %w", err)
		}
		cpuTotal += cpu
		memoryTotal += memory
		count++
	}
	return statsUsage{
		cpu:       fmt.Sprintf("%.2f%%", cpuTotal),
		memory:    strconv.FormatInt(memoryTotal, 10) + "K",
		processes: strconv.Itoa(count),
	}, nil
}

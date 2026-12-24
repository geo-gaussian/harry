package observe

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/host"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

// Inspection section statuses.
const (
	StatusAvailable   = "available"
	StatusPartial     = "partial"
	StatusUnavailable = "unavailable"
)

// ErrHostInfoUnavailable reports that no primary host facts could be queried.
var ErrHostInfoUnavailable = errors.New("host information unavailable")

// UsageItem is one measured image, jail, layer or volume dataset.
type UsageItem struct {
	Name        string `json:"name"`
	Size        string `json:"size"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	Reclaimable bool   `json:"reclaimable,omitempty"`
	Status      string `json:"status"`
}

// UsageSection is one disk usage breakdown.
type UsageSection struct {
	Name             string      `json:"name"`
	Status           string      `json:"status"`
	Total            string      `json:"total"`
	TotalBytes       int64       `json:"total_bytes,omitempty"`
	Reclaimable      string      `json:"reclaimable"`
	ReclaimableBytes int64       `json:"reclaimable_bytes,omitempty"`
	Items            []UsageItem `json:"items"`
}

// DiskUsage is the typed system df result.
type DiskUsage struct {
	Images  UsageSection `json:"images"`
	Jails   UsageSection `json:"jails"`
	Layers  UsageSection `json:"layers"`
	Volumes UsageSection `json:"volumes"`
}

// InfoValue is one labelled system info fact with an availability status.
type InfoValue struct {
	Value  string `json:"value"`
	Status string `json:"status"`
}

// HostInfo is the typed system info result.
type HostInfo struct {
	Version      InfoValue `json:"version"`
	Release      InfoValue `json:"release"`
	Architecture InfoValue `json:"architecture"`
	Runtime      InfoValue `json:"runtime"`
	CPUModel     InfoValue `json:"cpu_model"`
	CPUCount     InfoValue `json:"cpu_count"`
	MemoryTotal  InfoValue `json:"memory_total"`
	ZFS          InfoValue `json:"zfs"`
	Jails        InfoValue `json:"jails"`
	PF           InfoValue `json:"pf"`
	RCTL         InfoValue `json:"rctl"`
}

// SystemReader performs synchronous host and state inspection.
type SystemReader struct {
	store    state.Store
	datasets zfs.Manager
	runner   runner.CommandRunner
	prober   host.Prober
	version  string
}

// NewSystemReader returns a host inspection reader.
func NewSystemReader(store state.Store, datasets zfs.Manager, commandRunner runner.CommandRunner,
	prober host.Prober, version string) *SystemReader {
	return &SystemReader{store: store, datasets: datasets, runner: commandRunner, prober: prober, version: version}
}

type usageEntry struct {
	name        string
	dataset     string
	reclaimable bool
}

// DiskUsage reports dataset usage by images, jails, layers and volumes.
// Partial sections retain their unavailable markers and return a joined error.
func (s *SystemReader) DiskUsage(ctx context.Context) (DiskUsage, error) {
	if err := ctx.Err(); err != nil {
		return DiskUsage{}, err
	}
	images, imageErr := s.store.LoadImages(ctx)
	jails, jailErr := s.store.LoadJails(ctx)
	volumes, volumeErr := s.store.LoadVolumes(ctx)
	var failures []error
	if imageErr != nil {
		failures = append(failures, fmt.Errorf("loading images: %w", imageErr))
	}
	if jailErr != nil {
		failures = append(failures, fmt.Errorf("loading jails: %w", jailErr))
	}
	if volumeErr != nil {
		failures = append(failures, fmt.Errorf("loading volumes: %w", volumeErr))
	}
	usage := DiskUsage{}
	var measureErr error
	usage.Images, measureErr = s.measure(ctx, "images", imageEntries(images, jails), imageErr)
	failures = appendFailure(failures, measureErr)
	usage.Jails, measureErr = s.measure(ctx, "jails", jailEntries(jails), jailErr)
	failures = appendFailure(failures, measureErr)
	usage.Layers, measureErr = s.measure(ctx, "layers", layerEntries(images), imageErr)
	failures = appendFailure(failures, measureErr)
	usage.Volumes, measureErr = s.measure(ctx, "volumes", volumeEntries(volumes, jails), volumeErr)
	failures = appendFailure(failures, measureErr)
	return usage, errors.Join(failures...)
}

func appendFailure(failures []error, err error) []error {
	if err == nil {
		return failures
	}
	return append(failures, err)
}

func (s *SystemReader) measure(ctx context.Context, name string, entries []usageEntry, loadErr error) (UsageSection, error) {
	section := UsageSection{Name: name, Status: StatusAvailable, Total: humanBytes(0), Reclaimable: humanBytes(0),
		Items: make([]UsageItem, 0, len(entries))}
	if loadErr != nil {
		section.Status = StatusUnavailable
		section.Total = Unavailable
		section.Reclaimable = Unavailable
		return section, nil
	}
	var failures []error
	var total, reclaimable int64
	available, unavailable := 0, 0
	for _, entry := range entries {
		item := UsageItem{Name: entry.name, Status: StatusAvailable, Size: Unavailable}
		if entry.dataset == "" {
			item.Status = StatusUnavailable
			unavailable++
			failures = append(failures, fmt.Errorf("%s %s has no dataset", name, entry.name))
		} else {
			raw, err := s.datasets.GetProperty(ctx, entry.dataset, "used")
			if err != nil {
				item.Status = StatusUnavailable
				unavailable++
				failures = append(failures, fmt.Errorf("reading size of %s %s: %w", name, entry.name, err))
			} else if size, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); parseErr != nil || size < 0 {
				item.Status = StatusUnavailable
				unavailable++
				failures = append(failures, fmt.Errorf("%s %s reported invalid size %q", name, entry.name, raw))
			} else {
				item.SizeBytes = size
				item.Size = humanBytes(size)
				available++
				total += size
				if entry.reclaimable {
					item.Reclaimable = true
					reclaimable += size
				}
			}
		}
		section.Items = append(section.Items, item)
	}
	switch {
	case unavailable > 0 && available == 0:
		section.Status = StatusUnavailable
		section.Total = Unavailable
		section.Reclaimable = Unavailable
	case unavailable > 0:
		section.Status = StatusPartial
		section.Total = humanBytes(total)
		section.Reclaimable = humanBytes(reclaimable)
	default:
		section.Total = humanBytes(total)
		section.TotalBytes = total
		section.Reclaimable = humanBytes(reclaimable)
		section.ReclaimableBytes = reclaimable
	}
	return section, errors.Join(failures...)
}

func imageEntries(images state.ImagesFile, jails state.JailsFile) []usageEntry {
	referenced := make(map[string]bool)
	for _, record := range jails.Jails {
		addImageRef(referenced, record.Image)
	}
	entries := make([]usageEntry, 0, len(images.Images))
	for _, image := range images.Images {
		name := imageRefName(image)
		entries = append(entries, usageEntry{name: name, dataset: image.Dataset,
			reclaimable: !referenced[name] && !referenced[image.Identity]})
	}
	return entries
}

func addImageRef(refs map[string]bool, ref jail.ImageRef) {
	for _, value := range []string{ref.Identity, ref.Repository + ":" + ref.Tag} {
		if value != "" && value != ":" {
			refs[value] = true
		}
	}
}

func imageRefName(image jail.Image) string {
	if image.Repository != "" && image.Tag != "" {
		return image.Repository + ":" + image.Tag
	}
	if image.Identity != "" {
		return image.Identity
	}
	return image.ID
}

func jailEntries(jails state.JailsFile) []usageEntry {
	entries := make([]usageEntry, 0, len(jails.Jails))
	for _, record := range jails.Jails {
		reclaimable := record.State != jail.StateRunning && record.State != jail.StatePaused
		entries = append(entries, usageEntry{name: record.Name, dataset: record.Dataset, reclaimable: reclaimable})
	}
	return entries
}

func layerEntries(images state.ImagesFile) []usageEntry {
	referenced := make(map[string]bool)
	for _, image := range images.Images {
		if image.Identity != "" {
			referenced[image.Identity] = true
		}
		for _, layer := range image.Layers {
			referenced[layer] = true
		}
	}
	entries := make([]usageEntry, 0, len(images.Layers))
	for _, layer := range images.Layers {
		entries = append(entries, usageEntry{name: layer.Identity, dataset: layer.Dataset,
			reclaimable: !referenced[layer.Identity]})
	}
	return entries
}

func volumeEntries(volumes state.VolumesFile, jails state.JailsFile) []usageEntry {
	referenced := make(map[string]bool)
	for _, record := range jails.Jails {
		for _, mount := range record.Mounts {
			if mount.VolumeName != "" {
				referenced[mount.VolumeName] = true
			}
		}
	}
	entries := make([]usageEntry, 0, len(volumes.Volumes))
	for _, volume := range volumes.Volumes {
		entries = append(entries, usageEntry{name: volume.Name, dataset: volume.Dataset,
			reclaimable: !referenced[volume.Name]})
	}
	return entries
}

func humanBytes(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	value := float64(bytes) / 1024
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

// HostInfo reports host version, capacity and optional capability facts.
func (s *SystemReader) HostInfo(ctx context.Context) (HostInfo, error) {
	if err := ctx.Err(); err != nil {
		return HostInfo{}, err
	}
	info := HostInfo{Runtime: availableInfo("direct CLI (no daemon)")}
	if s.version == "" {
		info.Version = unavailableInfo()
	} else {
		info.Version = availableInfo(s.version)
	}
	var primaryFailures []error
	version, err := s.prober.Probe(ctx)
	if err != nil {
		info.Release, info.Architecture = unavailableInfo(), unavailableInfo()
		primaryFailures = append(primaryFailures, fmt.Errorf("probing FreeBSD version: %w", err))
	} else {
		info.Release = optionalInfo(version.RunningKernel)
		info.Architecture = optionalInfo(version.Machine)
	}
	model, err := s.sysctl(ctx, "hw.model")
	if err != nil {
		info.CPUModel = unavailableInfo()
		primaryFailures = append(primaryFailures, err)
	} else {
		info.CPUModel = availableInfo(model)
	}
	count, err := s.sysctl(ctx, "hw.ncpu")
	if err != nil || parsedPositiveInt(count) == "" {
		info.CPUCount = unavailableInfo()
		primaryFailures = append(primaryFailures, fmt.Errorf("hw.ncpu unavailable: %v", err))
	} else {
		info.CPUCount = availableInfo(parsedPositiveInt(count))
	}
	memory, err := s.sysctl(ctx, "hw.physmem")
	if err != nil {
		info.MemoryTotal = unavailableInfo()
		primaryFailures = append(primaryFailures, err)
	} else if bytes, parseErr := strconv.ParseInt(strings.TrimSpace(memory), 10, 64); parseErr != nil || bytes < 0 {
		info.MemoryTotal = unavailableInfo()
		primaryFailures = append(primaryFailures, fmt.Errorf("hw.physmem invalid value %q", memory))
	} else {
		info.MemoryTotal = availableInfo(humanBytes(bytes))
	}
	if _, err := s.datasets.List(ctx); err != nil {
		info.ZFS = unavailableInfo()
	} else {
		info.ZFS = availableInfo(StatusAvailable)
	}
	info.Jails = s.commandAvailable(ctx, "/usr/sbin/jls", "--libxo=json", "jid", "name")
	info.PF = s.commandAvailable(ctx, "/sbin/pfctl", "-s", "info")
	info.RCTL = s.commandAvailable(ctx, "/usr/bin/rctl", "-l")
	if !anyPrimaryAvailable(info) {
		return info, fmt.Errorf("%w: %v", ErrHostInfoUnavailable, errors.Join(primaryFailures...))
	}
	return info, nil
}

func availableInfo(value string) InfoValue {
	return InfoValue{Value: value, Status: StatusAvailable}
}

func unavailableInfo() InfoValue {
	return InfoValue{Value: Unavailable, Status: StatusUnavailable}
}

func optionalInfo(value string) InfoValue {
	if strings.TrimSpace(value) == "" {
		return unavailableInfo()
	}
	return availableInfo(value)
}

func parsedPositiveInt(value string) string {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed <= 0 {
		return ""
	}
	return strconv.Itoa(parsed)
}

func anyPrimaryAvailable(info HostInfo) bool {
	for _, value := range []InfoValue{info.Release, info.Architecture, info.CPUModel, info.CPUCount, info.MemoryTotal} {
		if value.Status == StatusAvailable {
			return true
		}
	}
	return false
}

func (s *SystemReader) sysctl(ctx context.Context, key string) (string, error) {
	result, err := s.runner.Run(ctx, "/sbin/sysctl", "-n", key)
	if err != nil {
		return "", fmt.Errorf("querying %s: %w", key, err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("querying %s exited with status %d: %s", key, result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	value := strings.TrimSpace(string(result.Stdout))
	if value == "" {
		return "", fmt.Errorf("querying %s returned no value", key)
	}
	return value, nil
}

func (s *SystemReader) commandAvailable(ctx context.Context, binary string, args ...string) InfoValue {
	result, err := s.runner.Run(ctx, binary, args...)
	if err != nil || result.ExitCode != 0 {
		return unavailableInfo()
	}
	return availableInfo(StatusAvailable)
}

package observe

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/volume"
)

// Prune resource kinds used in confirmation prompts and reports.
const (
	PruneKindImage  = "image"
	PruneKindJail   = "jail"
	PruneKindVolume = "volume"
)

// ErrSystemPruneConfirmationRequired reports a non-interactive system prune.
var ErrSystemPruneConfirmationRequired = errors.New("system prune requires confirmation")

// PruneTarget names one resource selected for system prune confirmation.
type PruneTarget struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// PruneOptions controls one combined system prune operation.
type PruneOptions struct {
	All         bool
	Volumes     bool
	Force       bool
	Interactive bool
	Filter      string
	Confirm     func(context.Context, []PruneTarget) (bool, error)
}

// PruneReport lists resources removed or failed and total reclaimed bytes.
type PruneReport struct {
	Images         []jail.Image  `json:"images"`
	Jails          []jail.Jail   `json:"jails"`
	Volumes        []jail.Volume `json:"volumes"`
	Failed         []string      `json:"failed"`
	ReclaimedBytes int64         `json:"reclaimed_bytes"`
	ReclaimedKnown bool          `json:"reclaimed_known"`
}

// ImagePruner plans and removes unused images.
type ImagePruner interface {
	PlanPrune(context.Context, lifecycle.ImagePruneOptions) ([]jail.Image, error)
	Prune(context.Context, lifecycle.ImagePruneOptions) (lifecycle.ImagePruneReport, error)
}

// JailPruner plans and removes eligible jails.
type JailPruner interface {
	Plan(context.Context, lifecycle.PruneOptions) ([]jail.Jail, error)
	Prune(context.Context, lifecycle.PruneOptions) (lifecycle.PruneReport, error)
}

// VolumePruner plans and removes eligible volumes.
type VolumePruner interface {
	PlanPrune(context.Context, volume.PruneOptions) ([]jail.Volume, error)
	Prune(context.Context, volume.PruneOptions) (volume.PruneReport, error)
}

// DiskUsageReader measures host disk usage before and after pruning.
type DiskUsageReader interface {
	DiskUsage(context.Context) (DiskUsage, error)
}

// SystemPruneService combines image, volume and jail pruning safely.
type SystemPruneService struct {
	images  ImagePruner
	jails   JailPruner
	volumes VolumePruner
	usage   DiskUsageReader
	now     func() time.Time
}

// NewSystemPrune returns a combined prune coordinator over the three services.
func NewSystemPrune(images ImagePruner, jails JailPruner, volumes VolumePruner,
	usage DiskUsageReader) *SystemPruneService {
	return &SystemPruneService{images: images, jails: jails, volumes: volumes, usage: usage, now: time.Now}
}

// Prune selects all eligible resources, asks for one confirmation when needed
// and removes them in dependency-safe order: images, volumes, then jails.
func (s *SystemPruneService) Prune(ctx context.Context, options PruneOptions) (PruneReport, error) {
	if err := ctx.Err(); err != nil {
		return PruneReport{}, err
	}
	if err := validateSystemPruneFilter(options.Filter, s.now()); err != nil {
		return PruneReport{}, err
	}
	if !options.Force && (!options.Interactive || options.Confirm == nil) {
		return PruneReport{}, fmt.Errorf("%w: pass --force to prune non-interactively",
			ErrSystemPruneConfirmationRequired)
	}
	imageOptions := lifecycle.ImagePruneOptions{All: options.All, Filter: options.Filter}
	imageCandidates, err := s.images.PlanPrune(ctx, imageOptions)
	if err != nil {
		return PruneReport{}, err
	}
	volumeOptions := volume.PruneOptions{Filter: options.Filter}
	volumeCandidates := make([]jail.Volume, 0)
	if options.Volumes {
		if volumeCandidates, err = s.volumes.PlanPrune(ctx, volumeOptions); err != nil {
			return PruneReport{}, err
		}
	}
	jailOptions := lifecycle.PruneOptions{Filter: options.Filter}
	jailCandidates, err := s.jails.Plan(ctx, jailOptions)
	if err != nil {
		return PruneReport{}, err
	}
	targets := make([]PruneTarget, 0, len(imageCandidates)+len(volumeCandidates)+len(jailCandidates))
	for _, record := range imageCandidates {
		name := record.Identity
		if name == "" {
			name = record.Repository + ":" + record.Tag
		}
		targets = append(targets, PruneTarget{Kind: PruneKindImage, Name: name})
	}
	for _, record := range volumeCandidates {
		targets = append(targets, PruneTarget{Kind: PruneKindVolume, Name: record.Name})
	}
	for _, record := range jailCandidates {
		targets = append(targets, PruneTarget{Kind: PruneKindJail, Name: record.Name})
	}
	if len(targets) == 0 {
		return PruneReport{}, nil
	}
	if !options.Force {
		confirmed, err := options.Confirm(ctx, targets)
		if err != nil || !confirmed {
			return PruneReport{}, err
		}
	}
	before, beforeKnown := s.measure(ctx)
	report := PruneReport{}
	failures := make([]error, 0)

	imageOptions.Force = true
	imageReport, imageErr := s.images.Prune(ctx, imageOptions)
	report.Images = append(report.Images, imageReport.Removed...)
	for _, failed := range imageReport.Failed {
		report.Failed = append(report.Failed, PruneKindImage+":"+failed)
	}
	if imageErr != nil {
		failures = append(failures, imageErr)
	}

	if options.Volumes {
		volumeOptions.Force = true
		volumeReport, volumeErr := s.volumes.Prune(ctx, volumeOptions)
		report.Volumes = append(report.Volumes, volumeReport.Removed...)
		for _, failed := range volumeReport.Failed {
			report.Failed = append(report.Failed, PruneKindVolume+":"+failed)
		}
		if volumeErr != nil {
			failures = append(failures, volumeErr)
		}
	}

	jailOptions.Force = true
	jailReport, jailErr := s.jails.Prune(ctx, jailOptions)
	report.Jails = append(report.Jails, jailReport.Removed...)
	for _, failed := range jailReport.Failed {
		report.Failed = append(report.Failed, PruneKindJail+":"+failed)
	}
	if jailErr != nil {
		failures = append(failures, jailErr)
	}

	if beforeKnown {
		if after, afterKnown := s.measure(ctx); afterKnown {
			report.ReclaimedKnown = true
			if before > after {
				report.ReclaimedBytes = before - after
			}
		}
	}
	return report, errors.Join(failures...)
}

func (s *SystemPruneService) measure(ctx context.Context) (int64, bool) {
	if s.usage == nil {
		return 0, false
	}
	usage, err := s.usage.DiskUsage(ctx)
	if err != nil {
		return 0, false
	}
	var total int64
	for _, section := range []UsageSection{usage.Images, usage.Jails, usage.Layers, usage.Volumes} {
		if section.Status != StatusAvailable {
			return 0, false
		}
		total += section.TotalBytes
	}
	return total, true
}

func validateSystemPruneFilter(value string, now time.Time) error {
	if value == "" {
		return nil
	}
	if strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
		return fmt.Errorf("%w: invalid filter %q", ErrInvalidOptions, value)
	}
	key, raw, ok := strings.Cut(value, "=")
	if !ok || key == "" || raw == "" {
		return fmt.Errorf("%w: filter %q must be key=value", ErrInvalidOptions, value)
	}
	switch key {
	case "until":
		if _, err := parseSystemPruneUntil(raw, now); err != nil {
			return err
		}
	case "label":
		labelKey, _, _ := strings.Cut(raw, "=")
		if labelKey == "" {
			return fmt.Errorf("%w: label filter needs a key", ErrInvalidOptions)
		}
	default:
		return fmt.Errorf("%w: unsupported system prune filter %q", ErrInvalidOptions, key)
	}
	return nil
}

func parseSystemPruneUntil(value string, now time.Time) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return time.Time{}, fmt.Errorf("%w: invalid until filter %q", ErrInvalidOptions, value)
	}
	return now.Add(-duration), nil
}

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// ErrImagePruneConfirmationRequired reports a non-interactive image prune.
var ErrImagePruneConfirmationRequired = errors.New("image prune requires confirmation")

// ImagePruneOptions controls one image prune operation.
type ImagePruneOptions struct {
	All         bool
	Force       bool
	Filter      string
	Interactive bool
	Confirm     func(context.Context, []jail.Image) (bool, error)
}

// ImagePruneReport describes removed and failed images plus reclaimed bytes.
type ImagePruneReport struct {
	Removed        []jail.Image
	Failed         []string
	ReclaimedBytes int64
}

// PlanPrune returns the images selected by the filter without mutating state.
func (s *ImagesService) PlanPrune(ctx context.Context, options ImagePruneOptions) ([]jail.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	filter, err := parseImagePruneFilter(options.Filter, s.now())
	if err != nil {
		return nil, err
	}
	return s.selectImagePrune(ctx, filter, options.All)
}

// Prune removes unused images selected by the filter after confirmation.
func (s *ImagesService) Prune(ctx context.Context, options ImagePruneOptions) (ImagePruneReport, error) {
	if err := ctx.Err(); err != nil {
		return ImagePruneReport{}, err
	}
	filter, err := parseImagePruneFilter(options.Filter, s.now())
	if err != nil {
		return ImagePruneReport{}, err
	}
	if !options.Force && (!options.Interactive || options.Confirm == nil) {
		return ImagePruneReport{}, fmt.Errorf(
			"%w: pass --force to prune non-interactively",
			ErrImagePruneConfirmationRequired,
		)
	}
	selected, err := s.selectImagePrune(ctx, filter, options.All)
	if err != nil {
		return ImagePruneReport{}, err
	}
	if len(selected) == 0 {
		return ImagePruneReport{}, nil
	}
	if !options.Force {
		confirmed, err := options.Confirm(ctx, selected)
		if err != nil {
			return ImagePruneReport{}, err
		}
		if !confirmed {
			return ImagePruneReport{}, nil
		}
	}
	report := ImagePruneReport{}
	failures := make([]error, 0)
	for _, target := range selected {
		reclaimed := s.imageReclaim(ctx, target.Identity)
		removed, removeErr := s.removeWithAction(ctx, target.Identity, "image.prune")
		if removeErr != nil {
			report.Failed = append(report.Failed, target.Identity)
			failures = append(failures, fmt.Errorf("%s: %w", target.Identity, removeErr))
			continue
		}
		report.Removed = append(report.Removed, removed)
		report.ReclaimedBytes += reclaimed
	}
	return report, errors.Join(failures...)
}

func (s *ImagesService) selectImagePrune(ctx context.Context, filter imagePruneFilter, all bool) ([]jail.Image, error) {
	records, err := s.jails(ctx)
	if err != nil {
		return nil, err
	}
	images, err := s.store.LoadImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading images: %w", err)
	}
	return selectPruneImages(images, records, all, filter), nil
}

type imagePruneFilter struct {
	hasUntil      bool
	until         time.Time
	dangling      string
	hasLabel      bool
	labelKey      string
	labelValue    string
	hasLabelValue bool
}

func parseImagePruneFilter(value string, now time.Time) (imagePruneFilter, error) {
	if value == "" {
		return imagePruneFilter{}, nil
	}
	if copyHasControl(value) || strings.TrimSpace(value) != value {
		return imagePruneFilter{}, fmt.Errorf("%w: invalid filter %q", ErrInvalidOptions, value)
	}
	key, raw, ok := strings.Cut(value, "=")
	if !ok || key == "" || raw == "" {
		return imagePruneFilter{}, fmt.Errorf("%w: filter %q must be key=value", ErrInvalidOptions, value)
	}
	filter := imagePruneFilter{}
	switch key {
	case "until":
		cutoff, err := parsePruneUntil(raw, now)
		if err != nil {
			return imagePruneFilter{}, err
		}
		filter.hasUntil, filter.until = true, cutoff
	case "dangling":
		if raw != "true" && raw != "false" {
			return imagePruneFilter{}, fmt.Errorf("%w: invalid dangling filter %q", ErrInvalidOptions, raw)
		}
		filter.dangling = raw
	case "label":
		labelKey, labelValue, hasValue := strings.Cut(raw, "=")
		if labelKey == "" {
			return imagePruneFilter{}, fmt.Errorf("%w: label filter needs a key", ErrInvalidOptions)
		}
		filter.hasLabel, filter.labelKey = true, labelKey
		filter.labelValue, filter.hasLabelValue = labelValue, hasValue
	default:
		return imagePruneFilter{}, fmt.Errorf("%w: unsupported filter %q", ErrInvalidOptions, key)
	}
	return filter, nil
}

func (f imagePruneFilter) matches(record jail.Image, all bool) bool {
	dangling := imageDangling(record)
	if f.dangling != "" {
		if dangling != (f.dangling == "true") {
			return false
		}
	} else if !all && !dangling {
		return false
	}
	if f.hasUntil && record.CreatedAt.After(f.until) {
		return false
	}
	if f.hasLabel {
		labels := record.Config.Labels
		if len(labels) == 0 {
			labels = record.Labels
		}
		value, ok := labels[f.labelKey]
		if !ok || (f.hasLabelValue && value != f.labelValue) {
			return false
		}
	}
	return true
}

func imageDangling(record jail.Image) bool {
	return record.Repository == "" || record.Tag == ""
}

func selectPruneImages(file state.ImagesFile, jails []jail.Jail, all bool, filter imagePruneFilter) []jail.Image {
	selected := make([]jail.Image, 0)
	for _, record := range file.Images {
		if len(referencingJails(jails, record)) > 0 || len(dependentImages(file.Images, record)) > 0 {
			continue
		}
		if !filter.matches(record, all) {
			continue
		}
		selected = append(selected, record)
	}
	sort.Slice(selected, func(i, j int) bool {
		return selected[i].Identity < selected[j].Identity
	})
	return selected
}

func (s *ImagesService) imageReclaim(ctx context.Context, identity string) int64 {
	images, err := s.store.LoadImages(ctx)
	if err != nil {
		return 0
	}
	var target *jail.Image
	for index := range images.Images {
		if images.Images[index].Identity == identity {
			record := images.Images[index]
			target = &record
			break
		}
	}
	if target == nil || hasOtherTag(images.Images, *target) {
		return 0
	}
	if target.Kind == jail.ImageBuilt {
		layers, err := unreachableLayers(images.Layers, withoutImage(images.Images, target.Identity), *target)
		if err != nil {
			return 0
		}
		var total int64
		for _, layer := range layers {
			total += s.datasetUsed(ctx, layer.Dataset)
		}
		return total
	}
	if target.Dataset == "" {
		return 0
	}
	return s.datasetUsed(ctx, target.Dataset)
}

func (s *ImagesService) datasetUsed(ctx context.Context, dataset string) int64 {
	if s.datasets == nil || dataset == "" {
		return 0
	}
	raw, err := s.datasets.GetProperty(ctx, dataset, "used")
	if err != nil {
		return 0
	}
	size, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || size < 0 {
		return 0
	}
	return size
}

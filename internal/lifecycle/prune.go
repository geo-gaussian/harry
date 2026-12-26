package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

// ErrPruneConfirmationRequired reports a non-interactive prune without force.
var ErrPruneConfirmationRequired = errors.New("jail prune requires confirmation")

// PruneOptions controls one jail prune operation.
type PruneOptions struct {
	Force       bool
	Filter      string
	Interactive bool
	Confirm     func(context.Context, []jail.Jail) (bool, error)
}

// PruneReport describes the jails removed or failed by a prune operation.
type PruneReport struct {
	Removed []jail.Jail
	Failed  []string
}

// PruneRemover removes one eligible jail.
type PruneRemover interface {
	Remove(ctx context.Context, ref string) (jail.Jail, error)
}

// PruneService removes eligible stopped and created jails.
type PruneService struct {
	reconciler ReconcileService
	remover    PruneRemover
	now        func() time.Time
}

// NewPrune returns a prune service over reconciled state and a jail remover.
func NewPrune(reconciler ReconcileService, remover PruneRemover) *PruneService {
	return &PruneService{reconciler: reconciler, remover: remover, now: time.Now}
}

// Plan returns the stopped/created jails selected by the filter without
// mutating state.
func (s *PruneService) Plan(ctx context.Context, options PruneOptions) ([]jail.Jail, error) {
	filter, err := parsePruneFilter(options.Filter, s.now())
	if err != nil {
		return nil, err
	}
	return s.selectCandidates(ctx, filter)
}

// Prune removes stopped/created jails selected by the filter after confirmation.
func (s *PruneService) Prune(ctx context.Context, options PruneOptions) (PruneReport, error) {
	filter, err := parsePruneFilter(options.Filter, s.now())
	if err != nil {
		return PruneReport{}, err
	}
	if !options.Force && (!options.Interactive || options.Confirm == nil) {
		return PruneReport{}, fmt.Errorf("%w: pass --force to prune non-interactively", ErrPruneConfirmationRequired)
	}
	selected, err := s.selectCandidates(ctx, filter)
	if err != nil {
		return PruneReport{}, err
	}
	if len(selected) == 0 {
		return PruneReport{}, nil
	}
	if !options.Force {
		confirmed, err := options.Confirm(ctx, selected)
		if err != nil {
			return PruneReport{}, err
		}
		if !confirmed {
			return PruneReport{}, nil
		}
	}
	report := PruneReport{}
	failures := make([]error, 0)
	for _, target := range selected {
		var removed jail.Jail
		if actioner, ok := s.remover.(interface {
			removeWithAction(context.Context, string, string) (jail.Jail, error)
		}); ok {
			removed, err = actioner.removeWithAction(ctx, target.ID, "jail.prune")
		} else {
			removed, err = s.remover.Remove(ctx, target.ID)
		}
		if err != nil {
			report.Failed = append(report.Failed, target.ID)
			failures = append(failures, fmt.Errorf("%s: %w", target.Name, err))
			continue
		}
		report.Removed = append(report.Removed, removed)
	}
	return report, errors.Join(failures...)
}

func (s *PruneService) selectCandidates(ctx context.Context, filter pruneFilter) ([]jail.Jail, error) {
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return nil, err
	}
	selected := make([]jail.Jail, 0)
	for _, record := range records {
		if record.State == jail.StateStopped && filter.matches(record) {
			selected = append(selected, record)
		}
	}
	return selected, nil
}

type pruneFilter struct {
	hasUntil      bool
	until         time.Time
	name          string
	state         string
	hasLabel      bool
	labelKey      string
	labelValue    string
	hasLabelValue bool
}

func parsePruneFilter(value string, now time.Time) (pruneFilter, error) {
	if value == "" {
		return pruneFilter{}, nil
	}
	if copyHasControl(value) || strings.TrimSpace(value) != value {
		return pruneFilter{}, fmt.Errorf("%w: invalid filter %q", ErrInvalidOptions, value)
	}
	key, raw, ok := strings.Cut(value, "=")
	if !ok || key == "" || raw == "" {
		return pruneFilter{}, fmt.Errorf("%w: filter %q must be key=value", ErrInvalidOptions, value)
	}
	filter := pruneFilter{}
	switch key {
	case "until":
		cutoff, err := parsePruneUntil(raw, now)
		if err != nil {
			return pruneFilter{}, err
		}
		filter.hasUntil, filter.until = true, cutoff
	case "name":
		if !jail.ValidName(raw) {
			return pruneFilter{}, fmt.Errorf("%w: invalid name filter %q", ErrInvalidOptions, raw)
		}
		filter.name = raw
	case "state":
		if raw != "stopped" && raw != "created" {
			return pruneFilter{}, fmt.Errorf("%w: unsupported state filter %q", ErrInvalidOptions, raw)
		}
		filter.state = raw
	case "label":
		labelKey, labelValue, hasValue := strings.Cut(raw, "=")
		if labelKey == "" {
			return pruneFilter{}, fmt.Errorf("%w: label filter needs a key", ErrInvalidOptions)
		}
		filter.hasLabel, filter.labelKey = true, labelKey
		filter.labelValue, filter.hasLabelValue = labelValue, hasValue
	default:
		return pruneFilter{}, fmt.Errorf("%w: unsupported filter %q", ErrInvalidOptions, key)
	}
	return filter, nil
}

func parsePruneUntil(value string, now time.Time) (time.Time, error) {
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

func (f pruneFilter) matches(record jail.Jail) bool {
	if f.hasUntil && record.CreatedAt.After(f.until) {
		return false
	}
	if f.name != "" && record.Name != f.name {
		return false
	}
	if f.state == "created" && record.StartedAt != nil {
		return false
	}
	if f.state == "stopped" && record.StartedAt == nil {
		return false
	}
	if f.hasLabel {
		value, ok := record.Labels[f.labelKey]
		if !ok || (f.hasLabelValue && value != f.labelValue) {
			return false
		}
	}
	return true
}

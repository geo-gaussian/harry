package helper

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var (
	// ErrRepairRoot reports a non-root helper repair invocation.
	ErrRepairRoot = errors.New("helper repair requires root")
	// ErrRepairConfirmationRequired reports non-interactive repair.
	ErrRepairConfirmationRequired = errors.New("helper repair requires confirmation")
	// ErrRepairDeclined reports a declined repair confirmation.
	ErrRepairDeclined = errors.New("helper repair changes declined")
	// ErrRepairInvalidTransfer reports a malformed or impossible ownership transfer.
	ErrRepairInvalidTransfer = errors.New("helper repair transfer is invalid")
)

// RepairOptions controls helper repair mode.
type RepairOptions struct {
	DryRun    bool
	Yes       bool
	Transfers []OwnershipTransfer
}

// RepairReport lists checks, planned or applied changes and unresolved warnings.
type RepairReport struct {
	Checks   []string
	Changes  []string
	Warnings []string
}

// RepairZFS is the dataset seam used by root repair.
type RepairZFS interface {
	EnsureDataset(ctx context.Context, name string) (created bool, err error)
	List(ctx context.Context) ([]string, error)
	ListSnapshots(ctx context.Context, dataset string) ([]string, error)
	Destroy(ctx context.Context, dataset string, recursive bool) error
	DestroySnapshot(ctx context.Context, dataset, snapshot string) error
}

// RepairService reconciles helper state and datasets as root.
type RepairService interface {
	Run(ctx context.Context, options RepairOptions) (RepairReport, error)
}

// Repair reconciles helper ownership, leases, journals and datasets.
type Repair struct {
	isRoot     func() bool
	loadPolicy func(string) (*Policy, error)
	openState  func(string, string, int64) (*HelperState, error)
	datasets   RepairZFS
	host       RepairHost
	confirmer  Confirmer
	policyPath string
}

var _ RepairService = (*Repair)(nil)

// NewRepair returns a root repair service with production dependencies.
func NewRepair(
	commandRunner runner.CommandRunner, confirmer Confirmer, isRoot func() bool,
) *Repair {
	repair := &Repair{
		isRoot: isRoot, loadPolicy: LoadPolicy, openState: OpenHelperState,
		confirmer: confirmer, policyPath: DefaultPolicyPath,
	}
	if commandRunner != nil {
		repair.datasets = zfs.New(commandRunner)
		repair.host = newRepairHostAdapter(commandRunner)
	}
	return repair
}

// Run plans, confirms and applies helper repair changes.
func (r *Repair) Run(ctx context.Context, options RepairOptions) (RepairReport, error) {
	report := RepairReport{}
	if r == nil || r.isRoot == nil || !r.isRoot() {
		return report, ErrRepairRoot
	}
	if r.loadPolicy == nil || r.openState == nil || r.datasets == nil || r.host == nil {
		return report, errors.New("helper repair dependencies are not configured")
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	policy, err := r.loadPolicy(r.policyPath)
	if err != nil {
		return report, err
	}
	if policy == nil || policy.Version != PolicyVersion {
		return report, errors.New("helper policy is unavailable")
	}
	state, err := r.openState(policy.State.Dir, policy.State.AuditLog, policy.State.MaxAuditBytes)
	if err != nil {
		return report, err
	}
	unlock, err := state.Lock(ctx)
	if err != nil {
		return report, err
	}
	report, runErr := r.runLocked(ctx, state, policy, options)
	return report, errors.Join(runErr, unlock())
}

func (r *Repair) runLocked(
	ctx context.Context, state *HelperState, policy *Policy, options RepairOptions,
) (RepairReport, error) {
	plan, err := buildRepairPlan(ctx, state, policy, r.datasets, r.host)
	if err != nil {
		return RepairReport{}, err
	}
	if err := planTransfers(&plan, options.Transfers); err != nil {
		return RepairReport{}, err
	}
	report := plan.report()
	if len(plan.changes) == 0 || options.DryRun {
		return report, nil
	}
	if !options.Yes {
		if r.confirmer == nil || !r.confirmer.IsTerminal() {
			return report, fmt.Errorf("%w: pass -y/--yes to run non-interactively",
				ErrRepairConfirmationRequired)
		}
		confirmed, err := r.confirmer.Confirm(ctx, report.Checks, report.Changes, report.Warnings)
		if err != nil {
			return report, err
		}
		if !confirmed {
			return report, ErrRepairDeclined
		}
	}
	if err := applyRepairPlan(ctx, state, plan, r.datasets); err != nil {
		return report, err
	}
	return report, nil
}

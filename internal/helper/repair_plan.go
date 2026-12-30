package helper

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/geo-gaussian/harry/internal/zfs"
)

type repairPlan struct {
	checks           []string
	changes          []string
	warnings         []string
	ownership        OwnershipFile
	ownershipChanged bool
	leases           LeasesFile
	leasesChanged    bool
	removeJournals   []string
	destroySnapshots []repairSnapshot
	destroyDatasets  []string
	ensureDatasets   []string
}

type repairSnapshot struct {
	dataset  string
	snapshot string
}

func (p repairPlan) report() RepairReport {
	return RepairReport{
		Checks:   append([]string(nil), p.checks...),
		Changes:  append([]string(nil), p.changes...),
		Warnings: append([]string(nil), p.warnings...),
	}
}

func buildRepairPlan(
	ctx context.Context, state *HelperState, policy *Policy, datasets RepairZFS,
) (repairPlan, error) {
	plan := repairPlan{}
	ownership, err := state.LoadOwnership()
	if err != nil {
		return plan, fmt.Errorf("loading ownership: %w", err)
	}
	leases, err := state.LoadLeases()
	if err != nil {
		return plan, fmt.Errorf("loading leases: %w", err)
	}
	networks, err := state.LoadNetworks()
	if err != nil {
		return plan, fmt.Errorf("loading networks: %w", err)
	}
	plan.ownership, plan.leases = ownership, leases
	_ = networks
	hosts, err := datasets.List(ctx)
	if err != nil {
		return plan, fmt.Errorf("listing datasets: %w", err)
	}
	sort.Strings(hosts)
	hostSet := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		hostSet[host] = true
	}
	planManagedRoots(policy, hostSet, &plan)
	sort.Strings(plan.checks)
	sort.Strings(plan.changes)
	sort.Strings(plan.warnings)
	return plan, nil
}

func managedRoots(policy *Policy) []string {
	roots := append([]string(nil), policy.Managed.Datasets...)
	sort.Strings(roots)
	return roots
}

func planManagedRoots(policy *Policy, hostSet map[string]bool, plan *repairPlan) {
	for _, root := range managedRoots(policy) {
		if hostSet[root] {
			plan.checks = append(plan.checks, "managed dataset: "+root)
			continue
		}
		plan.ensureDatasets = append(plan.ensureDatasets, root)
		plan.changes = append(plan.changes, "create managed dataset "+root)
	}
}

func applyRepairPlan(
	ctx context.Context, state *HelperState, plan repairPlan, datasets RepairZFS,
) error {
	for _, snapshot := range plan.destroySnapshots {
		if err := datasets.DestroySnapshot(ctx, snapshot.dataset, snapshot.snapshot); err != nil {
			return fmt.Errorf("removing snapshot %s@%s: %w",
				snapshot.dataset, snapshot.snapshot, err)
		}
	}
	for _, dataset := range plan.destroyDatasets {
		if err := datasets.Destroy(ctx, dataset, true); err != nil &&
			!errors.Is(err, zfs.ErrNotFound) {
			return fmt.Errorf("removing dataset %s: %w", dataset, err)
		}
	}
	for _, dataset := range plan.ensureDatasets {
		if _, err := datasets.EnsureDataset(ctx, dataset); err != nil {
			return fmt.Errorf("creating managed dataset %s: %w", dataset, err)
		}
	}
	for _, id := range plan.removeJournals {
		if err := state.RemoveJournal(id); err != nil {
			return fmt.Errorf("removing journal %s: %w", id, err)
		}
	}
	if plan.ownershipChanged {
		if err := state.SaveOwnership(plan.ownership); err != nil {
			return fmt.Errorf("saving ownership: %w", err)
		}
	}
	if plan.leasesChanged {
		if err := state.SaveLeases(plan.leases); err != nil {
			return fmt.Errorf("saving leases: %w", err)
		}
	}
	return nil
}

package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/zfs"
)

type repairPlan struct {
	checks             []string
	changes            []string
	warnings           []string
	ownership          OwnershipFile
	ownershipChanged   bool
	leases             LeasesFile
	leasesChanged      bool
	networks           NetworksFile
	networksChanged    bool
	audit              []AuditRecord
	host               RepairHost
	createBridges      []repairBridgePlan
	destroyInterfaces  []string
	ensureNetworkRules []repairNetworkRulesPlan
	destroyAnchors     []string
	removeJournals     []string
	destroySnapshots   []repairSnapshot
	destroyDatasets    []string
	ensureDatasets     []string
	ownedDatasets      map[string]bool
	scheduledDatasets  map[string]bool
	scheduledSnapshots map[string]bool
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

func (p *repairPlan) scheduleDataset(dataset string) bool {
	key := dataset
	if p.scheduledDatasets[key] {
		return false
	}
	p.scheduledDatasets[key] = true
	p.destroyDatasets = append(p.destroyDatasets, dataset)
	return true
}

func (p *repairPlan) scheduleSnapshot(dataset, snapshot string) bool {
	key := dataset + "@" + snapshot
	if p.scheduledSnapshots[key] {
		return false
	}
	p.scheduledSnapshots[key] = true
	p.destroySnapshots = append(p.destroySnapshots, repairSnapshot{dataset, snapshot})
	return true
}

func buildRepairPlan(
	ctx context.Context, state *HelperState, policy *Policy, datasets RepairZFS, host RepairHost,
) (repairPlan, error) {
	plan := repairPlan{
		ownedDatasets:      map[string]bool{},
		scheduledDatasets:  map[string]bool{},
		scheduledSnapshots: map[string]bool{},
		host:               host,
	}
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
	plan.ownership, plan.leases, plan.networks = ownership, leases, networks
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
	reconcileNetworkOwnership(networks.Networks, &plan)
	planVolumeDatasets(policy, hosts, &plan)
	reconcileLeases(networks.Networks, &plan)
	if err := planJournals(ctx, state, policy, datasets, hostSet, &plan); err != nil {
		return plan, err
	}
	if err := planHostResources(ctx, policy, &plan, host); err != nil {
		return plan, err
	}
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

func managedDataset(policy *Policy, name string) bool {
	for _, root := range policy.Managed.Datasets {
		if name == root || strings.HasPrefix(name, root+"/") {
			return true
		}
	}
	return false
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

func planJournals(
	ctx context.Context, state *HelperState, policy *Policy, datasets RepairZFS,
	hostSet map[string]bool, plan *repairPlan,
) error {
	entries, err := os.ReadDir(filepath.Join(state.dir, JournalsDirName))
	if err != nil {
		return fmt.Errorf("listing journals: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		journal, err := state.loadJournal(state.journalPath(id), id)
		if err != nil {
			return fmt.Errorf("loading journal %s: %w", id, err)
		}
		if journal.Phase == JournalCommitted || journal.Phase == JournalRolledBack {
			plan.removeJournals = append(plan.removeJournals, id)
			plan.changes = append(plan.changes, "remove terminal journal "+id)
			continue
		}
		plan.removeJournals = append(plan.removeJournals, id)
		plan.changes = append(plan.changes,
			"remove uncommitted journal "+id+" ("+journal.Operation+")")
		for _, dataset := range journal.Sentinels.Datasets {
			if !managedDataset(policy, dataset) {
				plan.warnings = append(plan.warnings,
					"journal "+id+" references unmanaged dataset "+dataset)
				continue
			}
			if isManagedRoot(policy, dataset) {
				plan.warnings = append(plan.warnings,
					"journal "+id+" references managed root "+dataset)
				continue
			}
			if !hostSet[dataset] || plan.ownedDatasets[dataset] {
				continue
			}
			if plan.scheduleDataset(dataset) {
				plan.changes = append(plan.changes, "remove uncommitted dataset "+dataset)
			}
		}
		for _, reference := range journal.Sentinels.Snapshots {
			dataset, snapshot, found := strings.Cut(reference, "@")
			if !found || dataset == "" || snapshot == "" {
				plan.warnings = append(plan.warnings,
					"journal "+id+" has invalid snapshot sentinel "+reference)
				continue
			}
			if !managedDataset(policy, dataset) {
				plan.warnings = append(plan.warnings,
					"journal "+id+" references unmanaged snapshot "+reference)
				continue
			}
			if !hostSet[dataset] {
				continue
			}
			snapshots, err := datasets.ListSnapshots(ctx, dataset)
			if err != nil {
				return fmt.Errorf("listing snapshots for %s: %w", dataset, err)
			}
			present := false
			for _, existing := range snapshots {
				if existing == snapshot {
					present = true
					break
				}
			}
			if present && plan.scheduleSnapshot(dataset, snapshot) {
				plan.changes = append(plan.changes, "remove uncommitted snapshot "+reference)
			}
		}
		for label, values := range map[string][]string{
			"interface": journal.Sentinels.Interfaces,
			"anchor":    journal.Sentinels.Anchors,
			"path":      journal.Sentinels.Paths,
		} {
			if len(values) > 0 {
				sorted := append([]string(nil), values...)
				sort.Strings(sorted)
				plan.warnings = append(plan.warnings,
					"journal "+id+" has unresolved "+label+" residue: "+strings.Join(sorted, ", "))
			}
		}
	}
	return nil
}

func isManagedRoot(policy *Policy, name string) bool {
	for _, root := range policy.Managed.Datasets {
		if name == root {
			return true
		}
	}
	return false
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
	if err := applyRepairHost(ctx, plan); err != nil {
		return err
	}
	if plan.networksChanged {
		if err := state.SaveNetworks(plan.networks); err != nil {
			return fmt.Errorf("saving networks: %w", err)
		}
	}
	for _, record := range plan.audit {
		if err := state.AppendAudit(record); err != nil {
			return fmt.Errorf("writing repair audit: %w", err)
		}
	}
	return nil
}

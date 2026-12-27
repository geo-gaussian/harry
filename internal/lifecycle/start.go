package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// Error classes reported by start and restart.
var (
	// ErrJailAlreadyRunning reports a start target that is already running.
	ErrJailAlreadyRunning = errors.New("jail is already running")
	// ErrJailNotStartable reports a stopped/created transition from another state.
	ErrJailNotStartable = errors.New("jail cannot be started from its current state")
	// ErrJailNotRestartable reports a restart target in an ineligible state.
	ErrJailNotRestartable = errors.New("jail cannot be restarted from its current state")
)

// Start starts one or more stopped or created jails from persisted state.
func (r *Runner) Start(ctx context.Context, refs []string, options StartOptions) ([]jail.Jail, error) {
	if len(refs) == 0 {
		return nil, fmt.Errorf("%w: start needs a jail", ErrInvalidOptions)
	}
	if options.Interactive && !options.Attach {
		return nil, fmt.Errorf("%w: --interactive requires --attach", ErrInvalidOptions)
	}
	if options.DetachKeys != "" && !options.Attach {
		return nil, fmt.Errorf("%w: --detach-keys requires --attach", ErrInvalidOptions)
	}
	if options.Attach && len(refs) != 1 {
		return nil, fmt.Errorf("%w: --attach supports one jail", ErrInvalidOptions)
	}
	started := make([]jail.Jail, 0, len(refs))
	failures := make([]error, 0)
	for _, ref := range refs {
		record, err := r.startRef(ctx, ref, options)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		started = append(started, record)
	}
	return started, errors.Join(failures...)
}

func (r *Runner) startRef(ctx context.Context, ref string, options StartOptions) (jail.Jail, error) {
	records, err := r.reconcileRecords(ctx)
	if err != nil {
		return jail.Jail{}, err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return jail.Jail{}, err
	}
	switch target.State {
	case jail.StateRunning:
		return jail.Jail{}, fmt.Errorf("%w: %s is running", ErrJailAlreadyRunning, ref)
	case jail.StateStopped:
	default:
		return jail.Jail{}, fmt.Errorf("%w: %s is %s", ErrJailNotStartable, ref, target.State)
	}
	return r.startRecord(ctx, target, options.Attach, []string{"jail.start"})
}

func (r *Runner) reconcileRecords(ctx context.Context) ([]jail.Jail, error) {
	if r.reconciler != nil {
		return r.reconciler.Reconcile(ctx)
	}
	file, err := r.store.LoadJails(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading jails: %w", err)
	}
	return file.Jails, nil
}

func (r *Runner) startRecord(ctx context.Context, target jail.Jail, attach bool, actions []string) (jail.Jail, error) {
	plan, err := r.prepareStartPlan(ctx, target, attach)
	if err != nil {
		return jail.Jail{}, err
	}
	if err := r.writeJailFiles(ctx, plan); err != nil {
		return jail.Jail{}, err
	}
	return r.launchStart(ctx, plan, actions)
}

func (r *Runner) prepareStartPlan(ctx context.Context, record jail.Jail, attach bool) (runPlan, error) {
	prefix, err := parseSubnet(r.defaults.Subnet)
	if err != nil {
		return runPlan{}, err
	}
	if !numeric(r.defaults.DevfsRuleset) {
		return runPlan{}, fmt.Errorf("%w: devfs_ruleset %q must be numeric", ErrInvalidOptions, r.defaults.DevfsRuleset)
	}
	if strings.TrimSpace(r.defaults.Interface) == "" {
		return runPlan{}, fmt.Errorf("%w: loopback interface is required", ErrInvalidOptions)
	}
	if !jail.ValidName(record.Name) || record.NetworkMode != jail.NetworkLoopbackAlias || record.Dataset == "" {
		return runPlan{}, fmt.Errorf("%w: jail %q has invalid persisted configuration", ErrInvalidOptions, record.Name)
	}
	resourceLimits, err := validateResourceLimits(r.limits, record.Resources)
	if err != nil {
		return runPlan{}, fmt.Errorf("jail %s: %w", record.Name, err)
	}
	address, err := netip.ParseAddr(record.Address)
	if err != nil || !address.Is4() || !prefix.Contains(address) {
		return runPlan{}, fmt.Errorf(
			"%w: jail %s address %q is unavailable",
			ErrInvalidOptions,
			record.Name,
			record.Address,
		)
	}
	recordImage, err := r.lookupRecordImage(ctx, record)
	if err != nil {
		return runPlan{}, err
	}
	if recordImage.Dataset == "" || recordImage.Snapshot == "" {
		return runPlan{}, fmt.Errorf("%w: image %s has no dataset or snapshot", ErrInvalidOptions, record.Image.Identity)
	}
	if err := r.checkMounted(ctx, record.Dataset); err != nil {
		return runPlan{}, err
	}
	mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return runPlan{}, fmt.Errorf("reading the mountpoint of %s: %w", record.Dataset, err)
	}
	if !usableMountpoint(mountpoint) {
		return runPlan{}, fmt.Errorf("dataset %s has an unusable mountpoint %q", record.Dataset, mountpoint)
	}
	unmountDevfs(ctx, r.jails, mountpoint)
	allocations, err := r.ensureAllocations(ctx, record)
	if err != nil {
		return runPlan{}, err
	}
	runtime, err := resolveStartRuntime(record, mountpoint, attach, r.readFile)
	if err != nil {
		return runPlan{}, err
	}
	planRecord := record
	planRecord.Command = runtime.command
	return runPlan{
		record:         planRecord,
		image:          recordImage,
		interfaceName:  r.defaults.Interface,
		addressCIDR:    record.Address + "/" + strconv.Itoa(prefix.Bits()),
		devfsRuleset:   r.defaults.DevfsRuleset,
		allow:          jailAllowances(allocations),
		startScript:    runtime.startScript,
		launch:         runtime.launch,
		mountpoint:     mountpoint,
		attach:         attach,
		redirects:      redirectsFor(allocations, record.Address),
		startOnly:      true,
		resourceLimits: resourceLimits,
	}, nil
}

func (r *Runner) lookupRecordImage(ctx context.Context, record jail.Jail) (jail.Image, error) {
	images, err := r.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading images: %w", err)
	}
	ref := record.Image.Identity
	if ref == "" && record.Image.Repository != "" && record.Image.Tag != "" {
		ref = record.Image.Repository + ":" + record.Image.Tag
		if record.Image.Digest != "" {
			ref += "@" + record.Image.Digest
		}
	}
	recordImage, err := image.Lookup(images.Images, ref)
	if err != nil {
		if errors.Is(err, image.ErrImageNotFound) {
			return jail.Image{}, fmt.Errorf("%w: %s", ErrImageNotRegistered, ref)
		}
		return jail.Image{}, err
	}
	return recordImage, nil
}

func (r *Runner) ensureAllocations(ctx context.Context, record jail.Jail) ([]state.PortAllocation, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return nil, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading port allocations: %w", err)
	}
	changed := false
	hasAddress := false
	for _, allocation := range ports.Addresses {
		if allocation.JailID == record.ID && allocation.Address == record.Address {
			hasAddress = true
			continue
		}
		if allocation.Address == record.Address && allocation.JailID != record.ID {
			return nil, fmt.Errorf("%w: %s", ErrAddressUnavailable, record.Address)
		}
	}
	if !hasAddress {
		ports.Addresses = append(ports.Addresses, state.AddressAllocation{
			Address: record.Address, JailID: record.ID, AllocatedAt: r.now().UTC(),
		})
		changed = true
	}
	allocations := make([]state.PortAllocation, 0)
	usedPorts := make(map[string]bool, len(ports.Ports))
	for _, allocation := range ports.Ports {
		if allocation.JailID == record.ID {
			allocations = append(allocations, allocation)
			continue
		}
		usedPorts[portKey(allocation.HostIP, allocation.HostPort, allocation.Protocol)] = true
	}
	if len(allocations) == 0 {
		for _, binding := range record.Ports {
			allocation, err := allocationFromBinding(binding, record.ID, r.now().UTC())
			if err != nil {
				return nil, err
			}
			key := portKey(allocation.HostIP, allocation.HostPort, allocation.Protocol)
			if usedPorts[key] {
				return nil, fmt.Errorf("%w: host port %d/%s", state.ErrPortInUse, allocation.HostPort, allocation.Protocol)
			}
			usedPorts[key] = true
			allocations = append(allocations, allocation)
			ports.Ports = append(ports.Ports, allocation)
			changed = true
		}
	}
	if changed {
		if err := r.store.SavePorts(ctx, ports); err != nil {
			return nil, fmt.Errorf("reserving allocations for %s: %w", record.Address, err)
		}
	}
	return allocations, nil
}

func portKey(hostIP string, hostPort int, protocol string) string {
	if hostIP == "" {
		hostIP = "0.0.0.0"
	}
	return hostIP + "/" + strconv.Itoa(hostPort) + "/" + protocol
}

func allocationFromBinding(binding jail.PortBinding, jailed string, now time.Time) (state.PortAllocation, error) {
	hostPort, err := strconv.Atoi(binding.HostPort)
	if err != nil || hostPort < 1 || hostPort > 65535 {
		return state.PortAllocation{}, fmt.Errorf("%w: host port %q", ErrInvalidOptions, binding.HostPort)
	}
	jailPort, err := strconv.Atoi(binding.JailPort)
	if err != nil || jailPort < 1 || jailPort > 65535 {
		return state.PortAllocation{}, fmt.Errorf("%w: jail port %q", ErrInvalidOptions, binding.JailPort)
	}
	protocol := binding.Protocol
	if protocol == "" {
		protocol = "tcp"
	}
	if protocol != "tcp" && protocol != "udp" {
		return state.PortAllocation{}, fmt.Errorf("%w: protocol %q", ErrInvalidOptions, protocol)
	}
	hostIP := binding.HostIP
	if hostIP == "" {
		hostIP = "0.0.0.0"
	}
	return state.PortAllocation{
		HostIP: hostIP, HostPort: hostPort, JailPort: jailPort, Protocol: protocol,
		JailID: jailed, AllocatedAt: now,
	}, nil
}

func (r *Runner) launchStart(ctx context.Context, plan runPlan, actions []string) (jail.Jail, error) {
	if err := r.addresses.AddAddress(ctx, plan.interfaceName, plan.addressCIDR); err != nil {
		return jail.Jail{}, r.rollbackStart(ctx, plan, false, false,
			fmt.Errorf("adding %s to %s: %w", plan.addressCIDR, plan.interfaceName, err))
	}
	jid, err := r.jails.Start(ctx, plan.jailParams(plan.mountpoint))
	if err != nil {
		return jail.Jail{}, r.rollbackStart(ctx, plan, true, false,
			fmt.Errorf("starting jail %s: %w", plan.record.Name, err))
	}
	running, err := r.finishStart(ctx, &plan, jid, actions)
	if err != nil {
		return jail.Jail{}, err
	}
	if len(plan.redirects) > 0 {
		if _, err := r.redirects.ApplyRedirects(ctx, plan.record.ID, plan.redirects); err != nil {
			return jail.Jail{}, r.rollbackStart(ctx, plan, true, true,
				fmt.Errorf("publishing ports: %w", err))
		}
	}
	if plan.attach {
		return r.attach(ctx, plan, running)
	}
	return running, nil
}

func (r *Runner) rollbackStart(ctx context.Context, plan runPlan, aliasAdded, started bool, cause error) error {
	failures := []error{cause}
	failures = r.clearRollbackLimits(ctx, plan, failures)
	if started {
		if err := r.jails.Remove(ctx, plan.record.Name); err != nil {
			failures = append(failures, fmt.Errorf("removing jail %s: %w", plan.record.Name, err))
		}
	}
	if len(plan.redirects) > 0 && r.redirects != nil {
		if err := r.redirects.RemoveRedirects(ctx, plan.record.ID); err != nil {
			failures = append(failures, fmt.Errorf("removing pf rules for %s: %w", plan.record.ID, err))
		}
	}
	if aliasAdded {
		if err := r.addresses.RemoveAddress(ctx, plan.interfaceName, plan.addressCIDR); err != nil {
			failures = append(failures, fmt.Errorf("removing %s from %s: %w",
				plan.addressCIDR, plan.interfaceName, err))
		}
	}
	if err := r.restoreStopped(ctx, plan); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (r *Runner) restoreStopped(ctx context.Context, plan runPlan) error {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state for rollback: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	records, err := r.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails for rollback: %w", err)
	}
	for i := range records.Jails {
		record := &records.Jails[i]
		if record.ID != plan.record.ID {
			continue
		}
		if record.State == jail.StateStopped && record.JID == 0 {
			return nil
		}
		record.State = jail.StateStopped
		record.JID = 0
		record.AppliedResources = jail.ResourceConfig{}
		record.ExitCode = clonePtr(plan.record.ExitCode)
		record.StartedAt = clonePtr(plan.record.StartedAt)
		record.FinishedAt = clonePtr(plan.record.FinishedAt)
		if err := r.store.SaveJails(ctx, records); err != nil {
			return fmt.Errorf("restoring stopped jail %s: %w", plan.record.ID, err)
		}
		return nil
	}
	return fmt.Errorf("restoring stopped jail %s: %w", plan.record.ID, ErrJailNotFound)
}

func clonePtr[T any](value *T) *T {
	if value == nil {
		return nil
	}
	out := *value
	return &out
}

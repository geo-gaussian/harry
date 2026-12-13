package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/image"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

// Error classes reported by the run service.
var (
	// ErrInvalidOptions reports options that cannot create a jail.
	ErrInvalidOptions = errors.New("invalid run options")
	// ErrNameInUse reports a jail name already held by state or the host.
	ErrNameInUse = errors.New("jail name is already in use")
	// ErrIDInUse reports a generated jail identifier that already exists.
	ErrIDInUse = errors.New("jail id is already in use")
	// ErrAddressUnavailable reports a requested address outside the pool or in use.
	ErrAddressUnavailable = errors.New("jail address is unavailable")
	// ErrAddressExhausted reports an address pool with no free address.
	ErrAddressExhausted = errors.New("jail address pool is exhausted")
	// ErrImageNotRegistered reports an image that must be pulled first.
	ErrImageNotRegistered = errors.New("image is not registered")
)

var jailIDPattern = regexp.MustCompile(`^[0-9a-f]{10}$`)

var randRead = rand.Read

// RunOptions is everything one run needs from configuration and flags.
type RunOptions struct {
	Name              string
	IP                string
	Hostname          string
	RuntimeMode       jail.RuntimeMode
	Command           []string
	Publish           []string
	Attach            bool
	DatasetRoot       string
	DataDir           string
	Subnet            string
	Interface         string
	ExternalInterface string
	DevfsRuleset      string
}

// addressManager adds and removes a jail address on the loopback interface.
type addressManager interface {
	AddAddress(ctx context.Context, ifName, cidr string) error
	RemoveAddress(ctx context.Context, ifName, cidr string) error
}

// redirectManager publishes and removes a jail's pf redirects.
type redirectManager interface {
	ApplyRedirects(ctx context.Context, jailID string, redirects []network.Redirect) (network.Report, error)
	RemoveRedirects(ctx context.Context, jailID string) error
}

// Runner creates and starts a jail from a registered image.
type Runner struct {
	datasets  zfs.Manager
	jails     jail.Manager
	addresses addressManager
	redirects redirectManager
	release   NetworkReleaser
	store     state.Store
	now       func() time.Time
	newID     func() (string, error)
	remove    func(string) error
	writeFile func(string, []byte, os.FileMode) error
}

// New returns a run service.
func New(datasets zfs.Manager, jails jail.Manager, addresses addressManager, store state.Store) *Runner {
	return &Runner{
		datasets:  datasets,
		jails:     jails,
		addresses: addresses,
		store:     store,
		now:       time.Now,
		newID:     newJailID,
		remove:    os.Remove,
		writeFile: os.WriteFile,
	}
}

// WithRedirects returns the runner configured to publish and remove pf rules.
func (r *Runner) WithRedirects(redirects redirectManager) *Runner {
	r.redirects = redirects
	return r
}

// WithNetworkRelease returns the runner configured to release host resources
// after an attached command exits.
func (r *Runner) WithNetworkRelease(release NetworkReleaser) *Runner {
	r.release = release
	return r
}

type runPlan struct {
	record        jail.Jail
	image         jail.Image
	interfaceName string
	addressCIDR   string
	devfsRuleset  string
	allow         []string
	startScript   []byte
	mountpoint    string
	attach        bool
	redirects     []network.Redirect
}

// Run resolves the image, reserves an address and a creating record, clones
// the image snapshot, starts the jail and marks the record running. Any
// failure rolls back the clone, address, config and record.
func (r *Runner) Run(ctx context.Context, ref string, options RunOptions) (jail.Jail, error) {
	plan, err := r.prepare(ctx, ref, options)
	if err != nil {
		return jail.Jail{}, err
	}
	return r.start(ctx, plan)
}

func (r *Runner) prepare(ctx context.Context, ref string, options RunOptions) (runPlan, error) {
	prefix, err := parseSubnet(options.Subnet)
	if err != nil {
		return runPlan{}, err
	}
	if strings.TrimSpace(options.DatasetRoot) == "" || strings.TrimSpace(options.DataDir) == "" {
		return runPlan{}, fmt.Errorf("%w: dataset root and data directory are required", ErrInvalidOptions)
	}
	if !numeric(options.DevfsRuleset) {
		return runPlan{}, fmt.Errorf("%w: devfs_ruleset %q must be numeric", ErrInvalidOptions, options.DevfsRuleset)
	}
	if strings.TrimSpace(options.Interface) == "" {
		return runPlan{}, fmt.Errorf("%w: loopback interface is required", ErrInvalidOptions)
	}

	mode := options.RuntimeMode
	if mode == "" {
		mode = jail.RuntimeEntryPoint
	}
	command := append([]string(nil), options.Command...)
	switch mode {
	case jail.RuntimeEntryPoint:
		if len(command) == 0 {
			command = []string{"/bin/sh"}
		}
	case jail.RuntimeRunControl:
		if len(command) != 0 {
			return runPlan{}, fmt.Errorf("%w: run-control does not accept a command", ErrInvalidOptions)
		}
	default:
		return runPlan{}, fmt.Errorf("%w: unknown runtime mode %q", ErrInvalidOptions, mode)
	}
	var startScript []byte
	if mode == jail.RuntimeEntryPoint {
		if _, err := jail.RenderStartScript(command); err != nil {
			return runPlan{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
		}
		if options.Attach {
			startScript = jail.RenderAttachedScript()
		} else {
			startScript, _ = jail.RenderStartScript(command)
		}
	}

	id, err := r.newID()
	if err != nil {
		return runPlan{}, fmt.Errorf("generating a jail id: %w", err)
	}
	if !jailIDPattern.MatchString(id) {
		return runPlan{}, fmt.Errorf("%w: generated id %q", ErrInvalidOptions, id)
	}
	name := options.Name
	if name == "" {
		name = "hp-" + id
	}
	if !jail.ValidName(name) {
		return runPlan{}, fmt.Errorf("%w: name %q is not valid", ErrInvalidOptions, name)
	}
	hostname := options.Hostname
	if hostname == "" {
		hostname = name
	}
	if !jail.ValidName(hostname) {
		return runPlan{}, fmt.Errorf("%w: hostname %q is not valid", ErrInvalidOptions, hostname)
	}

	running, err := r.jails.List(ctx)
	if err != nil {
		return runPlan{}, fmt.Errorf("checking running jails: %w", err)
	}
	for _, runtime := range running {
		if runtime.Name == name {
			return runPlan{}, fmt.Errorf("%w: %s is running", ErrNameInUse, name)
		}
	}

	dataset := strings.TrimRight(options.DatasetRoot, "/") + "/jails/" + id
	configPath := filepath.Join(options.DataDir, "jails", id+".conf")

	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return runPlan{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	images, err := r.store.LoadImages(ctx)
	if err != nil {
		return runPlan{}, fmt.Errorf("loading images: %w", err)
	}
	recordImage, err := image.Lookup(images.Images, ref)
	if err != nil {
		if errors.Is(err, image.ErrImageNotFound) {
			return runPlan{}, fmt.Errorf("%w: %s; run hp pull %s", ErrImageNotRegistered, ref, ref)
		}
		return runPlan{}, err
	}
	if recordImage.Dataset == "" || recordImage.Snapshot == "" {
		return runPlan{}, fmt.Errorf("%w: image %s has no dataset or snapshot", ErrInvalidOptions, ref)
	}

	jails, err := r.store.LoadJails(ctx)
	if err != nil {
		return runPlan{}, fmt.Errorf("loading jails: %w", err)
	}
	for _, record := range jails.Jails {
		if record.ID == id {
			return runPlan{}, fmt.Errorf("%w: %s", ErrIDInUse, id)
		}
		if record.Name == name {
			return runPlan{}, fmt.Errorf("%w: %s", ErrNameInUse, name)
		}
	}
	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return runPlan{}, fmt.Errorf("loading port allocations: %w", err)
	}
	bindings, err := ParsePublish(options.Publish)
	if err != nil {
		return runPlan{}, err
	}
	if len(bindings) > 0 && (r.redirects == nil || strings.TrimSpace(options.ExternalInterface) == "") {
		return runPlan{}, fmt.Errorf("%w: publishing ports needs a pf adapter and an external interface", ErrInvalidOptions)
	}
	allocations, err := state.AllocatePorts(ports.Ports, bindings, id, r.now().UTC())
	if err != nil {
		return runPlan{}, err
	}
	address, err := allocateAddress(prefix, options.IP, ports.Addresses)
	if err != nil {
		return runPlan{}, err
	}
	addressCIDR := address + "/" + strconv.Itoa(prefix.Bits())

	record := jail.Jail{
		ID:   id,
		Name: name,
		Image: jail.ImageRef{
			Identity:   recordImage.Identity,
			Repository: recordImage.Repository,
			Tag:        recordImage.Tag,
			Digest:     recordImage.Digest,
		},
		Hostname:      hostname,
		State:         jail.StateCreating,
		RuntimeMode:   mode,
		NetworkMode:   jail.NetworkLoopbackAlias,
		Address:       address,
		Command:       command,
		Ports:         portBindings(allocations),
		RestartPolicy: jail.RestartNo,
		Dataset:       dataset,
		ConfigPath:    configPath,
		CreatedAt:     r.now().UTC(),
	}

	ports.Addresses = append(ports.Addresses, state.AddressAllocation{
		Address:     address,
		JailID:      id,
		AllocatedAt: record.CreatedAt,
	})
	ports.Ports = append(ports.Ports, allocations...)
	jails.Jails = append(jails.Jails, record)

	if err := r.store.SavePorts(ctx, ports); err != nil {
		return runPlan{}, fmt.Errorf("reserving allocations for %s: %w", address, err)
	}
	if err := r.store.SaveJails(ctx, jails); err != nil {
		// The reservations succeeded; release them before returning.
		ports.Addresses = ports.Addresses[:len(ports.Addresses)-1]
		ports.Ports = ports.Ports[:len(ports.Ports)-len(allocations)]
		if rollbackErr := r.store.SavePorts(ctx, ports); rollbackErr != nil {
			return runPlan{}, errors.Join(
				fmt.Errorf("creating the jail record: %w", err),
				fmt.Errorf("releasing the reservations for %s: %w", address, rollbackErr),
			)
		}
		return runPlan{}, fmt.Errorf("creating the jail record: %w", err)
	}

	return runPlan{
		record:        record,
		image:         recordImage,
		interfaceName: options.Interface,
		addressCIDR:   addressCIDR,
		devfsRuleset:  options.DevfsRuleset,
		allow:         jailAllowances(allocations),
		startScript:   startScript,
		attach:        options.Attach,
		redirects:     redirectsFor(allocations, address),
	}, nil
}

func (r *Runner) start(ctx context.Context, plan runPlan) (jail.Jail, error) {
	record := plan.record
	snapshot := plan.image.Dataset + "@" + plan.image.Snapshot

	if err := r.addresses.AddAddress(ctx, plan.interfaceName, plan.addressCIDR); err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, false, false, false,
			fmt.Errorf("adding %s to %s: %w", plan.addressCIDR, plan.interfaceName, err))
	}
	if err := r.datasets.Clone(ctx, snapshot, record.Dataset); err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, false, false,
			fmt.Errorf("cloning %s: %w", snapshot, err))
	}
	if err := r.checkMounted(ctx, record.Dataset); err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false, err)
	}
	mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
			fmt.Errorf("reading the mountpoint of %s: %w", record.Dataset, err))
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" || !filepath.IsAbs(mountpoint) {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
			fmt.Errorf("dataset %s has an unusable mountpoint %q", record.Dataset, mountpoint))
	}
	plan.mountpoint = mountpoint
	if len(plan.startScript) > 0 {
		path := filepath.Join(mountpoint, strings.TrimPrefix(jail.DefaultStartScript, "/"))
		if err := r.writeFile(path, plan.startScript, 0o700); err != nil {
			return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
				fmt.Errorf("writing the start script: %w", err))
		}
	}

	params := jail.Params{
		ID:           record.ID,
		Name:         record.Name,
		Path:         mountpoint,
		Hostname:     record.Hostname,
		IP4Addr:      record.Address,
		DevfsRuleset: plan.devfsRuleset,
		RuntimeMode:  record.RuntimeMode,
		Command:      record.Command,
		Allow:        plan.allow,
		ConfigPath:   record.ConfigPath,
	}
	jid, err := r.jails.Start(ctx, params)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
			fmt.Errorf("starting jail %s: %w", record.Name, err))
	}

	running, err := r.markRunning(ctx, record.ID, jid)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, true, err)
	}
	if len(plan.redirects) > 0 {
		if _, err := r.redirects.ApplyRedirects(ctx, record.ID, plan.redirects); err != nil {
			return jail.Jail{}, r.rollback(ctx, plan, true, true, true,
				fmt.Errorf("publishing ports: %w", err))
		}
	}
	if plan.attach {
		return r.attach(ctx, plan, running)
	}
	return running, nil
}

func (r *Runner) attach(ctx context.Context, plan runPlan, running jail.Jail) (jail.Jail, error) {
	stop := holdInterrupts()
	defer stop()
	result, err := r.jails.Exec(ctx, running.Name, running.Command, true)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, true,
			fmt.Errorf("running the command: %w", err))
	}

	var failures []error
	if err := r.writeExitStatus(plan, result.ExitCode); err != nil {
		failures = append(failures, err)
	}
	_, removeErr := r.removeAttachedJail(ctx, running)
	if removeErr != nil {
		failures = append(failures, removeErr)
		return jail.Jail{}, errors.Join(failures...)
	}
	if r.release != nil {
		if err := r.release.Release(ctx, running); err != nil {
			failures = append(failures, fmt.Errorf("releasing network resources: %w", err))
		}
	}
	record, markErr := r.markExited(ctx, running, result.ExitCode)
	if markErr != nil {
		failures = append(failures, markErr)
	}
	if len(failures) > 0 {
		return jail.Jail{}, errors.Join(failures...)
	}
	return record, nil
}

func (r *Runner) writeExitStatus(plan runPlan, code int) error {
	if plan.mountpoint == "" {
		return fmt.Errorf("recording the exit status: no mountpoint")
	}
	path := filepath.Join(plan.mountpoint, strings.TrimPrefix(jail.DefaultExitFile, "/"))
	if err := r.writeFile(path, []byte(strconv.Itoa(code)+"\n"), 0o600); err != nil {
		return fmt.Errorf("recording the exit status: %w", err)
	}
	return nil
}

// removeAttachedJail removes the original jail only when the captured runtime
// JID and the running state record still match. A replacement with the same
// name is left alone, and an already-absent original counts as cleaned up.
func (r *Runner) removeAttachedJail(ctx context.Context, target jail.Jail) (bool, error) {
	runtimes, err := r.jails.List(ctx)
	if err != nil {
		return false, fmt.Errorf("listing jails before cleanup: %w", err)
	}
	if !hasRuntimeJID(runtimes, target.Name, target.JID) {
		return false, nil
	}
	matches, err := r.attachedRecordMatches(ctx, target)
	if err != nil {
		return false, err
	}
	if !matches {
		return false, nil
	}
	if err := r.jails.Remove(ctx, target.Name); err != nil {
		return false, fmt.Errorf("stopping the jail after the command: %w", err)
	}
	return true, nil
}

func (r *Runner) attachedRecordMatches(ctx context.Context, target jail.Jail) (bool, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return false, fmt.Errorf("locking state before cleanup: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	records, err := r.store.LoadJails(ctx)
	if err != nil {
		return false, fmt.Errorf("loading jails before cleanup: %w", err)
	}
	for _, record := range records.Jails {
		if record.ID == target.ID {
			return record.Name == target.Name &&
				record.JID == target.JID &&
				record.State == jail.StateRunning, nil
		}
	}
	return false, nil
}

func hasRuntimeJID(runtimes []jail.Runtime, name string, jid int) bool {
	for _, runtime := range runtimes {
		if runtime.Name == name && runtime.JID == jid {
			return true
		}
	}
	return false
}

func (r *Runner) markExited(ctx context.Context, target jail.Jail, code int) (jail.Jail, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	records, err := r.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("loading jails: %w", err)
	}
	for i := range records.Jails {
		record := &records.Jails[i]
		if record.ID != target.ID {
			continue
		}
		record.State = jail.StateExited
		record.JID = 0
		record.ExitCode = &code
		finished := r.now().UTC()
		record.FinishedAt = &finished
		if err := r.store.SaveJails(ctx, records); err != nil {
			return jail.Jail{}, fmt.Errorf("saving exited jail: %w", err)
		}
		outcome := state.OutcomeSuccess
		if code != 0 {
			outcome = state.OutcomeWarning
		}
		if err := r.store.AppendEvent(ctx, state.Event{
			Action:  "jail.exit",
			Subject: record.ID,
			Outcome: outcome,
			Detail:  map[string]any{"exit_code": code},
		}); err != nil {
			return jail.Jail{}, fmt.Errorf("recording exit for %s: %w", record.ID, err)
		}
		return *record, nil
	}
	return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, target.ID)
}

func (r *Runner) checkMounted(ctx context.Context, dataset string) error {
	mounted, err := r.datasets.GetProperty(ctx, dataset, "mounted")
	if err != nil {
		return fmt.Errorf("checking whether %s is mounted: %w", dataset, err)
	}
	if mounted != "yes" {
		return fmt.Errorf("dataset %s is not mounted", dataset)
	}
	return nil
}

func (r *Runner) markRunning(ctx context.Context, id string, jid int) (jail.Jail, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	jails, err := r.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("loading jails: %w", err)
	}
	for i := range jails.Jails {
		if jails.Jails[i].ID != id {
			continue
		}
		started := r.now().UTC()
		jails.Jails[i].State = jail.StateRunning
		jails.Jails[i].JID = jid
		jails.Jails[i].StartedAt = &started
		if err := r.store.SaveJails(ctx, jails); err != nil {
			return jail.Jail{}, fmt.Errorf("marking jail %s running: %w", id, err)
		}
		return jails.Jails[i], nil
	}
	return jail.Jail{}, fmt.Errorf("jail %s disappeared from state", id)
}

func (r *Runner) rollback(ctx context.Context, plan runPlan, aliasAdded, cloned, started bool, cause error) error {
	record := plan.record
	failures := []error{cause}
	if started {
		if err := r.jails.Remove(ctx, record.Name); err != nil {
			failures = append(failures, fmt.Errorf("removing jail %s: %w", record.Name, err))
		}
	}
	if len(plan.redirects) > 0 && r.redirects != nil {
		if err := r.redirects.RemoveRedirects(ctx, record.ID); err != nil {
			failures = append(failures, fmt.Errorf("removing pf rules for %s: %w", record.ID, err))
		}
	}
	if cloned {
		if runtimes, err := r.jails.List(ctx); err != nil {
			failures = append(failures, fmt.Errorf("listing jails for rollback: %w", err))
		} else if hasRuntime(runtimes, record.Name) {
			if err := r.jails.Remove(ctx, record.Name); err != nil {
				failures = append(failures, fmt.Errorf("removing jail %s: %w", record.Name, err))
			}
		}
		if mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint"); err == nil && usableMountpoint(mountpoint) {
			_ = r.jails.Unmount(ctx, filepath.Join(mountpoint, "dev"))
		}
		if err := r.datasets.Destroy(ctx, record.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			failures = append(failures, fmt.Errorf("destroying clone %s: %w", record.Dataset, err))
		}
	}
	if aliasAdded {
		if err := r.addresses.RemoveAddress(ctx, plan.interfaceName, plan.addressCIDR); err != nil {
			failures = append(failures, fmt.Errorf("removing %s from %s: %w",
				plan.addressCIDR, plan.interfaceName, err))
		}
	}
	if err := r.remove(record.ConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing config %s: %w", record.ConfigPath, err))
	}
	if err := r.removeState(ctx, record.ID); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (r *Runner) removeState(ctx context.Context, id string) error {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state for rollback: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	jails, err := r.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails for rollback: %w", err)
	}
	keptJails := jails.Jails[:0]
	for _, record := range jails.Jails {
		if record.ID != id {
			keptJails = append(keptJails, record)
		}
	}
	jails.Jails = keptJails

	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return fmt.Errorf("loading allocations for rollback: %w", err)
	}
	keptAddresses := ports.Addresses[:0]
	for _, allocation := range ports.Addresses {
		if allocation.JailID != id {
			keptAddresses = append(keptAddresses, allocation)
		}
	}
	ports.Addresses = keptAddresses
	keptPorts := ports.Ports[:0]
	for _, allocation := range ports.Ports {
		if allocation.JailID != id {
			keptPorts = append(keptPorts, allocation)
		}
	}
	ports.Ports = keptPorts

	var failures []error
	if err := r.store.SaveJails(ctx, jails); err != nil {
		failures = append(failures, fmt.Errorf("removing the jail record: %w", err))
	}
	if err := r.store.SavePorts(ctx, ports); err != nil {
		failures = append(failures, fmt.Errorf("releasing allocations: %w", err))
	}
	return errors.Join(failures...)
}

func parseSubnet(cidr string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() > 30 {
		return netip.Prefix{}, fmt.Errorf("%w: subnet %q", ErrInvalidOptions, cidr)
	}
	return prefix.Masked(), nil
}

func allocateAddress(prefix netip.Prefix, requested string, allocated []state.AddressAllocation) (string, error) {
	used := make(map[string]bool, len(allocated))
	for _, allocation := range allocated {
		used[allocation.Address] = true
	}

	network := prefix.Masked().Addr()
	gateway := network.Next()
	broadcast := broadcastAddress(prefix)

	if requested != "" {
		address, err := netip.ParseAddr(requested)
		if err != nil || !address.Is4() || !prefix.Contains(address) ||
			address == network || address == gateway || address == broadcast {
			return "", fmt.Errorf("%w: %s", ErrAddressUnavailable, requested)
		}
		if used[address.String()] {
			return "", fmt.Errorf("%w: %s", ErrAddressUnavailable, requested)
		}
		return address.String(), nil
	}

	for address := gateway.Next(); address.IsValid() && address != broadcast; address = address.Next() {
		if !used[address.String()] {
			return address.String(), nil
		}
	}
	return "", ErrAddressExhausted
}

func broadcastAddress(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Masked().Addr().As4()
	value := binary.BigEndian.Uint32(bytes[:])
	hostBits := 32 - prefix.Bits()
	value |= uint32((uint64(1) << hostBits) - 1)
	var result [4]byte
	binary.BigEndian.PutUint32(result[:], value)
	return netip.AddrFrom4(result)
}

func numeric(value string) bool {
	if value == "" {
		return false
	}
	if _, err := strconv.Atoi(value); err != nil {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func newJailID() (string, error) {
	bytes := make([]byte, 5)
	if _, err := randRead(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func portBindings(allocations []state.PortAllocation) []jail.PortBinding {
	bindings := make([]jail.PortBinding, 0, len(allocations))
	for _, allocation := range allocations {
		bindings = append(bindings, jail.PortBinding{
			HostIP:   allocation.HostIP,
			HostPort: strconv.Itoa(allocation.HostPort),
			JailPort: strconv.Itoa(allocation.JailPort),
			Protocol: allocation.Protocol,
		})
	}
	return bindings
}

func redirectsFor(allocations []state.PortAllocation, address string) []network.Redirect {
	redirects := make([]network.Redirect, 0, len(allocations))
	for _, allocation := range allocations {
		redirects = append(redirects, network.Redirect{
			HostIP:   allocation.HostIP,
			HostPort: allocation.HostPort,
			JailIP:   address,
			JailPort: allocation.JailPort,
			Protocol: allocation.Protocol,
		})
	}
	return redirects
}

func jailAllowances(allocations []state.PortAllocation) []string {
	for _, allocation := range allocations {
		if allocation.JailPort < 1024 {
			return []string{"reserved_ports"}
		}
	}
	return nil
}

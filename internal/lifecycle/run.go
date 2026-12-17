package lifecycle

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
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
	launch        jail.LaunchOptions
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
	resolved, err := resolveRunRuntime(mode, options, recordImage)
	if err != nil {
		return runPlan{}, err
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
		Command:       resolved.command,
		Ports:         portBindings(allocations),
		RestartPolicy: jail.RestartNo,
		Dataset:       dataset,
		ConfigPath:    configPath,
		CreatedAt:     r.now().UTC(),
	}
	applyImageMetadata(&record, recordImage)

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
		startScript:   resolved.startScript,
		launch:        resolved.launch,
		attach:        options.Attach,
		redirects:     redirectsFor(allocations, address),
	}, nil
}

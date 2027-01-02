package lifecycle

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"regexp"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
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

// RunOptions is everything one run or create needs from configuration and flags.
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
	LogDir            string
	Subnet            string
	Interface         string
	ExternalInterface string
	DevfsRuleset      string

	Networks       []NetworkSpec
	NetworkAliases []string
	Volumes        []string
	VolumesFrom    []string
	Resources      jail.ResourceConfig
	RestartPolicy  jail.RestartPolicy
	Capabilities   []jail.Capability
}

// StartOptions controls one start invocation.
type StartOptions struct {
	Attach      bool
	Interactive bool
	DetachKeys  string
}

// RestartOptions controls one restart invocation.
type RestartOptions struct {
	Signal  string
	Timeout time.Duration
}

// addressManager adds and removes a jail address on the loopback interface.
type addressManager interface {
	AddAddress(ctx context.Context, ifName, cidr string) error
	RemoveAddress(ctx context.Context, ifName, cidr string) error
}

type mountManager interface {
	Validate(ctx context.Context, mounts []jail.Mount) error
	MountAll(ctx context.Context, root string, mounts []jail.Mount) error
	UnmountAll(ctx context.Context, root string, mounts []jail.Mount) error
}

// redirectManager publishes and removes a jail's pf redirects.
type redirectManager interface {
	ApplyRedirects(ctx context.Context, jailID string, redirects []network.Redirect) (network.Report, error)
	RemoveRedirects(ctx context.Context, jailID string) error
}

type volumeManager interface {
	CreateAnonymous(ctx context.Context) (jail.Volume, error)
	Remove(ctx context.Context, ref string) (jail.Volume, error)
}

// Runner creates, starts and restarts jails.
type Runner struct {
	datasets     zfs.Manager
	jails        jail.Manager
	addresses    addressManager
	networks     NetworkMembershipManager
	redirects    redirectManager
	mounts       mountManager
	volumes      volumeManager
	limits       limits.Controller
	release      NetworkReleaser
	reconciler   ReconcileService
	store        state.Store
	now          func() time.Time
	newID        func() (string, error)
	remove       func(string) error
	writeFile    func(string, []byte, os.FileMode) error
	readFile     func(string) ([]byte, error)
	mkdirAll     func(string, os.FileMode) error
	sleep        func(time.Duration)
	pollInterval time.Duration
	defaults     RunOptions
}

// New returns a run service.
func New(datasets zfs.Manager, jails jail.Manager, addresses addressManager, store state.Store) *Runner {
	return &Runner{
		datasets:     datasets,
		jails:        jails,
		addresses:    addresses,
		store:        store,
		now:          time.Now,
		newID:        newJailID,
		remove:       os.Remove,
		writeFile:    os.WriteFile,
		readFile:     os.ReadFile,
		mkdirAll:     os.MkdirAll,
		sleep:        time.Sleep,
		pollInterval: 100 * time.Millisecond,
	}
}

// WithNetworks returns the runner configured for helper-backed VNET memberships.
func (r *Runner) WithNetworks(networks NetworkMembershipManager) *Runner {
	r.networks = networks
	return r
}

// WithRedirects returns the runner configured to publish and remove pf rules.
func (r *Runner) WithRedirects(redirects redirectManager) *Runner {
	r.redirects = redirects
	return r
}

func (r *Runner) WithMounts(mounts mountManager) *Runner {
	r.mounts = mounts
	return r
}

// WithVolumes returns the runner configured with a helper-backed volume manager.
func (r *Runner) WithVolumes(volumes volumeManager) *Runner {
	r.volumes = volumes
	return r
}

// WithLimits returns the runner configured to apply and clear resource limits.
func (r *Runner) WithLimits(controller limits.Controller) *Runner {
	r.limits = controller
	return r
}

// WithNetworkRelease returns the runner configured to release host resources
// after an attached command exits.
func (r *Runner) WithNetworkRelease(release NetworkReleaser) *Runner {
	r.release = release
	return r
}

// WithReconciler returns the runner configured to reconcile before start.
func (r *Runner) WithReconciler(reconciler ReconcileService) *Runner {
	r.reconciler = reconciler
	return r
}

// WithDefaults returns the runner configured with host defaults for start.
func (r *Runner) WithDefaults(options RunOptions) *Runner {
	r.defaults = options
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
	startOnly     bool
	vnet          bool
	created       []createdMembership

	mounted        bool
	createdVolumes []jail.Volume
	resourceLimits limits.CanonicalLimits
	limitsApplied  bool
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

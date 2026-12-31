package jail

import "time"

type State string

const (
	StateRunning  State = "running"
	StateStopped  State = "stopped"
	StateCreating State = "creating"
	StateRemoving State = "removing"
	StatePaused   State = "paused"
	StateExited   State = "exited"
	StateError    State = "error"
	// StatePartial marks a record left behind by a crashed run. The record can
	// be cleaned up with rm, and it is never reported as running.
	StatePartial State = "partial"
)

// RuntimeMode is how a jail starts and stops.
type RuntimeMode string

const (
	// RuntimeEntryPoint runs one foreground process and exits with it.
	RuntimeEntryPoint RuntimeMode = "entry-point"
	// RuntimeRunControl boots /etc/rc and shuts down through /etc/rc.shutdown.
	RuntimeRunControl RuntimeMode = "run-control"
)

// NetworkMode is how a jail is attached to the network.
type NetworkMode string

const (
	// NetworkModeVNET gives the jail its own network stack attached to managed
	// virtual networks.
	NetworkModeVNET NetworkMode = "vnet"
	// NetworkLoopbackAlias is the legacy Phase 1/2 mode. Records using it are
	// readable for inspect and removal only.
	NetworkLoopbackAlias NetworkMode = "loopback-alias"
)

// ImageRef is the structured image reference a jail was created from.
type ImageRef struct {
	Identity   string `json:"identity"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Digest     string `json:"digest"`
}

type RestartPolicy string

const (
	RestartNo            RestartPolicy = "no"
	RestartAlways        RestartPolicy = "always"
	RestartOnFailure     RestartPolicy = "on-failure"
	RestartUnlessStopped RestartPolicy = "unless-stopped"
)

// Jail is the runtime representation of a FreeBSD jail.
type Jail struct {
	ID           string            `json:"id"`
	JID          int               `json:"jid,omitempty"`
	Name         string            `json:"name"`
	Image        ImageRef          `json:"image"`
	Hostname     string            `json:"hostname"`
	State        State             `json:"state"`
	RuntimeMode  RuntimeMode       `json:"runtime_mode"`
	NetworkMode  NetworkMode       `json:"network_mode"`
	Address      string            `json:"address"`
	ExitCode     *int              `json:"exit_code,omitempty"`
	Command      []string          `json:"command"`
	Entrypoint   []string          `json:"entrypoint,omitempty"`
	User         string            `json:"user,omitempty"`
	WorkDir      string            `json:"work_dir,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	Mounts       []Mount           `json:"mounts,omitempty"`
	Networks     []NetworkEndpoint `json:"networks,omitempty"`
	Capabilities []Capability      `json:"capabilities,omitempty"`
	Ports        []PortBinding     `json:"ports,omitempty"`
	Resources    ResourceConfig    `json:"resources"`
	// AppliedResources records the values confirmed on the host.
	AppliedResources ResourceConfig `json:"applied_resources,omitempty"`
	StopSignal       string         `json:"stop_signal,omitempty"`
	StopTimeout      int            `json:"stop_timeout,omitempty"`
	RestartPolicy    RestartPolicy  `json:"restart_policy"`
	Dataset          string         `json:"dataset"`
	ConfigPath       string         `json:"config_path"`
	LogPath          string         `json:"log_path,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
	StartedAt        *time.Time     `json:"started_at,omitempty"`
	FinishedAt       *time.Time     `json:"finished_at,omitempty"`
}

// Mount types and origins recorded for Phase 3 volume inheritance.
const (
	MountTypeVolume = "volume"
	MountTypeBind   = "bind"

	MountOriginExplicit    = "explicit"
	MountOriginVolumesFrom = "volumes-from"
	MountOriginImageVolume = "image-volume"
)

// Mount represents a filesystem mount inside a jail (nullfs or ZFS).
type Mount struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Type        string `json:"type"`
	VolumeName  string `json:"volume_name,omitempty"`
	Anonymous   bool   `json:"anonymous,omitempty"`
	Origin      string `json:"origin,omitempty"`
	ReadOnly    bool   `json:"read_only"`
}

// NetworkEndpoint describes a jail's attachment to a virtual network.
type NetworkEndpoint struct {
	NetworkID   string   `json:"network_id"`
	NetworkName string   `json:"network_name"`
	EpairHost   string   `json:"epair_host"`
	EpairJail   string   `json:"epair_jail"`
	IPAddress   string   `json:"ip_address"`
	IPv6Address string   `json:"ipv6_address,omitempty"`
	MacAddress  string   `json:"mac_address,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
}

// PortBinding maps a jail-internal port to a host port via pf(4).
type PortBinding struct {
	HostIP   string `json:"host_ip,omitempty"`
	HostPort string `json:"host_port"`
	JailPort string `json:"jail_port"`
	Protocol string `json:"protocol"`
}

// ResourceConfig mirrors RCTL-based resource limits.
type ResourceConfig struct {
	CPUs       string `json:"cpus,omitempty"`
	CPUSetCPUs string `json:"cpuset_cpus,omitempty"`
	Memory     string `json:"memory,omitempty"`
	MemorySwap string `json:"memory_swap,omitempty"`
	PidsLimit  int64  `json:"pids_limit,omitempty"`
}

// CommandForm is the Docker form of a command specification.
type CommandForm string

const (
	// CommandExec executes argv directly without a shell.
	CommandExec CommandForm = "exec"
	// CommandShell executes a script through the image SHELL.
	CommandShell CommandForm = "shell"
)

// CommandSpec keeps the Docker command form and payload.
type CommandSpec struct {
	Form    CommandForm `json:"form"`
	Args    []string    `json:"args,omitempty"`
	Command string      `json:"command,omitempty"`
}

// Healthcheck is validated image healthcheck metadata. Phase 3 records and
// reports it without scheduling probes. Duration strings use Go duration
// syntax and are canonicalised by validation.
type Healthcheck struct {
	Form        CommandForm `json:"form"`
	Args        []string    `json:"args,omitempty"`
	Command     string      `json:"command,omitempty"`
	Interval    string      `json:"interval"`
	Timeout     string      `json:"timeout"`
	StartPeriod string      `json:"start_period"`
	Retries     int         `json:"retries"`
}

// ImageConfig is the runtime and build metadata stored on an image.
type ImageConfig struct {
	Env        map[string]string `json:"env,omitempty"`
	Expose     []string          `json:"expose,omitempty"`
	WorkDir    string            `json:"workdir,omitempty"`
	User       string            `json:"user,omitempty"`
	UserID     *int              `json:"user_id,omitempty"`
	GroupID    *int              `json:"group_id,omitempty"`
	Shell      []string          `json:"shell,omitempty"`
	Entrypoint *CommandSpec      `json:"entrypoint,omitempty"`
	Cmd        *CommandSpec      `json:"cmd,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Maintainer string            `json:"maintainer,omitempty"`
	StopSignal string            `json:"stop_signal,omitempty"`
	// Healthcheck is nil when unset or explicitly cleared with NONE.
	Healthcheck *Healthcheck `json:"healthcheck,omitempty"`
	// HealthcheckCleared distinguishes NONE from an inherited unset value.
	HealthcheckCleared bool     `json:"healthcheck_cleared,omitempty"`
	Volumes            []string `json:"volumes,omitempty"`
}

// ImageKind distinguishes pulled base images from built images.
type ImageKind string

const (
	// ImagePulled is an official base image pull.
	ImagePulled ImageKind = "pulled"
	// ImageBuilt is an image produced by the build engine.
	ImageBuilt ImageKind = "built"
)

// ImageExtension carries the Phase 2 image fields. It is embedded in Image so
// its fields serialise at the top level while older records remain readable
// with zero values.
type ImageExtension struct {
	Kind      ImageKind   `json:"kind,omitempty"`
	BaseImage string      `json:"base_image,omitempty"`
	Layers    []string    `json:"layers,omitempty"`
	Config    ImageConfig `json:"config,omitempty"`
}

// ScratchParent is the fixed parent identity of a single-layer imported image.
// It names no dataset and begins a new layer chain.
const ScratchParent = "scratch"

// Image is a FreeBSD base system template or a custom-built jail image.
type Image struct {
	ID              string            `json:"id,omitempty"`
	Identity        string            `json:"identity"`
	Repository      string            `json:"repository"`
	Tag             string            `json:"tag"`
	Digest          string            `json:"digest,omitempty"`
	SourceURL       string            `json:"source_url,omitempty"`
	Checksum        string            `json:"checksum,omitempty"`
	SizeBytes       int64             `json:"size_bytes"`
	Architecture    string            `json:"architecture,omitempty"`
	Release         string            `json:"release,omitempty"`
	Dataset         string            `json:"dataset,omitempty"`
	Snapshot        string            `json:"snapshot,omitempty"`
	EncodingVersion int               `json:"encoding_version"`
	Labels          map[string]string `json:"labels,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	ImageExtension
}

// Layer is one immutable content-addressed build layer record.
type Layer struct {
	Identity    string    `json:"identity"`
	Parent      string    `json:"parent"`
	Mode        string    `json:"mode"`
	Instruction string    `json:"instruction"`
	Dataset     string    `json:"dataset"`
	Snapshot    string    `json:"snapshot"`
	SizeBytes   int64     `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
	Skipped     bool      `json:"skipped,omitempty"`
	SkipPhase   string    `json:"skip_phase,omitempty"`
}

// BuildRecord is an active build transaction recorded in builds.json.
type BuildRecord struct {
	ID              string    `json:"id"`
	SourcePath      string    `json:"source_path"`
	Mode            string    `json:"mode"`
	Step            int       `json:"step"`
	Parent          string    `json:"parent"`
	WorkingDataset  string    `json:"working_dataset"`
	StagingSnapshot string    `json:"staging_snapshot"`
	JailName        string    `json:"jail_name,omitempty"`
	JailConfigPath  string    `json:"jail_config,omitempty"`
	Address         string    `json:"address,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Network is a virtual network backed by epair(4) and bridge(4).
type Network struct {
	ID        string                     `json:"id"`
	Name      string                     `json:"name"`
	Driver    string                     `json:"driver"`
	Subnet    string                     `json:"subnet,omitempty"`
	Gateway   string                     `json:"gateway,omitempty"`
	IPv6      bool                       `json:"ipv6"`
	Internal  bool                       `json:"internal"`
	Labels    map[string]string          `json:"labels,omitempty"`
	Jails     map[string]NetworkEndpoint `json:"jails,omitempty"`
	CreatedAt time.Time                  `json:"created_at"`
}

// Volume is a named storage resource (nullfs directory or ZFS dataset).
type Volume struct {
	ID         string            `json:"id,omitempty"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Dataset    string            `json:"dataset,omitempty"`
	Mountpoint string            `json:"mountpoint"`
	SizeBytes  int64             `json:"size_bytes,omitempty"`
	Anonymous  bool              `json:"anonymous,omitempty"`
	Options    map[string]string `json:"options,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Scope      string            `json:"scope"`
	CreatedAt  time.Time         `json:"created_at"`
}

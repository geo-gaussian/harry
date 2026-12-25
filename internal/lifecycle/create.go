package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// Create creates a stopped jail record, clone and persisted configuration.
func (r *Runner) Create(ctx context.Context, ref string, options RunOptions) (jail.Jail, error) {
	if options.Attach {
		return jail.Jail{}, fmt.Errorf("%w: create does not attach to a jail", ErrInvalidOptions)
	}
	plan, err := r.prepare(ctx, ref, options)
	if err != nil {
		return jail.Jail{}, err
	}
	cloned, err := r.provision(ctx, &plan)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, false, cloned, false, err)
	}
	record, err := r.markCreated(ctx, plan.record.ID)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, false, cloned, false, err)
	}
	return record, nil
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
	resourceLimits, restartPolicy, err := prepareRunLimits(r.limits, options)
	if err != nil {
		return runPlan{}, err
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
	logPath, err := state.LogPath(options.LogDir, id)
	if err != nil {
		return runPlan{}, fmt.Errorf("%w: %v", ErrInvalidOptions, err)
	}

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
			return runPlan{}, fmt.Errorf("%w: %s; run harry pull %s", ErrImageNotRegistered, ref, ref)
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
	var mounts []jail.Mount
	var volumes state.VolumesFile
	var createdVolumes []jail.Volume
	needsMounts := len(options.Volumes) > 0 || len(options.VolumesFrom) > 0 || len(recordImage.Config.Volumes) > 0
	if needsMounts {
		volumes, err = r.store.LoadVolumes(ctx)
		if err != nil {
			return runPlan{}, fmt.Errorf("loading volumes: %w", err)
		}
		mounts, createdVolumes, err = r.resolveRunMounts(ctx, options, recordImage.Config.Volumes, &volumes, jails.Jails)
		if err != nil {
			return runPlan{}, err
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
		RestartPolicy: restartPolicy,
		Resources:     resourceLimits.ResourceConfig(),
		Dataset:       dataset,
		ConfigPath:    configPath,
		LogPath:       logPath,
		CreatedAt:     r.now().UTC(),
	}
	applyImageMetadata(&record, recordImage)
	record.Mounts = mounts

	originalJails := state.JailsFile{SchemaVersion: jails.SchemaVersion, Jails: append([]jail.Jail(nil), jails.Jails...)}
	originalPorts := state.PortsFile{SchemaVersion: ports.SchemaVersion, Addresses: append([]state.AddressAllocation(nil), ports.Addresses...), Ports: append([]state.PortAllocation(nil), ports.Ports...)}
	originalVolumes := state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion, Volumes: append([]jail.Volume(nil), volumes.Volumes...)}
	savedJails, savedPorts, savedVolumes := false, false, false
	rollbackState := func(cause error) error {
		failures := []error{cause}
		if savedJails {
			if err := r.store.SaveJails(ctx, originalJails); err != nil {
				failures = append(failures, fmt.Errorf("restoring jail state: %w", err))
			}
		}
		if savedPorts {
			if err := r.store.SavePorts(ctx, originalPorts); err != nil {
				failures = append(failures, fmt.Errorf("releasing allocations for %s: %w", address, err))
			}
		}
		if savedVolumes {
			if err := r.store.SaveVolumes(ctx, originalVolumes); err != nil {
				failures = append(failures, fmt.Errorf("restoring volume state: %w", err))
			}
		}
		if err := r.cleanupCreatedVolumes(ctx, createdVolumes); err != nil {
			failures = append(failures, err)
		}
		return errors.Join(failures...)
	}
	ports.Addresses = append(ports.Addresses, state.AddressAllocation{
		Address:     address,
		JailID:      id,
		AllocatedAt: record.CreatedAt,
	})
	ports.Ports = append(ports.Ports, allocations...)
	jails.Jails = append(jails.Jails, record)
	if len(createdVolumes) > 0 {
		if err := r.store.SaveVolumes(ctx, volumes); err != nil {
			return runPlan{}, rollbackState(fmt.Errorf("saving anonymous volumes: %w", err))
		}
		savedVolumes = true
	}
	if err := r.store.SavePorts(ctx, ports); err != nil {
		return runPlan{}, rollbackState(fmt.Errorf("reserving allocations for %s: %w", address, err))
	}
	savedPorts = true
	if err := r.store.SaveJails(ctx, jails); err != nil {
		return runPlan{}, rollbackState(fmt.Errorf("creating the jail record: %w", err))
	}
	savedJails = true
	for _, created := range createdVolumes {
		if err := r.store.AppendEvent(ctx, state.Event{
			Action: "volume.create", Subject: created.ID, Outcome: state.OutcomeSuccess,
			Detail: state.SafeDetail(map[string]any{"name": created.Name, "driver": created.Driver}),
		}); err != nil {
			return runPlan{}, rollbackState(fmt.Errorf("recording volume %s: %w", created.Name, err))
		}
	}

	return runPlan{
		record:         record,
		image:          recordImage,
		interfaceName:  options.Interface,
		addressCIDR:    addressCIDR,
		devfsRuleset:   options.DevfsRuleset,
		allow:          jailAllowances(allocations),
		startScript:    resolved.startScript,
		launch:         resolved.launch,
		attach:         options.Attach,
		redirects:      redirectsFor(allocations, address),
		resourceLimits: resourceLimits,

		createdVolumes: createdVolumes,
	}, nil
}

// provision clones the image snapshot and writes the persistent start script
// and jail configuration. It reports whether the clone exists for rollback.
func (r *Runner) provision(ctx context.Context, plan *runPlan) (bool, error) {
	record := plan.record
	snapshot := plan.image.Dataset + "@" + plan.image.Snapshot
	if err := r.datasets.Clone(ctx, snapshot, record.Dataset); err != nil {
		return false, fmt.Errorf("cloning %s: %w", snapshot, err)
	}
	if err := r.checkMounted(ctx, record.Dataset); err != nil {
		return true, err
	}
	mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return true, fmt.Errorf("reading the mountpoint of %s: %w", record.Dataset, err)
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" || !filepath.IsAbs(mountpoint) {
		return true, fmt.Errorf("dataset %s has an unusable mountpoint %q", record.Dataset, mountpoint)
	}
	plan.mountpoint = mountpoint
	if len(record.Mounts) > 0 {
		if r.mounts == nil {
			return true, fmt.Errorf("%w: mount manager is not configured", ErrInvalidOptions)
		}
		if err := r.mounts.MountAll(ctx, mountpoint, record.Mounts); err != nil {
			return true, fmt.Errorf("mounting volumes for %s: %w", record.Name, err)
		}
		plan.mounted = true
	}
	if err := r.writeJailFiles(ctx, *plan); err != nil {
		return true, err
	}
	return true, nil
}

func (r *Runner) resolveRunMounts(ctx context.Context, options RunOptions, imageVolumes []string,
	volumes *state.VolumesFile, jails []jail.Jail) ([]jail.Mount, []jail.Volume, error) {
	created := make([]jail.Volume, 0)
	var validate func(jail.Mount) error
	if r.mounts != nil {
		validate = func(mount jail.Mount) error { return r.mounts.Validate(ctx, []jail.Mount{mount}) }
	}
	service := volume.New(r.store, r.datasets, options.DatasetRoot)
	mounts, err := volume.ResolveMounts(volume.MountRequest{
		VolumeSpecs: options.Volumes, VolumesFrom: options.VolumesFrom, ImageVolumes: imageVolumes,
	}, volumes.Volumes, jails, validate, func(string) (jail.Volume, error) {
		record, err := service.CreateAnonymousLocked(ctx, volumes)
		if err != nil {
			return jail.Volume{}, err
		}
		created = append(created, record)
		return record, nil
	})
	if err != nil {
		return nil, nil, errors.Join(err, r.cleanupCreatedVolumes(ctx, created))
	}
	if len(mounts) > 0 && r.mounts == nil {
		return nil, nil, errors.Join(fmt.Errorf("%w: mount manager is not configured", ErrInvalidOptions), r.cleanupCreatedVolumes(ctx, created))
	}
	return mounts, created, nil
}

func (r *Runner) cleanupCreatedVolumes(ctx context.Context, created []jail.Volume) error {
	failures := make([]error, 0)
	for _, record := range created {
		if err := r.datasets.Destroy(ctx, record.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			failures = append(failures, fmt.Errorf("removing anonymous volume dataset %s: %w", record.Dataset, err))
		}
	}
	return errors.Join(failures...)
}

func (r *Runner) writeJailFiles(ctx context.Context, plan runPlan) error {
	config, err := jail.RenderConfig(plan.jailParams(plan.mountpoint))
	if err != nil {
		return fmt.Errorf("rendering the jail config for %s: %w", plan.record.Name, err)
	}
	if len(plan.startScript) > 0 {
		path := filepath.Join(plan.mountpoint, strings.TrimPrefix(jail.DefaultStartScript, "/"))
		if err := r.writeFile(path, plan.startScript, 0o700); err != nil {
			return fmt.Errorf("writing the start script: %w", err)
		}
	}
	if err := r.mkdirAll(filepath.Dir(plan.record.ConfigPath), 0o700); err != nil {
		return fmt.Errorf("creating config directory for %s: %w", plan.record.Name, err)
	}
	if err := r.writeFile(plan.record.ConfigPath, config, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", plan.record.ConfigPath, err)
	}
	return nil
}

func (r *Runner) markCreated(ctx context.Context, id string) (jail.Jail, error) {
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
		if record.ID != id {
			continue
		}
		record.State = jail.StateStopped
		record.JID = 0
		record.ExitCode = nil
		record.StartedAt = nil
		record.FinishedAt = nil
		if err := r.store.SaveJails(ctx, records); err != nil {
			return jail.Jail{}, fmt.Errorf("saving created jail %s: %w", id, err)
		}
		if err := r.store.AppendEvent(ctx, state.Event{
			Action: "jail.create", Subject: record.ID, Outcome: state.OutcomeSuccess,
			Detail: map[string]any{"name": record.Name},
		}); err != nil {
			return jail.Jail{}, fmt.Errorf("recording creation of %s: %w", record.ID, err)
		}
		return *record, nil
	}
	return jail.Jail{}, fmt.Errorf("jail %s disappeared from state", id)
}

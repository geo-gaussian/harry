// Package volume manages persistent named volumes and their ZFS datasets.
package volume

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// Error classes reported by the volume service.
var (
	// ErrInvalidOptions reports a malformed name, driver, label or option.
	ErrInvalidOptions = errors.New("invalid volume options")
	// ErrAlreadyExists reports an existing volume name or ID.
	ErrAlreadyExists = errors.New("volume already exists")
	// ErrStorageExists reports an unrecorded dataset at the volume path.
	ErrStorageExists = errors.New("volume storage already exists")
	// ErrNotFound reports an unknown volume reference.
	ErrNotFound = errors.New("volume not found")
	// ErrAmbiguous reports a reference that matches both a name and an ID.
	ErrAmbiguous = errors.New("volume reference is ambiguous")
	// ErrInUse reports a volume referenced by a jail.
	ErrInUse = errors.New("volume is in use")
	// ErrPermission reports an unauthorised or cross-owner volume operation.
	ErrPermission = errors.New("volume operation is not permitted")
	// ErrUnavailable reports an unavailable helper or unsupported volume operation.
	ErrUnavailable = errors.New("volume operation is unavailable")
)

var (
	volumeKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	volumeIDPattern  = regexp.MustCompile(`^[0-9a-f]{10}$`)
	compressionModes = map[string]bool{
		"on": true, "off": true, "lz4": true, "zstd": true, "gzip": true, "zle": true,
	}
	volumeIDRandRead = rand.Read
)

// CreateOptions describes one named volume creation.
type CreateOptions struct {
	Name    string
	Driver  string
	Labels  map[string]string
	Options map[string]string
}

// Service creates, lists and removes named volumes backed by ZFS datasets.
type Service struct {
	store       state.Store
	datasets    zfs.Manager
	datasetRoot string
	now         func() time.Time
	newID       func() (string, error)
}

// New returns a volume service rooted below datasetRoot.
func New(store state.Store, datasets zfs.Manager, datasetRoot string) *Service {
	return &Service{
		store:       store,
		datasets:    datasets,
		datasetRoot: datasetRoot,
		now:         time.Now,
		newID:       newVolumeID,
	}
}

func newVolumeID() (string, error) {
	buffer := make([]byte, 5)
	if _, err := volumeIDRandRead(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

// ValidateCreateOptions validates a volume creation request before mutation.
func ValidateCreateOptions(options CreateOptions) error {
	if options.Name != "" && !jail.ValidName(options.Name) {
		return fmt.Errorf("%w: volume name %q is not valid", ErrInvalidOptions, options.Name)
	}
	if _, err := normalizeDriver(options.Driver); err != nil {
		return err
	}
	if err := validateLabels(options.Labels); err != nil {
		return err
	}
	_, err := normalizeOptions(options.Options)
	return err
}

// Create initializes a named volume dataset and persists its record.
func (s *Service) Create(ctx context.Context, options CreateOptions) (jail.Volume, error) {
	if err := ValidateCreateOptions(options); err != nil {
		return jail.Volume{}, err
	}
	root, err := normalizeDatasetRoot(s.datasetRoot)
	if err != nil {
		return jail.Volume{}, err
	}
	driver, _ := normalizeDriver(options.Driver)
	normalizedOptions, _ := normalizeOptions(options.Options)
	id, err := s.newID()
	if err != nil {
		return jail.Volume{}, fmt.Errorf("generating a volume id: %w", err)
	}
	if !volumeIDPattern.MatchString(id) {
		return jail.Volume{}, fmt.Errorf("%w: generated volume id %q", ErrInvalidOptions, id)
	}
	name := options.Name
	if name == "" {
		name = "volume-" + id
	}

	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	volumes, err := s.store.LoadVolumes(ctx)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("loading volumes: %w", err)
	}
	for _, record := range volumes.Volumes {
		if record.ID == id {
			return jail.Volume{}, fmt.Errorf("%w: id %s", ErrAlreadyExists, id)
		}
		if record.Name == name {
			return jail.Volume{}, fmt.Errorf("%w: %s", ErrAlreadyExists, name)
		}
	}

	encoded, err := encode.Encode(name)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("%w: encoding volume name %q: %v", ErrInvalidOptions, name, err)
	}
	dataset := root + "/volumes/" + encoded
	mountpoint := "/" + dataset
	record := jail.Volume{
		ID:         id,
		Name:       name,
		Driver:     driver,
		Dataset:    dataset,
		Mountpoint: mountpoint,
		Options:    copyMap(normalizedOptions),
		Labels:     copyMap(options.Labels),
		Scope:      "local",
		CreatedAt:  s.now().UTC(),
	}

	created, err := s.datasets.EnsureDataset(ctx, dataset)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("creating volume dataset %s: %w", dataset, err)
	}
	if !created {
		return jail.Volume{}, fmt.Errorf("%w: dataset %s", ErrStorageExists, dataset)
	}
	cleanup := func() error {
		err := s.datasets.Destroy(ctx, dataset, true)
		if errors.Is(err, zfs.ErrNotFound) {
			return nil
		}
		return err
	}
	rollback := func(cause error) error {
		if err := cleanup(); err != nil {
			return errors.Join(cause, fmt.Errorf("removing partial volume dataset %s: %w", dataset, err))
		}
		return cause
	}

	if err := s.datasets.SetProperty(ctx, dataset, "mountpoint", mountpoint); err != nil {
		return jail.Volume{}, rollback(fmt.Errorf("configuring volume dataset %s: %w", dataset, err))
	}
	keys := make([]string, 0, len(normalizedOptions))
	for key := range normalizedOptions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := s.datasets.SetProperty(ctx, dataset, key, normalizedOptions[key]); err != nil {
			return jail.Volume{}, rollback(
				fmt.Errorf("applying volume option %s=%s: %w", key, normalizedOptions[key], err))
		}
	}

	volumes.Volumes = append(volumes.Volumes, record)
	if err := s.store.SaveVolumes(ctx, volumes); err != nil {
		return jail.Volume{}, rollback(fmt.Errorf("saving volume %s: %w", name, err))
	}
	if err := s.store.AppendEvent(ctx, state.Event{
		Action:  "volume.create",
		Subject: id,
		Outcome: state.OutcomeSuccess,
		Detail:  state.SafeDetail(map[string]any{"name": name, "driver": driver}),
	}); err != nil {
		return jail.Volume{}, fmt.Errorf("recording volume %s: %w", name, err)
	}
	return record, nil
}

func normalizeDriver(driver string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "", "local":
		return "local", nil
	case "zfs":
		return "zfs", nil
	default:
		return "", fmt.Errorf("%w: unsupported volume driver %q", ErrInvalidOptions, driver)
	}
}

func normalizeOptions(options map[string]string) (map[string]string, error) {
	normalized := make(map[string]string, len(options))
	for key, value := range options {
		if key != "compression" {
			return nil, fmt.Errorf("%w: unsupported volume option %q", ErrInvalidOptions, key)
		}
		if hasControl(value) {
			return nil, fmt.Errorf("%w: volume option %q contains control characters", ErrInvalidOptions, key)
		}
		mode := strings.ToLower(strings.TrimSpace(value))
		if !compressionModes[mode] {
			return nil, fmt.Errorf("%w: unsupported compression mode %q", ErrInvalidOptions, value)
		}
		normalized[key] = mode
	}
	return normalized, nil
}

func validateLabels(labels map[string]string) error {
	for key, value := range labels {
		if key == "" || !volumeKeyPattern.MatchString(key) {
			return fmt.Errorf("%w: invalid volume label key %q", ErrInvalidOptions, key)
		}
		if hasControl(value) {
			return fmt.Errorf("%w: volume label %q contains control characters", ErrInvalidOptions, key)
		}
	}
	return nil
}

func normalizeDatasetRoot(root string) (string, error) {
	clean := strings.TrimRight(root, "/")
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "/") ||
		path.Clean(clean) != clean || hasControl(clean) {
		return "", fmt.Errorf("%w: invalid dataset root %q", ErrInvalidOptions, root)
	}
	return clean, nil
}

func hasControl(value string) bool {
	return strings.IndexFunc(value, unicode.IsControl) >= 0
}

func copyMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}

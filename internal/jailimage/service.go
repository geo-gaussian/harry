// Package jailimage implements commit and diff operations from jail datasets
// to Phase 2 image layers.
package jailimage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// Error classes reported by jail image operations.
var (
	ErrInvalidOptions    = errors.New("invalid jail image options")
	ErrJailNotFound      = errors.New("jail not found")
	ErrSourceUnavailable = errors.New("jail source unavailable")
	ErrLayerConflict     = errors.New("image layer already exists")
)

// Diff kinds reported by Diff.
const (
	DiffAdded   = "added"
	DiffChanged = "changed"
	DiffDeleted = "deleted"
)

// DiffEntry is one path difference between a jail and its image snapshot.
type DiffEntry struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// CommitOptions controls one jail-to-image commit.
type CommitOptions struct {
	Jail        string
	Tag         string
	Author      string
	Message     string
	Changes     []string
	Pause       bool
	DatasetRoot string
}

// ImportOptions controls one safe local archive import.
type ImportOptions struct {
	Source      string
	Tag         string
	Message     string
	Changes     []string
	DatasetRoot string
	Stdin       io.Reader
}

// Service commits, diffs, exports and imports jail images.
type Service interface {
	Commit(ctx context.Context, options CommitOptions) (jail.Image, error)
	Diff(ctx context.Context, jailID string) ([]DiffEntry, error)
	Export(ctx context.Context, jailID string, w io.Writer) error
	Import(ctx context.Context, options ImportOptions) (jail.Image, error)
}

// DatasetManager is the ZFS subset needed by jailimage operations.
type DatasetManager interface {
	zfs.Manager
	DiffEntries(ctx context.Context, snapshot, dataset string) ([]zfs.DiffEntry, error)
	DestroySnapshot(ctx context.Context, dataset, snapshot string) error
	SendReceive(ctx context.Context, snapshot, target string) error
}

// Operations implements Service over state, ZFS and jail seams.
type Operations struct {
	store       state.Store
	datasets    DatasetManager
	jails       jail.Manager
	now         func() time.Time
	readFile    func(string) ([]byte, error)
	readDir     func(string) ([]os.DirEntry, error)
	lstat       func(string) (os.FileInfo, error)
	readLink    func(string) (string, error)
	open        func(string) (io.ReadCloser, error)
	createTemp  func(string, string) (importTempFile, error)
	removeFile  func(string) error
	archives    build.ArchiveHandler
	layerLookup LayerLookup
}

// LayerLookup resolves an existing immutable layer for helper-backed storage.
type LayerLookup func(context.Context, string, string, string) (jail.Layer, bool, error)

// MaxImportArchiveBytes is the largest compressed import archive accepted.
const MaxImportArchiveBytes = 1 << 30

// New returns a jail image service.
func New(store state.Store, datasets DatasetManager, jails jail.Manager) *Operations {
	return &Operations{
		store: store, datasets: datasets, jails: jails,
		now: time.Now, readFile: os.ReadFile, readDir: os.ReadDir,
		lstat: os.Lstat, readLink: os.Readlink,
		open:       func(name string) (io.ReadCloser, error) { return os.Open(name) },
		createTemp: createImportTemp,
		removeFile: os.Remove,
		archives:   build.NewArchiveHandler(),
	}
}

func createImportTemp(dir, pattern string) (importTempFile, error) {
	return os.CreateTemp(dir, pattern)
}

// NewService is an alias for New.
func NewService(store state.Store, datasets DatasetManager, jails jail.Manager) *Operations {
	return New(store, datasets, jails)
}

func usableMountpoint(value string) bool {
	return value != "" && value != "none" && value != "legacy" && filepath.IsAbs(value)
}

func resolveJailRecord(records []jail.Jail, ref string) (jail.Jail, error) {
	if strings.TrimSpace(ref) == "" {
		return jail.Jail{}, fmt.Errorf("%w: jail reference is empty", ErrInvalidOptions)
	}
	matches := make([]jail.Jail, 0, 1)
	for _, record := range records {
		if record.ID == ref || record.Name == ref {
			matches = append(matches, record)
		}
	}
	switch len(matches) {
	case 0:
		return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, ref)
	case 1:
		return matches[0], nil
	default:
		return jail.Jail{}, fmt.Errorf("%w: jail reference %q is ambiguous", ErrInvalidOptions, ref)
	}
}

func (o *Operations) loadJail(ctx context.Context, ref string) (jail.Jail, error) {
	file, err := o.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("loading jails: %w", err)
	}
	return resolveJailRecord(file.Jails, ref)
}

func (o *Operations) resolveBase(ctx context.Context, record jail.Jail) (jail.Image, error) {
	ref := record.Image.Identity
	if ref == "" && record.Image.Repository != "" && record.Image.Tag != "" {
		ref = record.Image.Repository + ":" + record.Image.Tag
		if record.Image.Digest != "" {
			ref += "@" + record.Image.Digest
		}
	}
	if ref == "" {
		return jail.Image{}, fmt.Errorf("%w: jail %s has no image reference", ErrSourceUnavailable, record.Name)
	}
	images, err := o.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading images: %w", err)
	}
	base, err := image.Lookup(images.Images, ref)
	if err != nil {
		return jail.Image{}, fmt.Errorf("%w: base image %s: %v", ErrSourceUnavailable, ref, err)
	}
	if base.Dataset == "" || base.Snapshot == "" {
		return jail.Image{}, fmt.Errorf("%w: base image %s has no dataset or snapshot", ErrSourceUnavailable, base.Identity)
	}
	if base.Digest == "" {
		return jail.Image{}, fmt.Errorf("%w: base image %s has no digest", ErrSourceUnavailable, base.Identity)
	}
	if record.Dataset == "" {
		return jail.Image{}, fmt.Errorf("%w: jail %s has no dataset", ErrSourceUnavailable, record.Name)
	}
	exists, err := o.datasets.SnapshotExists(ctx, base.Dataset, base.Snapshot)
	if err != nil {
		return jail.Image{}, fmt.Errorf("checking base snapshot %s@%s: %w", base.Dataset, base.Snapshot, err)
	}
	if !exists {
		return jail.Image{}, fmt.Errorf("%w: parent snapshot %s@%s is unavailable",
			ErrSourceUnavailable, base.Dataset, base.Snapshot)
	}
	exists, err = o.datasets.Exists(ctx, record.Dataset)
	if err != nil {
		return jail.Image{}, fmt.Errorf("checking jail dataset %s: %w", record.Dataset, err)
	}
	if !exists {
		return jail.Image{}, fmt.Errorf("%w: jail dataset %s is unavailable", ErrSourceUnavailable, record.Dataset)
	}
	return base, nil
}

func (o *Operations) jailRoot(ctx context.Context, record jail.Jail) (string, error) {
	mounted, err := o.datasets.GetProperty(ctx, record.Dataset, "mounted")
	if err != nil {
		return "", fmt.Errorf("checking mount of %s: %w", record.Dataset, err)
	}
	if mounted != "yes" {
		return "", fmt.Errorf("%w: jail dataset %s is not mounted", ErrSourceUnavailable, record.Dataset)
	}
	root, err := o.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return "", fmt.Errorf("reading mountpoint of %s: %w", record.Dataset, err)
	}
	if !usableMountpoint(root) {
		return "", fmt.Errorf("%w: jail dataset %s has unusable mountpoint %q", ErrSourceUnavailable, record.Dataset, root)
	}
	return filepath.Clean(root), nil
}

func relativeJailPath(mountpoint, raw string) (string, error) {
	prefix := strings.TrimRight(filepath.ToSlash(mountpoint), "/")
	value := filepath.ToSlash(raw)
	switch {
	case prefix != "" && value == prefix:
		return "", nil
	case prefix != "" && strings.HasPrefix(value, prefix+"/"):
		value = strings.TrimPrefix(value, prefix+"/")
	default:
		if strings.HasPrefix(value, "/") && !strings.HasPrefix(value, prefix+"/") && prefix != "" {
			return "", fmt.Errorf("%w: changed path %q is outside jail mountpoint %q",
				ErrSourceUnavailable, raw, mountpoint)
		}
		value = strings.TrimLeft(value, "/")
	}
	cleaned := path.Clean(value)
	if cleaned == "." || cleaned == "" {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%w: changed path %q escapes the jail root", ErrSourceUnavailable, raw)
	}
	return "/" + cleaned, nil
}

func excludedJailPath(value string, mounts []jail.Mount) bool {
	for _, root := range []string{"/dev", "/proc"} {
		if value == root || strings.HasPrefix(value, root+"/") {
			return true
		}
	}
	for _, mount := range mounts {
		destination := path.Clean(mount.Destination)
		if destination == "." || destination == "/" {
			continue
		}
		if value == destination || strings.HasPrefix(value, destination+"/") {
			return true
		}
	}
	return false
}

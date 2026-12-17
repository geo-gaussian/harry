// Package build implements Phase 2 build context, archive, modifier, cache and
// image pipeline behaviour. Host execution stays behind injectable seams.
package build

import (
	"context"
	"io"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

// ContextEntryType describes one selected build-context entry.
type ContextEntryType string

const (
	EntryFile    ContextEntryType = "file"
	EntryDir     ContextEntryType = "dir"
	EntrySymlink ContextEntryType = "symlink"
)

// ContextEntry is one validated path selected from the build context.
type ContextEntry struct {
	Path       string
	Type       ContextEntryType
	Mode       uint32
	Size       int64
	Digest     string
	LinkTarget string
}

// ContextReader resolves and opens selected build-context paths.
type ContextReader interface {
	Resolve(sources, excludes []string) ([]ContextEntry, error)
	Open(entry ContextEntry) (io.ReadCloser, error)
}

// ArchiveKind is the content-detected kind of a local ADD source.
type ArchiveKind string

const (
	ArchiveNone  ArchiveKind = ""
	ArchiveTar   ArchiveKind = "tar"
	ArchiveGzip  ArchiveKind = "gzip"
	ArchiveBzip2 ArchiveKind = "bzip2"
	ArchiveXZ    ArchiveKind = "xz"
	ArchiveZstd  ArchiveKind = "zstd"
)

// ArchiveBounds bounds local archive inspection and extraction.
type ArchiveBounds struct {
	MaxArchiveBytes      int64
	MaxDecompressedBytes int64
	MaxFiles             int
	MaxDepth             int
}

// Ownership is a resolved numeric owner override.
type Ownership struct {
	UID int
	GID int
}

// ExtractOptions controls archive validation and extraction semantics.
type ExtractOptions struct {
	Mode      jailfile.Mode
	Profile   jailfile.Profile
	Ownership *Ownership
	Chmod     string
	Bounds    ArchiveBounds
	Warnings  *[]string
	ops       *fileOps
}

// ArchiveHandler detects, validates and extracts supported local archives.
type ArchiveHandler interface {
	Detect(reader io.Reader) (ArchiveKind, error)
	Validate(archive io.Reader, options ExtractOptions) error
	Extract(ctx context.Context, archive io.Reader, destination string, options ExtractOptions) error
}

// ApplyOptions controls COPY and ADD application into an image root.
type ApplyOptions struct {
	Mode            jailfile.Mode
	Profile         jailfile.Profile
	DestinationRoot string
	Passwd          []byte
	Group           []byte
	Bounds          ArchiveBounds
	Handler         ArchiveHandler
	Warnings        *[]string
	ops             *fileOps
}

// ApplyResult reports the canonical content digest and warnings of a step.
type ApplyResult struct {
	Digest   string
	Warnings []string
}

// ReconcileService cleans stale state and host build resources before a build.
type ReconcileService interface {
	Reconcile(ctx context.Context) ([]jail.Jail, error)
}

// BuildJail runs one ephemeral RUN step through the jail adapter seam.
type BuildJail interface {
	Run(ctx context.Context, spec BuildJailSpec) (BuildJailResult, error)
	Remove(ctx context.Context, name string) error
}

// BuildJailSpec is one ephemeral build-jail command request.
type BuildJailSpec struct {
	ID             string
	Name           string
	Path           string
	DevfsRuleset   string
	ConfigPath     string
	Address        string
	Command        []string
	Env            map[string]string
	WorkDir        string
	UserID         *int
	GroupID        *int
	ResolverConfig []byte
}

// BuildJailResult is the bounded outcome of one build-jail command.
type BuildJailResult struct {
	ExitCode int
	Stdout   []byte
	Stderr   []byte
}

// LayerPublisher wraps ZFS layer dataset and snapshot publication.
type LayerPublisher interface {
	CreateWorkingClone(ctx context.Context, parentSnapshot, workDataset string) error
	Snapshot(ctx context.Context, dataset, snapshot string) error
	Publish(ctx context.Context, workDataset, layerDataset, layerIdentity, parent, mode string) error
	DestroyWorking(ctx context.Context, workDataset string) error
}

// AddressLeaser reserves and releases one ephemeral build loopback address.
type AddressLeaser interface {
	Acquire(ctx context.Context, buildID string) (string, error)
	Release(ctx context.Context, buildID, address string) error
}

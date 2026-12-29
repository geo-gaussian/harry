package image

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const (
	// DefaultDownloadTimeout bounds one manifest or archive request.
	DefaultDownloadTimeout = 30 * time.Minute
	// SnapshotName is the read-only snapshot that run clones.
	SnapshotName = "base"
	// imageSubdirectory holds image datasets below the configured root.
	imageSubdirectory = "images"
	archiveName       = "base.txz"
)

// Error classes reported by pull.
var (
	// ErrUnsupportedRepository reports a repository other than freebsd.
	ErrUnsupportedRepository = errors.New("unsupported image repository")
	// ErrImageInUse reports a different digest for a tag a jail references.
	ErrImageInUse = errors.New("image is referenced by a jail")
	// ErrImageDigestConflict reports a different digest for an existing tag.
	ErrImageDigestConflict = errors.New("image tag already has a different digest")
	// ErrImageDatasetExists reports a dataset that survived creation checks.
	ErrImageDatasetExists = errors.New("image dataset already exists")
	// ErrDatasetNotMounted reports an image dataset without a mountpoint.
	ErrDatasetNotMounted = errors.New("image dataset is not mounted")
)

// PullOptions is everything one pull needs from configuration.
type PullOptions struct {
	Mirror       string
	DatasetRoot  string
	DataDir      string
	Architecture string
	Progress     io.Writer
}

// archiveDownloader is the subset of Downloader pull needs.
type archiveDownloader interface {
	Download(ctx context.Context, url, dest string) error
}

// archiveExtractor is the subset of Extractor pull needs.
type archiveExtractor interface {
	Extract(ctx context.Context, archive, dest string) error
}

// tempFile is the subset of *os.File pull needs for its archive.
type tempFile interface {
	Name() string
	Close() error
}

// Puller resolves, verifies, extracts and registers a base image.
type Puller struct {
	datasets       zfs.Manager
	store          state.Store
	httpClient     *http.Client
	extractor      archiveExtractor
	newDownloader  func(*http.Client, io.Writer) archiveDownloader
	encodeIdentity func(string) (string, error)
	createTemp     func(string, string) (tempFile, error)
	stat           func(string) (os.FileInfo, error)
	now            func() time.Time
	materializer   Materializer
}

// NewPuller returns a pull service. A nil client uses the bounded default;
// a nil extractor uses the real xz and tar extractor.
func NewPuller(datasets zfs.Manager, store state.Store, client *http.Client, extractor archiveExtractor) *Puller {
	if client == nil {
		client = &http.Client{Timeout: DefaultDownloadTimeout}
	}
	if extractor == nil {
		extractor = NewExtractor(runner.New())
	}
	return &Puller{
		datasets:   datasets,
		store:      store,
		httpClient: client,
		extractor:  extractor,
		newDownloader: func(client *http.Client, progress io.Writer) archiveDownloader {
			return NewDownloader(client, progress)
		},
		encodeIdentity: encode.Encode,
		createTemp: func(dir, pattern string) (tempFile, error) {
			return os.CreateTemp(dir, pattern)
		},
		stat: os.Stat,
		now:  time.Now,
	}
}

// Pull resolves ref against the mirror, downloads and verifies base.txz,
// extracts it into a dedicated dataset, creates the @base snapshot and
// registers the image. A repeat with the same digest returns the existing
// record without touching the dataset.
func (p *Puller) Pull(ctx context.Context, ref string, options PullOptions) (jail.Image, error) {
	parsed, release, architecture, archiveURL, manifestURL, err := resolvePull(ref, options)
	if err != nil {
		return jail.Image{}, err
	}

	checksum, err := FetchChecksum(ctx, p.httpClient, manifestURL, archiveName)
	if err != nil {
		return jail.Image{}, err
	}
	identity := parsed.Repository + ":" + parsed.Tag + "@" + checksum

	existing, found, err := p.lookup(ctx, identity, parsed.Repository, parsed.Tag)
	if err != nil {
		return jail.Image{}, err
	}
	if found {
		return existing, nil
	}

	encoded, err := p.encodeIdentity(identity)
	if err != nil {
		return jail.Image{}, err
	}
	dataset := strings.TrimRight(options.DatasetRoot, "/") + "/" + imageSubdirectory + "/" + encoded

	return p.pullDataset(ctx, options, parsed, release, architecture, identity, checksum, archiveURL, dataset)
}

func resolvePull(ref string, options PullOptions) (jail.ImageRef, string, string, string, string, error) {
	parsed, err := Parse(ref)
	if err != nil {
		return jail.ImageRef{}, "", "", "", "", err
	}
	if parsed.Repository != "freebsd" {
		return jail.ImageRef{}, "", "", "", "", fmt.Errorf(
			"%w: %q; only freebsd is supported",
			ErrUnsupportedRepository,
			parsed.Repository,
		)
	}
	if parsed.Digest != "" {
		return jail.ImageRef{}, "", "", "", "", fmt.Errorf(
			"%w: pull resolves the digest from the mirror; use freebsd:%s",
			ErrInvalidIdentity,
			parsed.Tag,
		)
	}

	release, err := ReleaseName(ref)
	if err != nil {
		return jail.ImageRef{}, "", "", "", "", err
	}
	if parsed.Tag != SupportedRelease {
		return jail.ImageRef{}, "", "", "", "", fmt.Errorf(
			"%w: %q; supported release is %s",
			ErrUnsupportedRelease,
			parsed.Tag,
			SupportedRelease,
		)
	}

	architecture := options.Architecture
	if architecture == "" {
		architecture = runtime.GOARCH
	}
	archiveURL, err := ArchiveURL(options.Mirror, parsed.Tag, architecture)
	if err != nil {
		return jail.ImageRef{}, "", "", "", "", err
	}
	// The MANIFEST sits beside base.txz in the same release directory.
	manifestURL := strings.TrimSuffix(archiveURL, archiveName) + "MANIFEST"
	if strings.TrimSpace(options.DatasetRoot) == "" {
		return jail.ImageRef{}, "", "", "", "", fmt.Errorf("pull: dataset root is empty")
	}
	return parsed, release, architecture, archiveURL, manifestURL, nil
}

func (p *Puller) pullDataset(
	ctx context.Context,
	options PullOptions,
	parsed jail.ImageRef,
	release, architecture, identity, checksum, archiveURL, dataset string,
) (image jail.Image, err error) {
	dataDir := options.DataDir
	if dataDir == "" {
		dataDir = os.TempDir()
	}
	temporary, err := p.createTemp(dataDir, "base-*.txz")
	if err != nil {
		return jail.Image{}, fmt.Errorf("pull: creating a temporary archive: %w", err)
	}
	temporaryPath := temporary.Name()
	if closeErr := temporary.Close(); closeErr != nil {
		_ = os.Remove(temporaryPath)
		return jail.Image{}, fmt.Errorf("pull: creating a temporary archive: %w", closeErr)
	}
	defer func() {
		_ = os.Remove(temporaryPath)
	}()

	progress := options.Progress
	if progress == nil {
		progress = io.Discard
	}
	if err := p.newDownloader(p.httpClient, progress).Download(ctx, archiveURL, temporaryPath); err != nil {
		return jail.Image{}, fmt.Errorf("pull: downloading %s: %w", archiveURL, err)
	}
	info, err := p.stat(temporaryPath)
	if err != nil {
		return jail.Image{}, fmt.Errorf("pull: stating %s: %w", temporaryPath, err)
	}
	if err := VerifyFile(temporaryPath, checksum); err != nil {
		return jail.Image{}, err
	}
	if p.materializer != nil {
		request := MaterializeRequest{
			DatasetRoot: options.DatasetRoot, Identity: identity, Repository: parsed.Repository,
			Tag: parsed.Tag, Digest: checksum, SourceURL: archiveURL,
			Architecture: architecture, Release: release,
		}
		record, err := p.materializer.Materialize(ctx, request, temporaryPath)
		if err != nil {
			return jail.Image{}, err
		}
		saved, _, err := p.save(ctx, record)
		if err != nil {
			if cleanupErr := p.materializer.Remove(ctx, record.Identity, []string{record.Dataset}); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("pull: removing partial dataset %s: %w", record.Dataset, cleanupErr))
			}
			return jail.Image{}, err
		}
		return saved, nil
	}
	return p.storeMaterialized(ctx, materializeInput{
		parsed: parsed, dataset: dataset, identity: identity, checksum: checksum,
		archiveURL: archiveURL, release: release, architecture: architecture,
		archivePath: temporaryPath, size: info.Size(),
	})
}

type materializeInput struct {
	parsed       jail.ImageRef
	dataset      string
	identity     string
	checksum     string
	archiveURL   string
	release      string
	architecture string
	archivePath  string
	size         int64
}

func (p *Puller) storeMaterialized(ctx context.Context, input materializeInput) (image jail.Image, err error) {
	dataset := input.dataset
	created := false
	defer func() {
		if err == nil || !created {
			return
		}
		if destroyErr := p.datasets.Destroy(ctx, dataset, true); destroyErr != nil &&
			!errors.Is(destroyErr, zfs.ErrNotFound) {
			err = errors.Join(err, fmt.Errorf("pull: removing partial dataset %s: %w", dataset, destroyErr))
		}
	}()

	exists, err := p.datasets.Exists(ctx, dataset)
	if err != nil {
		return jail.Image{}, fmt.Errorf("pull: checking dataset %s: %w", dataset, err)
	}
	if exists {
		if err := p.datasets.Destroy(ctx, dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			return jail.Image{}, fmt.Errorf("pull: removing interrupted dataset %s: %w", dataset, err)
		}
	}

	created, err = p.datasets.EnsureDataset(ctx, dataset)
	if err != nil {
		return jail.Image{}, fmt.Errorf("pull: creating dataset %s: %w", dataset, err)
	}
	if !created {
		return jail.Image{}, fmt.Errorf("%w: %s", ErrImageDatasetExists, dataset)
	}

	mounted, err := p.datasets.GetProperty(ctx, dataset, "mounted")
	if err != nil {
		return jail.Image{}, fmt.Errorf("pull: checking whether %s is mounted: %w", dataset, err)
	}
	if mounted != "yes" {
		return jail.Image{}, fmt.Errorf("%w: %s", ErrDatasetNotMounted, dataset)
	}
	mountpoint, err := p.datasets.GetProperty(ctx, dataset, "mountpoint")
	if err != nil {
		return jail.Image{}, fmt.Errorf("pull: reading the mountpoint of %s: %w", dataset, err)
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" || !filepath.IsAbs(mountpoint) {
		return jail.Image{}, fmt.Errorf("pull: dataset %s has an unusable mountpoint %q", dataset, mountpoint)
	}

	if err := p.extractor.Extract(ctx, input.archivePath, mountpoint); err != nil {
		return jail.Image{}, fmt.Errorf("pull: extracting %s into %s: %w", input.archivePath, mountpoint, err)
	}
	if err := p.datasets.SetProperty(ctx, dataset, "harry:identity", input.identity); err != nil {
		return jail.Image{}, fmt.Errorf("pull: recording the identity on %s: %w", dataset, err)
	}
	if err := p.datasets.SetProperty(ctx, dataset, "harry:encoding", strconv.Itoa(encode.Version)); err != nil {
		return jail.Image{}, fmt.Errorf("pull: recording the encoding version on %s: %w", dataset, err)
	}
	if err := p.datasets.Snapshot(ctx, dataset, SnapshotName); err != nil {
		return jail.Image{}, fmt.Errorf("pull: snapshotting %s@%s: %w", dataset, SnapshotName, err)
	}

	record := jail.Image{
		Identity:        input.identity,
		Kind:            jail.ImagePulled,
		Repository:      input.parsed.Repository,
		Tag:             input.parsed.Tag,
		Digest:          input.checksum,
		SourceURL:       input.archiveURL,
		Checksum:        input.checksum,
		SizeBytes:       input.size,
		Architecture:    input.architecture,
		Release:         input.release,
		Dataset:         dataset,
		Snapshot:        SnapshotName,
		EncodingVersion: encode.Version,
		CreatedAt:       p.now().UTC(),
	}
	saved, duplicate, err := p.save(ctx, record)
	if err != nil {
		return jail.Image{}, err
	}
	if duplicate {
		created = false
	}
	return saved, nil
}

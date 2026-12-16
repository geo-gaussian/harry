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

	"github.com/geo-gaussian/harry-potter/internal/encode"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

const (
	// DefaultDownloadTimeout bounds one manifest or archive request.
	DefaultDownloadTimeout = 30 * time.Minute
	// SnapshotName is the read-only snapshot that run clones.
	SnapshotName = "base"
	// imageSubdirectory holds image datasets below the configured root.
	imageSubdirectory = "potions"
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
		return jail.ImageRef{}, "", "", "", "", fmt.Errorf("%w: %q; only freebsd is supported", ErrUnsupportedRepository, parsed.Repository)
	}
	if parsed.Digest != "" {
		return jail.ImageRef{}, "", "", "", "", fmt.Errorf("%w: pull resolves the digest from the mirror; use freebsd:%s", ErrInvalidIdentity, parsed.Tag)
	}

	release, err := ReleaseName(ref)
	if err != nil {
		return jail.ImageRef{}, "", "", "", "", err
	}
	if parsed.Tag != SupportedRelease {
		return jail.ImageRef{}, "", "", "", "", fmt.Errorf("%w: %q; supported release is %s", ErrUnsupportedRelease, parsed.Tag, SupportedRelease)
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

func (p *Puller) pullDataset(ctx context.Context, options PullOptions, parsed jail.ImageRef, release, architecture, identity, checksum, archiveURL, dataset string) (image jail.Image, err error) {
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

	created := false
	defer func() {
		if err == nil || !created {
			return
		}
		if destroyErr := p.datasets.Destroy(ctx, dataset, true); destroyErr != nil && !errors.Is(destroyErr, zfs.ErrNotFound) {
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

	if err := p.extractor.Extract(ctx, temporaryPath, mountpoint); err != nil {
		return jail.Image{}, fmt.Errorf("pull: extracting %s into %s: %w", temporaryPath, mountpoint, err)
	}
	if err := p.datasets.SetProperty(ctx, dataset, "harry-potter:identity", identity); err != nil {
		return jail.Image{}, fmt.Errorf("pull: recording the identity on %s: %w", dataset, err)
	}
	if err := p.datasets.SetProperty(ctx, dataset, "harry-potter:encoding", strconv.Itoa(encode.Version)); err != nil {
		return jail.Image{}, fmt.Errorf("pull: recording the encoding version on %s: %w", dataset, err)
	}
	if err := p.datasets.Snapshot(ctx, dataset, SnapshotName); err != nil {
		return jail.Image{}, fmt.Errorf("pull: snapshotting %s@%s: %w", dataset, SnapshotName, err)
	}

	record := jail.Image{
		Identity:        identity,
		Kind:            jail.ImagePulled,
		Repository:      parsed.Repository,
		Tag:             parsed.Tag,
		Digest:          checksum,
		SourceURL:       archiveURL,
		Checksum:        checksum,
		SizeBytes:       info.Size(),
		Architecture:    architecture,
		Release:         release,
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

func (p *Puller) lookup(ctx context.Context, identity, repository, tag string) (jail.Image, bool, error) {
	unlock, err := p.store.Lock(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	images, err := p.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: loading images: %w", err)
	}
	for i := range images.Images {
		if images.Images[i].Identity == identity {
			return images.Images[i], true, nil
		}
	}
	if err := p.tagConflict(ctx, images.Images, repository, tag); err != nil {
		return jail.Image{}, false, err
	}
	return jail.Image{}, false, nil
}

func (p *Puller) save(ctx context.Context, record jail.Image) (jail.Image, bool, error) {
	unlock, err := p.store.Lock(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	images, err := p.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: loading images: %w", err)
	}
	for i := range images.Images {
		if images.Images[i].Identity == record.Identity {
			return images.Images[i], true, nil
		}
	}
	if err := p.tagConflict(ctx, images.Images, record.Repository, record.Tag); err != nil {
		return jail.Image{}, false, err
	}

	images.Images = append(images.Images, record)
	if err := p.store.SaveImages(ctx, images); err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: saving images: %w", err)
	}
	return record, false, nil
}

func (p *Puller) tagConflict(ctx context.Context, images []jail.Image, repository, tag string) error {
	for _, existing := range images {
		if existing.Repository != repository || existing.Tag != tag {
			continue
		}

		jails, err := p.store.LoadJails(ctx)
		if err != nil {
			return fmt.Errorf("pull: loading jails: %w", err)
		}
		for _, record := range jails.Jails {
			if record.Image.Identity == existing.Identity ||
				(record.Image.Repository == existing.Repository && record.Image.Tag == existing.Tag) {
				return fmt.Errorf("%w: %s is used by jail %s (%s); stop and remove it before pulling a different archive",
					ErrImageInUse, existing.Identity, record.Name, record.ID)
			}
		}
		return fmt.Errorf("%w: %s already points to %s; remove it before pulling a different archive",
			ErrImageDigestConflict, tag, existing.Digest)
	}
	return nil
}

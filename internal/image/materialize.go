package image

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// ErrInvalidMaterialize reports a malformed archive materialization request.
var ErrInvalidMaterialize = errors.New("invalid image materialize request")

var materializeSpoolFile = func(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o600)
}

// MaterializeRequest identifies one verified base archive to store.
type MaterializeRequest struct {
	DatasetRoot  string
	Identity     string
	Repository   string
	Tag          string
	Digest       string
	SourceURL    string
	Architecture string
	Release      string
}

// Materializer stores a verified archive through a remote helper boundary.
type Materializer interface {
	Materialize(ctx context.Context, request MaterializeRequest, archivePath string) (jail.Image, error)
	Remove(ctx context.Context, identity string, datasets []string) error
}

// NewPullerWithMaterializer returns a puller that materializes archives through
// materializer while keeping user state and download handling local.
func NewPullerWithMaterializer(store state.Store, materializer Materializer) *Puller {
	puller := NewPuller(nil, store, nil, nil)
	puller.materializer = materializer
	return puller
}

// MaterializeStream spools archive into tempDir, verifies it and stores it as
// a pulled image dataset.
func (p *Puller) MaterializeStream(
	ctx context.Context, request MaterializeRequest, archive io.Reader, tempDir string,
) (jail.Image, error) {
	if err := ctx.Err(); err != nil {
		return jail.Image{}, err
	}
	if archive == nil {
		return jail.Image{}, fmt.Errorf("%w: archive stream is nil", ErrInvalidMaterialize)
	}
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	temporary, err := p.createTemp(tempDir, "image-*.txz")
	if err != nil {
		return jail.Image{}, fmt.Errorf("materialize: creating a temporary archive: %w", err)
	}
	path := temporary.Name()
	if closeErr := temporary.Close(); closeErr != nil {
		_ = os.Remove(path)
		return jail.Image{}, fmt.Errorf("materialize: creating a temporary archive: %w", closeErr)
	}
	defer func() { _ = os.Remove(path) }()
	file, err := materializeSpoolFile(path)
	if err != nil {
		return jail.Image{}, fmt.Errorf("materialize: opening temporary archive: %w", err)
	}
	_, copyErr := io.Copy(file, archive)
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		failures := make([]error, 0, 2)
		if copyErr != nil {
			failures = append(failures, fmt.Errorf("materialize: reading archive stream: %w", copyErr))
		}
		if closeErr != nil {
			failures = append(failures, fmt.Errorf("materialize: closing temporary archive: %w", closeErr))
		}
		return jail.Image{}, errors.Join(failures...)
	}
	return p.MaterializeArchive(ctx, request, path)
}

// MaterializeArchive verifies archivePath and creates its confined image
// dataset, properties and base snapshot.
func (p *Puller) MaterializeArchive(
	ctx context.Context, request MaterializeRequest, archivePath string,
) (jail.Image, error) {
	if err := ctx.Err(); err != nil {
		return jail.Image{}, err
	}
	parsed, err := validateMaterializeRequest(request)
	if err != nil {
		return jail.Image{}, err
	}
	if err := VerifyFile(archivePath, request.Digest); err != nil {
		return jail.Image{}, err
	}
	info, err := p.stat(archivePath)
	if err != nil {
		return jail.Image{}, fmt.Errorf("materialize: stating %s: %w", archivePath, err)
	}
	encoded, err := p.encodeIdentity(request.Identity)
	if err != nil {
		return jail.Image{}, err
	}
	dataset := strings.TrimRight(request.DatasetRoot, "/") + "/" + imageSubdirectory + "/" + encoded
	return p.storeMaterialized(ctx, materializeInput{
		parsed: parsed, dataset: dataset, identity: request.Identity, checksum: request.Digest,
		archiveURL: request.SourceURL, release: request.Release, architecture: request.Architecture,
		archivePath: archivePath, size: info.Size(),
	})
}

func validateMaterializeRequest(request MaterializeRequest) (jail.ImageRef, error) {
	if strings.TrimSpace(request.DatasetRoot) == "" {
		return jail.ImageRef{}, fmt.Errorf("%w: dataset root is empty", ErrInvalidMaterialize)
	}
	parsed, err := ParseReference(request.Identity)
	if err != nil {
		return jail.ImageRef{}, fmt.Errorf("%w: %w", ErrInvalidMaterialize, err)
	}
	if parsed.Digest == "" || parsed.Identity != request.Identity ||
		parsed.Repository != request.Repository || parsed.Tag != request.Tag ||
		parsed.Digest != request.Digest {
		return jail.ImageRef{}, fmt.Errorf("%w: identity fields are inconsistent", ErrInvalidMaterialize)
	}
	if request.Repository != "freebsd" {
		return jail.ImageRef{}, fmt.Errorf(
			"%w: %q; only freebsd is supported", ErrUnsupportedRepository, request.Repository,
		)
	}
	if request.Tag != SupportedRelease {
		return jail.ImageRef{}, fmt.Errorf(
			"%w: %q; supported release is %s", ErrUnsupportedRelease, request.Tag, SupportedRelease,
		)
	}
	if _, ok := machineFor(request.Architecture); !ok {
		return jail.ImageRef{}, fmt.Errorf("%w: %q", ErrUnsupportedArchitecture, request.Architecture)
	}
	if !releasePathPattern.MatchString(request.Release) {
		return jail.ImageRef{}, fmt.Errorf(
			"%w: release %q is not a safe path component", ErrInvalidMaterialize, request.Release,
		)
	}
	parsedURL, err := url.Parse(request.SourceURL)
	if err != nil || parsedURL.Scheme != "https" || parsedURL.Host == "" {
		return jail.ImageRef{}, fmt.Errorf("%w: source URL must be HTTPS", ErrInvalidMaterialize)
	}
	return parsed, nil
}

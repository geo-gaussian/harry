package jailimage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// HelperCommitRequest carries resolved jail and base image records to a remote
// helper commit operation.
type HelperCommitRequest struct {
	Jail        jail.Jail
	Base        jail.Image
	Tag         string
	Author      string
	Message     string
	Changes     []string
	Pause       bool
	DatasetRoot string
}

// HelperDiffRequest carries resolved jail and base image records to a remote
// helper diff operation.
type HelperDiffRequest struct {
	Jail jail.Jail
	Base jail.Image
}

// HelperExportRequest carries a resolved jail record to a remote helper export
// operation.
type HelperExportRequest struct {
	Jail jail.Jail
}

// HelperImportRequest carries import metadata to a remote helper operation.
type HelperImportRequest struct {
	DatasetRoot string
	Tag         string
	Message     string
	Changes     []string
}

// HelperLayerResult reports the image and layer created by a remote helper.
type HelperLayerResult struct {
	Image       jail.Image
	Layer       jail.Layer
	LayerExists bool
}

// HelperRemote performs storage and archive operations through the helper.
type HelperRemote interface {
	ImageCommit(ctx context.Context, request HelperCommitRequest) (HelperLayerResult, error)
	ImageDiff(ctx context.Context, request HelperDiffRequest) ([]DiffEntry, error)
	ImageExport(ctx context.Context, request HelperExportRequest, w io.Writer) error
	ImageImport(ctx context.Context, request HelperImportRequest, archive io.Reader) (HelperLayerResult, error)
	ImageRemove(ctx context.Context, identity string, datasets []string) error
}

// HelperService implements Service by resolving user state locally and sending
// confined storage and archive work to the helper.
type HelperService struct {
	store   state.Store
	remote  HelperRemote
	persist *Operations
}

// NewHelperService validates and returns a helper-backed jail image service.
func NewHelperService(store state.Store, remote HelperRemote) (*HelperService, error) {
	if store == nil || remote == nil {
		return nil, errors.New("helper jail image service requires state and remote")
	}
	return &HelperService{store: store, remote: remote, persist: &Operations{store: store}}, nil
}

// Commit resolves the jail and base image, commits through the helper and
// records the resulting image and layer locally.
func (s *HelperService) Commit(ctx context.Context, options CommitOptions) (jail.Image, error) {
	if err := ctx.Err(); err != nil {
		return jail.Image{}, err
	}
	if strings.TrimSpace(options.Jail) == "" {
		return jail.Image{}, fmt.Errorf("%w: commit needs a jail", ErrInvalidOptions)
	}
	if strings.TrimSpace(options.DatasetRoot) == "" {
		return jail.Image{}, fmt.Errorf("%w: dataset root is required", ErrInvalidOptions)
	}
	record, base, err := s.resolveRecords(ctx, options.Jail)
	if err != nil {
		return jail.Image{}, err
	}
	result, err := s.remote.ImageCommit(ctx, HelperCommitRequest{
		Jail: record, Base: base, Tag: options.Tag, Author: options.Author,
		Message: options.Message, Changes: options.Changes, Pause: options.Pause,
		DatasetRoot: options.DatasetRoot,
	})
	if err != nil {
		return jail.Image{}, joinHelperFailure(
			s.persist.commitFailureEvent(context.WithoutCancel(ctx), record.ID, err), err,
		)
	}
	detail := map[string]any{"jail": record.ID, "parent": result.Image.BaseImage}
	if _, err := s.persist.registerImage(ctx, result.Image, result.Layer, result.LayerExists,
		"image.commit", result.Image.Identity, detail); err != nil {
		failures := []error{err}
		if !result.LayerExists && result.Layer.Dataset != "" {
			if removeErr := s.remote.ImageRemove(context.WithoutCancel(ctx), result.Image.Identity,
				[]string{result.Layer.Dataset}); removeErr != nil {
				failures = append(failures, fmt.Errorf(
					"destroying commit layer %s: %w", result.Layer.Dataset, removeErr,
				))
			}
		}
		if eventErr := s.persist.commitFailureEvent(context.WithoutCancel(ctx), record.ID, err); eventErr != nil {
			failures = append(failures, eventErr)
		}
		return jail.Image{}, errors.Join(failures...)
	}
	return result.Image, nil
}

func joinHelperFailure(eventErr, cause error) error {
	if eventErr == nil {
		return cause
	}
	return errors.Join(cause, eventErr)
}

// Diff resolves the jail and base image and performs the diff in the helper.
func (s *HelperService) Diff(ctx context.Context, jailID string) ([]DiffEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	record, base, err := s.resolveRecords(ctx, jailID)
	if err != nil {
		return nil, err
	}
	return s.remote.ImageDiff(ctx, HelperDiffRequest{Jail: record, Base: base})
}

// Export resolves the jail and streams its archive from the helper.
func (s *HelperService) Export(ctx context.Context, jailID string, w io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w == nil {
		return fmt.Errorf("%w: export writer is nil", ErrInvalidOptions)
	}
	file, err := s.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails: %w", err)
	}
	record, err := ResolveJail(file.Jails, jailID)
	if err != nil {
		return err
	}
	detail := map[string]any{"jail": record.ID}
	if err := s.remote.ImageExport(ctx, HelperExportRequest{Jail: record}, w); err != nil {
		eventErr := s.persist.transferFailureEvent(
			context.WithoutCancel(ctx), "image.export", record.ID, detail,
		)
		return joinHelperFailure(eventErr, err)
	}
	return s.persist.transferEvent(ctx, "image.export", record.ID, state.OutcomeSuccess, detail)
}

func (s *HelperService) resolveRecords(ctx context.Context, ref string) (jail.Jail, jail.Image, error) {
	file, err := s.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, jail.Image{}, fmt.Errorf("loading jails: %w", err)
	}
	record, err := ResolveJail(file.Jails, ref)
	if err != nil {
		return jail.Jail{}, jail.Image{}, err
	}
	base, err := s.resolveBaseRecord(ctx, record)
	if err != nil {
		return jail.Jail{}, jail.Image{}, err
	}
	return record, base, nil
}

func (s *HelperService) resolveBaseRecord(ctx context.Context, record jail.Jail) (jail.Image, error) {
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
	images, err := s.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading images: %w", err)
	}
	base, err := image.Lookup(images.Images, ref)
	if err != nil {
		return jail.Image{}, fmt.Errorf("%w: base image %s: %v", ErrSourceUnavailable, ref, err)
	}
	if base.Dataset == "" || base.Snapshot == "" {
		return jail.Image{}, fmt.Errorf(
			"%w: base image %s has no dataset or snapshot", ErrSourceUnavailable, base.Identity,
		)
	}
	if base.Digest == "" {
		return jail.Image{}, fmt.Errorf("%w: base image %s has no digest", ErrSourceUnavailable, base.Identity)
	}
	if record.Dataset == "" {
		return jail.Image{}, fmt.Errorf("%w: jail %s has no dataset", ErrSourceUnavailable, record.Name)
	}
	return base, nil
}

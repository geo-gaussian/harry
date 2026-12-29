package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	imagepkg "github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const imageArchiveStream uint32 = 1

type imageExtractor interface {
	Extract(ctx context.Context, archive, dest string) error
}

var (
	createImageSpool = os.CreateTemp
	closeImageSpool  = func(file *os.File) error { return file.Close() }
)

type imageOperations struct {
	datasets    jailimage.DatasetManager
	jails       jail.Manager
	extractor   imageExtractor
	importLimit int64
}

type imageRequestStore struct {
	state.Store
	jails  state.JailsFile
	images state.ImagesFile
}

func newImageRequestStore() *imageRequestStore {
	return &imageRequestStore{
		jails:  state.JailsFile{SchemaVersion: state.JailsSchemaVersion},
		images: state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion},
	}
}

func (s *imageRequestStore) Lock(context.Context) (state.Unlock, error) {
	return func() error { return nil }, nil
}

func (s *imageRequestStore) LoadJails(context.Context) (state.JailsFile, error) {
	return s.jails, nil
}

func (s *imageRequestStore) LoadImages(context.Context) (state.ImagesFile, error) {
	return s.images, nil
}

func (s *imageRequestStore) SaveImages(_ context.Context, file state.ImagesFile) error {
	s.images = file
	return nil
}

func (s *imageRequestStore) AppendEvent(context.Context, state.Event) error { return nil }

func (o *imageOperations) operationStore() *imageRequestStore {
	return newImageRequestStore()
}

func (o *imageOperations) operations(store *imageRequestStore) *jailimage.Operations {
	return jailimage.New(store, o.datasets, o.jails).WithLayerLookup(o.lookupLayer)
}

func (o *imageOperations) lookupLayer(
	ctx context.Context, identity, dataset, snapshot string,
) (jail.Layer, bool, error) {
	exists, err := o.datasets.SnapshotExists(ctx, dataset, snapshot)
	if err != nil {
		return jail.Layer{}, false, fmt.Errorf("checking layer snapshot %s: %w", identity, err)
	}
	if !exists {
		return jail.Layer{}, false, nil
	}
	return jail.Layer{Identity: identity, Dataset: dataset, Snapshot: snapshot}, true, nil
}

func (o *imageOperations) Materialize(
	ctx context.Context, params helper.ImageMaterializeParams, archive io.Reader, tempDir string,
) (jail.Image, error) {
	puller := imagepkg.NewPuller(o.datasets, o.operationStore(), nil, o.extractor)
	return puller.MaterializeStream(ctx, imagepkg.MaterializeRequest{
		DatasetRoot: params.DatasetRoot, Identity: params.Identity,
		Repository: params.Repository, Tag: params.Tag, Digest: params.Digest,
		SourceURL: params.SourceURL, Architecture: params.Architecture, Release: params.Release,
	}, archive, tempDir)
}

func (o *imageOperations) Remove(ctx context.Context, params helper.ImageRemoveParams) error {
	for _, dataset := range params.Datasets {
		if err := o.datasets.Destroy(ctx, dataset, true); err != nil &&
			!errors.Is(err, zfs.ErrNotFound) {
			return fmt.Errorf("destroying %s: %w", dataset, err)
		}
	}
	return nil
}

func (o *imageOperations) Commit(
	ctx context.Context, params helper.ImageCommitParams,
) (helper.ImageLayerResult, error) {
	store := o.operationStore()
	store.jails.Jails = []jail.Jail{params.Jail}
	store.images.Images = []jail.Image{params.Base}
	reference := params.Jail.ID
	if reference == "" {
		reference = params.Jail.Name
	}
	record, err := o.operations(store).Commit(ctx, jailimage.CommitOptions{
		Jail: reference, Tag: params.Tag, Author: params.Author,
		Message: params.Message, Changes: params.Changes, Pause: params.Pause,
		DatasetRoot: params.DatasetRoot,
	})
	if err != nil {
		return helper.ImageLayerResult{}, err
	}
	result := helper.ImageLayerResult{Image: record, LayerExists: true}
	for _, layer := range store.images.Layers {
		if layer.Identity == record.Digest {
			result.Layer = layer
			result.LayerExists = false
			break
		}
	}
	return result, nil
}

func (o *imageOperations) Diff(
	ctx context.Context, params helper.ImageDiffParams,
) ([]jailimage.DiffEntry, error) {
	store := o.operationStore()
	store.jails.Jails = []jail.Jail{params.Jail}
	store.images.Images = []jail.Image{params.Base}
	reference := params.Jail.ID
	if reference == "" {
		reference = params.Jail.Name
	}
	return o.operations(store).Diff(ctx, reference)
}

func (o *imageOperations) Export(
	ctx context.Context, params helper.ImageExportParams, w io.Writer,
) error {
	store := o.operationStore()
	store.jails.Jails = []jail.Jail{params.Jail}
	reference := params.Jail.ID
	if reference == "" {
		reference = params.Jail.Name
	}
	return o.operations(store).Export(ctx, reference, w)
}

func (o *imageOperations) Import(
	ctx context.Context, params helper.ImageImportParams, archive io.Reader, tempDir string,
) (helper.ImageLayerResult, error) {
	path, err := spoolImageArchive(ctx, tempDir, archive, o.importLimit)
	if err != nil {
		return helper.ImageLayerResult{}, err
	}
	defer func() { _ = os.Remove(path) }()
	store := o.operationStore()
	record, err := o.operations(store).Import(ctx, jailimage.ImportOptions{
		Source: path, Tag: params.Tag, Message: params.Message,
		Changes: params.Changes, DatasetRoot: params.DatasetRoot,
	})
	if err != nil {
		return helper.ImageLayerResult{}, err
	}
	result := helper.ImageLayerResult{Image: record, LayerExists: true}
	for _, layer := range store.images.Layers {
		if layer.Identity == record.Digest {
			result.Layer = layer
			result.LayerExists = false
			break
		}
	}
	return result, nil
}

func spoolImageArchive(
	ctx context.Context, tempDir string, archive io.Reader, limit int64,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if archive == nil {
		return "", fmt.Errorf("%w: archive stream is nil", jailimage.ErrInvalidOptions)
	}
	file, err := createImageSpool(tempDir, "harry-import-*.tar")
	if err != nil {
		return "", fmt.Errorf("creating temporary import archive: %w", err)
	}
	path := file.Name()
	published := false
	defer func() {
		if !published {
			_ = file.Close()
			_ = os.Remove(path)
		}
	}()
	written, copyErr := io.Copy(file, io.LimitReader(archive, limit+1))
	if copyErr != nil {
		return "", fmt.Errorf("reading import archive stream: %w", copyErr)
	}
	if written > limit {
		return "", fmt.Errorf(
			"%w: archive exceeds maximum compressed size %d bytes", jailimage.ErrInvalidOptions, limit,
		)
	}
	if err := closeImageSpool(file); err != nil {
		return "", fmt.Errorf("closing temporary import archive: %w", err)
	}
	published = true
	return path, nil
}

type streamArchiveWriter struct {
	ctx      context.Context
	streamer *Streamer
}

func (w *streamArchiveWriter) Write(data []byte) (int, error) {
	if err := w.streamer.Write(w.ctx, imageArchiveStream, protocol.ChannelData, data); err != nil {
		return 0, err
	}
	return len(data), nil
}

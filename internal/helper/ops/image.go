package ops

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	imagepkg "github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type imageBackend interface {
	Materialize(
		ctx context.Context, params helper.ImageMaterializeParams, archive io.Reader, tempDir string,
	) (jail.Image, error)
	Remove(ctx context.Context, params helper.ImageRemoveParams) error
	Commit(ctx context.Context, params helper.ImageCommitParams) (helper.ImageLayerResult, error)
	Diff(ctx context.Context, params helper.ImageDiffParams) ([]jailimage.DiffEntry, error)
	Export(ctx context.Context, params helper.ImageExportParams, w io.Writer) error
	Import(
		ctx context.Context, params helper.ImageImportParams, archive io.Reader, tempDir string,
	) (helper.ImageLayerResult, error)
}

// ImageHandler exposes closed typed image and jail-image operations.
type ImageHandler struct {
	backend imageBackend
}

// NewImageHandler returns production image operations rooted in the helper.
func NewImageHandler(commandRunner runner.CommandRunner) (*ImageHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("image handler requires a command runner")
	}
	return &ImageHandler{backend: &imageOperations{
		datasets: zfs.New(commandRunner), jails: jail.New(commandRunner),
		extractor:   imagepkg.NewExtractor(commandRunner),
		importLimit: jailimage.MaxImportArchiveBytes,
	}}, nil
}

// Register adds every closed image operation to registry.
func (h *ImageHandler) Register(registry *Registry) error {
	if h == nil || h.backend == nil {
		return errors.New("image handler is not configured")
	}
	handlers := map[string]Handler{
		"image.materialize": HandlerFunc(h.materialize),
		"image.remove":      HandlerFunc(h.remove),
		"image.commit":      HandlerFunc(h.commit),
		"image.diff":        HandlerFunc(h.diff),
		"image.export":      HandlerFunc(h.export),
		"image.import":      HandlerFunc(h.importArchive),
	}
	names := make([]string, 0, len(handlers))
	for name := range handlers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := registry.Register(name, handlers[name]); err != nil {
			return err
		}
	}
	return nil
}

func (h *ImageHandler) materialize(ctx context.Context, call *Call) (any, error) {
	var params helper.ImageMaterializeParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	stream := helper.RequestStreamFromContext(ctx)
	if stream == nil {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "request stream is unavailable"}
	}
	record, err := h.backend.Materialize(
		ctx, params, stream.Reader(imageArchiveStream, protocol.ChannelData),
		call.Framework.Policy().State.Dir,
	)
	if err != nil {
		return nil, imageOperationError(err)
	}
	return helper.ImageRecordResult{Image: record}, nil
}

func (h *ImageHandler) remove(ctx context.Context, call *Call) (any, error) {
	var params helper.ImageRemoveParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if strings.TrimSpace(params.Identity) == "" {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "image identity is required"}
	}
	if _, err := imagepkg.ParseReference(params.Identity); err != nil {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "image identity is invalid"}
	}
	if len(params.Datasets) == 0 {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "image datasets are required"}
	}
	for _, dataset := range params.Datasets {
		if err := validateManagedDataset(call, dataset); err != nil {
			return nil, err
		}
	}
	if err := h.backend.Remove(ctx, params); err != nil {
		return nil, imageOperationError(err)
	}
	return struct{}{}, nil
}

func (h *ImageHandler) commit(ctx context.Context, call *Call) (any, error) {
	var params helper.ImageCommitParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	for _, dataset := range []string{params.DatasetRoot, params.Jail.Dataset, params.Base.Dataset} {
		if err := validateManagedDataset(call, dataset); err != nil {
			return nil, err
		}
	}
	result, err := h.backend.Commit(ctx, params)
	if err != nil {
		return nil, imageOperationError(err)
	}
	return result, nil
}

func (h *ImageHandler) diff(ctx context.Context, call *Call) (any, error) {
	var params helper.ImageDiffParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	for _, dataset := range []string{params.Jail.Dataset, params.Base.Dataset} {
		if err := validateManagedDataset(call, dataset); err != nil {
			return nil, err
		}
	}
	entries, err := h.backend.Diff(ctx, params)
	if err != nil {
		return nil, imageOperationError(err)
	}
	return helper.ImageDiffResult{Entries: entries}, nil
}

func (h *ImageHandler) export(ctx context.Context, call *Call) (any, error) {
	var params helper.ImageExportParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Jail.Dataset); err != nil {
		return nil, err
	}
	stream := helper.RequestStreamFromContext(ctx)
	if stream == nil {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "request stream is unavailable"}
	}
	limits := call.Framework.Policy().Limits
	streamer, err := NewStreamer(call.Request.ID, limits.MaxStreamBytes,
		func(streamCtx context.Context, frame protocol.StreamFrame) error {
			return stream.SendStream(streamCtx, frame)
		})
	if err != nil {
		return nil, imageOperationError(err)
	}
	writer := &streamArchiveWriter{ctx: ctx, streamer: streamer}
	if err := h.backend.Export(ctx, params, writer); err != nil {
		return nil, imageOperationError(err)
	}
	if err := streamer.Close(ctx, imageArchiveStream, protocol.ChannelData); err != nil {
		return nil, imageOperationError(err)
	}
	return struct{}{}, nil
}

func (h *ImageHandler) importArchive(ctx context.Context, call *Call) (any, error) {
	var params helper.ImageImportParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	stream := helper.RequestStreamFromContext(ctx)
	if stream == nil {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "request stream is unavailable"}
	}
	result, err := h.backend.Import(
		ctx, params, stream.Reader(imageArchiveStream, protocol.ChannelData),
		call.Framework.Policy().State.Dir,
	)
	if err != nil {
		return nil, imageOperationError(err)
	}
	return result, nil
}

func imageOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, imagepkg.ErrImageDatasetExists),
		errors.Is(err, imagepkg.ErrImageDigestConflict),
		errors.Is(err, imagepkg.ErrImageInUse),
		errors.Is(err, jailimage.ErrLayerConflict):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: err.Error()}
	case errors.Is(err, jailimage.ErrJailNotFound), errors.Is(err, zfs.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, jailimage.ErrSourceUnavailable),
		errors.Is(err, imagepkg.ErrChecksumUnavailable):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: err.Error()}
	case errors.Is(err, imagepkg.ErrInvalidMaterialize),
		errors.Is(err, imagepkg.ErrInvalidIdentity),
		errors.Is(err, imagepkg.ErrUnsupportedRepository),
		errors.Is(err, imagepkg.ErrUnsupportedRelease),
		errors.Is(err, imagepkg.ErrInvalidMirror),
		errors.Is(err, imagepkg.ErrUnsupportedArchitecture),
		errors.Is(err, imagepkg.ErrDatasetNotMounted),
		errors.Is(err, imagepkg.ErrChecksumMismatch),
		errors.Is(err, jailimage.ErrInvalidOptions):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, zfs.ErrExists):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "zfs resource already exists"}
	case errors.Is(err, zfs.ErrBusy):
		return protocol.ErrorDetail{Code: protocol.CodeBusy, Message: "zfs resource is busy"}
	case errors.Is(err, zfs.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "zfs operation is not permitted"}
	default:
		return err
	}
}

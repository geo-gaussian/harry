package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	imagepkg "github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
)

// ImageMaterializeParams is the closed helper image materialization request.
type ImageMaterializeParams struct {
	DatasetRoot  string `json:"dataset_root"`
	Identity     string `json:"identity"`
	Repository   string `json:"repository"`
	Tag          string `json:"tag"`
	Digest       string `json:"digest"`
	SourceURL    string `json:"source_url"`
	Architecture string `json:"architecture"`
	Release      string `json:"release"`
}

// ImageRecordResult reports a materialized or imported image record.
type ImageRecordResult struct {
	Image jail.Image `json:"image"`
}

// ImageRemoveParams is the closed helper image removal request.
type ImageRemoveParams struct {
	Identity string   `json:"identity"`
	Datasets []string `json:"datasets"`
}

// ImageCommitParams is the closed helper jail-to-image commit request.
type ImageCommitParams struct {
	Jail        jail.Jail  `json:"jail"`
	Base        jail.Image `json:"base"`
	Tag         string     `json:"tag"`
	Author      string     `json:"author"`
	Message     string     `json:"message"`
	Changes     []string   `json:"changes"`
	Pause       bool       `json:"pause"`
	DatasetRoot string     `json:"dataset_root"`
}

// ImageLayerResult reports an image and its layer mutation result.
type ImageLayerResult struct {
	Image       jail.Image `json:"image"`
	Layer       jail.Layer `json:"layer"`
	LayerExists bool       `json:"layer_exists"`
}

// ImageDiffParams is the closed helper jail diff request.
type ImageDiffParams struct {
	Jail jail.Jail  `json:"jail"`
	Base jail.Image `json:"base"`
}

// ImageDiffResult reports normalized jail diff entries.
type ImageDiffResult struct {
	Entries []jailimage.DiffEntry `json:"entries"`
}

// ImageExportParams is the closed helper jail export request.
type ImageExportParams struct {
	Jail jail.Jail `json:"jail"`
}

// ImageImportParams is the closed helper archive import request.
type ImageImportParams struct {
	DatasetRoot string   `json:"dataset_root"`
	Tag         string   `json:"tag"`
	Message     string   `json:"message"`
	Changes     []string `json:"changes"`
}

const imageStream = 1

// ClientImage exposes typed image operations and implements the helper-backed
// image and jail image client seams.
type ClientImage struct {
	client *Client
}

var (
	_ imagepkg.Materializer  = (*ClientImage)(nil)
	_ jailimage.HelperRemote = (*ClientImage)(nil)
)

// NewImageClient validates the helper client and returns typed image methods.
func NewImageClient(client *Client) (*ClientImage, error) {
	if client == nil {
		return nil, errors.New("image client requires a helper client")
	}
	return &ClientImage{client: client}, nil
}

// Materialize streams a local verified archive to the helper and returns the
// materialized image record.
func (c *ClientImage) Materialize(
	ctx context.Context, request imagepkg.MaterializeRequest, archivePath string,
) (jail.Image, error) {
	archive, err := os.Open(archivePath)
	if err != nil {
		return jail.Image{}, fmt.Errorf("image materialize: opening archive %s: %w", archivePath, err)
	}
	defer func() { _ = archive.Close() }()
	params := ImageMaterializeParams{
		DatasetRoot: request.DatasetRoot, Identity: request.Identity,
		Repository: request.Repository, Tag: request.Tag, Digest: request.Digest,
		SourceURL: request.SourceURL, Architecture: request.Architecture, Release: request.Release,
	}
	var result ImageRecordResult
	if err := callWithInputStream(ctx, c.client, "image.materialize", params, archive, &result); err != nil {
		return jail.Image{}, mapImageMaterializeError(err)
	}
	return result.Image, nil
}

// Remove removes image or layer datasets through the helper materializer seam.
func (c *ClientImage) Remove(ctx context.Context, identity string, datasets []string) error {
	return c.ImageRemove(ctx, identity, datasets)
}

// ImageRemove removes image or layer datasets in the helper.
func (c *ClientImage) ImageRemove(ctx context.Context, identity string, datasets []string) error {
	return c.client.Call(ctx, CallOptions{
		Operation: "image.remove", Params: ImageRemoveParams{Identity: identity, Datasets: datasets},
	}, nil)
}

// ImageCommit commits a resolved jail record through the helper.
func (c *ClientImage) ImageCommit(
	ctx context.Context, request jailimage.HelperCommitRequest,
) (jailimage.HelperLayerResult, error) {
	params := ImageCommitParams{
		Jail: request.Jail, Base: request.Base, Tag: request.Tag, Author: request.Author,
		Message: request.Message, Changes: request.Changes, Pause: request.Pause,
		DatasetRoot: request.DatasetRoot,
	}
	var result ImageLayerResult
	if err := c.client.Call(ctx, CallOptions{
		Operation: "image.commit", Params: params,
	}, &result); err != nil {
		return jailimage.HelperLayerResult{}, mapJailImageError(err)
	}
	return helperLayerResult(result), nil
}

// ImageDiff diffs a resolved jail record against its base in the helper.
func (c *ClientImage) ImageDiff(
	ctx context.Context, request jailimage.HelperDiffRequest,
) ([]jailimage.DiffEntry, error) {
	var result ImageDiffResult
	if err := c.client.Call(ctx, CallOptions{
		Operation: "image.diff", Params: ImageDiffParams{Jail: request.Jail, Base: request.Base},
	}, &result); err != nil {
		return nil, mapJailImageError(err)
	}
	return result.Entries, nil
}

// ImageExport streams a jail archive from the helper into w.
func (c *ClientImage) ImageExport(
	ctx context.Context, request jailimage.HelperExportRequest, w io.Writer,
) error {
	if w == nil {
		return errors.New("image export writer must not be nil")
	}
	err := c.client.Call(ctx, CallOptions{
		Operation: "image.export", Params: ImageExportParams{Jail: request.Jail},
		OnStream: func(frame protocol.StreamFrame) error {
			if frame.Stream != imageStream || frame.Channel != protocol.ChannelData {
				return protocol.ErrorDetail{
					Code: protocol.CodeBadFrame, Message: "unexpected image export stream",
				}
			}
			if len(frame.Data) == 0 {
				return nil
			}
			_, err := w.Write(frame.Data)
			return err
		},
	}, nil)
	return mapJailImageError(err)
}

// ImageImport streams archive to the helper and returns the imported layer.
func (c *ClientImage) ImageImport(
	ctx context.Context, request jailimage.HelperImportRequest, archive io.Reader,
) (jailimage.HelperLayerResult, error) {
	params := ImageImportParams{
		DatasetRoot: request.DatasetRoot, Tag: request.Tag,
		Message: request.Message, Changes: request.Changes,
	}
	var result ImageLayerResult
	if err := callWithInputStream(ctx, c.client, "image.import", params, archive, &result); err != nil {
		return jailimage.HelperLayerResult{}, mapJailImageError(err)
	}
	return helperLayerResult(result), nil
}

func helperLayerResult(result ImageLayerResult) jailimage.HelperLayerResult {
	return jailimage.HelperLayerResult{
		Image: result.Image, Layer: result.Layer, LayerExists: result.LayerExists,
	}
}

func callWithInputStream(
	ctx context.Context, client *Client, operation string, params any, input io.Reader, result any,
) error {
	if input == nil {
		return errors.New("image stream reader must not be nil")
	}
	session, err := client.Open(ctx, CallOptions{Operation: operation, Params: params})
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	received := make(chan error, 1)
	go func() { received <- session.Receive(ctx, nil, result) }()
	sendErr, readErr := sendInputStream(ctx, session, input)
	if readErr != nil {
		_ = session.Close()
		<-received
		return readErr
	}
	receiveErr := <-received
	if receiveErr != nil {
		return receiveErr
	}
	return sendErr
}

func sendInputStream(ctx context.Context, session *Session, input io.Reader) (sendErr, readErr error) {
	buffer := make([]byte, protocol.MaxStreamBytes)
	for {
		count, err := input.Read(buffer)
		if count > 0 {
			if err := session.Send(ctx, imageStream, protocol.ChannelData, buffer[:count], false); err != nil {
				return err, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return session.Send(ctx, imageStream, protocol.ChannelData, nil, true), nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading image stream: %w", err)
		}
	}
}

func mapImageMaterializeError(err error) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	if detail.Code == protocol.CodeInvalidArgument {
		return fmt.Errorf("%w: %w", imagepkg.ErrInvalidMaterialize, detail)
	}
	return err
}

func mapJailImageError(err error) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	switch detail.Code {
	case protocol.CodeInvalidArgument:
		return fmt.Errorf("%w: %w", jailimage.ErrInvalidOptions, detail)
	case protocol.CodeNotFound:
		return fmt.Errorf("%w: %w", jailimage.ErrJailNotFound, detail)
	case protocol.CodeUnavailable:
		return fmt.Errorf("%w: %w", jailimage.ErrSourceUnavailable, detail)
	case protocol.CodeConflict:
		return fmt.Errorf("%w: %w", jailimage.ErrLayerConflict, detail)
	default:
		return err
	}
}

package jailimage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
)

var openImportArchive = func(path string) (io.ReadCloser, error) {
	return os.Open(path)
}

var _ Service = (*HelperService)(nil)

// Import streams a local archive to the helper and records the resulting image
// and layer locally.
func (s *HelperService) Import(ctx context.Context, options ImportOptions) (jail.Image, error) {
	if err := ctx.Err(); err != nil {
		return jail.Image{}, err
	}
	if strings.TrimSpace(options.DatasetRoot) == "" {
		return jail.Image{}, fmt.Errorf("%w: dataset root is required", ErrInvalidOptions)
	}
	source := options.Source
	if strings.TrimSpace(source) == "" {
		return jail.Image{}, fmt.Errorf("%w: import requires a local archive or -", ErrInvalidOptions)
	}
	lowered := strings.ToLower(source)
	if strings.Contains(lowered, "://") || strings.HasPrefix(lowered, "git@") {
		return jail.Image{}, fmt.Errorf(
			"%w: remote archive URLs are not supported until Phase 5", ErrInvalidOptions,
		)
	}
	reader := options.Stdin
	var closer io.Closer
	if source == "-" {
		if reader == nil {
			return jail.Image{}, fmt.Errorf("%w: standard input is unavailable", ErrInvalidOptions)
		}
	} else {
		opened, err := openImportArchive(source)
		if err != nil {
			return jail.Image{}, fmt.Errorf(
				"%w: reading import archive %s: %w", ErrSourceUnavailable, source, err,
			)
		}
		closer, reader = opened, opened
	}
	result, remoteErr := s.remote.ImageImport(ctx, HelperImportRequest{
		DatasetRoot: options.DatasetRoot, Tag: options.Tag,
		Message: options.Message, Changes: options.Changes,
	}, reader)
	var closeErr error
	if closer != nil {
		if err := closer.Close(); err != nil {
			closeErr = fmt.Errorf("closing import archive %s: %w", source, err)
		}
	}
	if remoteErr != nil || closeErr != nil {
		cause := errors.Join(remoteErr, closeErr)
		subject := result.Image.Identity
		if subject == "" {
			subject = strings.TrimSpace(options.Tag)
		}
		if subject == "" {
			subject = "imported:latest"
		}
		eventErr := s.persist.transferFailureEvent(
			context.WithoutCancel(ctx), "image.import", subject,
			map[string]any{"layer": result.Image.Digest, "tag": subject},
		)
		var cleanupErr error
		if result.Image.Identity != "" && !result.LayerExists && result.Layer.Dataset != "" {
			if err := s.remote.ImageRemove(context.WithoutCancel(ctx), result.Image.Identity,
				[]string{result.Layer.Dataset}); err != nil {
				cleanupErr = fmt.Errorf("destroying import layer %s: %w", result.Layer.Dataset, err)
			}
		}
		return jail.Image{}, errors.Join(cause, eventErr, cleanupErr)
	}
	tag := result.Image.Repository + ":" + result.Image.Tag
	detail := map[string]any{"layer": result.Image.Digest, "tag": tag}
	if _, err := s.persist.registerImage(ctx, result.Image, result.Layer, result.LayerExists,
		"image.import", result.Image.Identity, detail); err != nil {
		failures := []error{err}
		if !result.LayerExists && result.Layer.Dataset != "" {
			if removeErr := s.remote.ImageRemove(context.WithoutCancel(ctx), result.Image.Identity,
				[]string{result.Layer.Dataset}); removeErr != nil {
				failures = append(failures, fmt.Errorf(
					"destroying import layer %s: %w", result.Layer.Dataset, removeErr,
				))
			}
		}
		if eventErr := s.persist.transferFailureEvent(context.WithoutCancel(ctx),
			"image.import", result.Image.Identity, detail); eventErr != nil {
			failures = append(failures, eventErr)
		}
		return jail.Image{}, errors.Join(failures...)
	}
	return result.Image, nil
}

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
)

// CopyRemoteRequest describes one host-to-jail or jail-to-host transfer.
type CopyRemoteRequest struct {
	ID         string
	Ref        string
	Dataset    string
	Path       string
	Stream     bool
	Archive    bool
	FollowLink bool
	BaseName   string
}

// CopyRemote performs jail-side copy work through a helper boundary.
type CopyRemote interface {
	CopyIntoJail(ctx context.Context, request CopyRemoteRequest, archive io.Reader) error
	CopyOutOfJail(ctx context.Context, request CopyRemoteRequest, archive io.Writer) error
}

func (s *CopyService) copyRemote(
	ctx context.Context, target jail.Jail, jailPath string,
	source, dest copyEndpoint, options CopyOptions,
) error {
	request := CopyRemoteRequest{
		ID: target.ID, Ref: target.Name, Dataset: target.Dataset, Path: jailPath,
		Archive: options.Archive, FollowLink: options.FollowLink,
	}
	switch {
	case source.stream:
		input := options.Stdin
		if input == nil {
			input = os.Stdin
		}
		request.Stream = true
		return s.remote.CopyIntoJail(ctx, request, input)
	case dest.stream:
		output := options.Stdout
		if output == nil {
			output = os.Stdout
		}
		request.Stream = true
		return s.remote.CopyOutOfJail(ctx, request, output)
	case source.isJail:
		hostAbs, err := s.ops.abs(dest.path)
		if err != nil {
			return fmt.Errorf("resolving destination %s: %w", dest.path, err)
		}
		request.BaseName = copyRemoteBase(jailPath, target.ID)
		reader, writer := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := s.remote.CopyOutOfJail(ctx, request, writer)
			_ = writer.CloseWithError(err)
			done <- err
		}()
		extractErr := readTreeArchive(
			s.ops, string(filepath.Separator), hostAbs, request.BaseName, false,
			options.Archive, -1, -1, reader,
		)
		_ = reader.CloseWithError(extractErr)
		remoteErr := <-done
		if extractErr != nil || remoteErr != nil {
			return errors.Join(extractErr, remoteErr)
		}
		return nil
	default:
		hostAbs, err := s.ops.abs(source.path)
		if err != nil {
			return fmt.Errorf("resolving source %s: %w", source.path, err)
		}
		request.BaseName = copyRemoteBase(hostAbs, "")
		reader, writer := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := writeTreeArchive(s.ops, string(filepath.Separator), hostAbs, false, options.FollowLink, writer)
			_ = writer.CloseWithError(err)
			done <- err
		}()
		copyErr := s.remote.CopyIntoJail(ctx, request, reader)
		_ = reader.CloseWithError(copyErr)
		archiveErr := <-done
		if copyErr != nil || archiveErr != nil {
			return errors.Join(copyErr, archiveErr)
		}
		return nil
	}
}

func copyRemoteBase(jailPath, fallback string) string {
	base := path.Base(filepath.ToSlash(strings.TrimSpace(jailPath)))
	if base == "" || base == "." || base == "/" {
		if fallback == "" {
			return "root"
		}
		return fallback
	}
	return base
}

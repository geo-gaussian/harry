package jailimage

import (
	"archive/tar"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
)

var importBounds = build.ArchiveBounds{
	MaxArchiveBytes:      256 << 20,
	MaxDecompressedBytes: 1 << 30,
	MaxFiles:             100000,
	MaxDepth:             64,
}

func (o *Operations) readImportArchive(ctx context.Context, options ImportOptions) ([]byte, error) {
	source := options.Source
	if strings.TrimSpace(source) == "" {
		return nil, fmt.Errorf("%w: import requires a local archive or -", ErrInvalidOptions)
	}
	lowered := strings.ToLower(source)
	if strings.Contains(lowered, "://") || strings.HasPrefix(lowered, "git@") {
		return nil, fmt.Errorf("%w: remote archive URLs are not supported until Phase 5", ErrInvalidOptions)
	}
	if source == "-" {
		if options.Stdin == nil {
			return nil, fmt.Errorf("%w: standard input is unavailable", ErrInvalidOptions)
		}
		return readImportBytes(ctx, options.Stdin)
	}
	reader, err := o.open(source)
	if err != nil {
		return nil, fmt.Errorf("%w: reading import archive %s: %w", ErrSourceUnavailable, source, err)
	}
	data, readErr := readImportBytes(ctx, reader)
	closeErr := reader.Close()
	if readErr != nil {
		readErr = fmt.Errorf("reading import archive %s: %w", source, readErr)
	}
	if closeErr != nil {
		closeErr = fmt.Errorf("closing import archive %s: %w", source, closeErr)
	}
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(readErr, closeErr)
	}
	return data, nil
}

func readImportBytes(ctx context.Context, reader io.Reader) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit := importBounds.MaxArchiveBytes
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, fmt.Errorf("reading import archive: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: archive exceeds maximum compressed size %d bytes", ErrInvalidOptions, limit)
	}
	return data, nil
}

func archiveDatabases(raw []byte) (passwd, group []byte, err error) {
	var reader io.Reader = bytes.NewReader(raw)
	switch {
	case len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b:
		compressed, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, nil, fmt.Errorf("reading gzip archive: %w", err)
		}
		defer func() { _ = compressed.Close() }()
		reader = compressed
	case len(raw) >= 3 && string(raw[:3]) == "BZh":
		reader = bzip2.NewReader(bytes.NewReader(raw))
	}
	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return passwd, group, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("reading archive: %w", err)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		switch path.Clean(header.Name) {
		case "etc/passwd":
			data, err := io.ReadAll(archive)
			if err != nil {
				return nil, nil, fmt.Errorf("reading archive passwd: %w", err)
			}
			passwd = data
		case "etc/group":
			data, err := io.ReadAll(archive)
			if err != nil {
				return nil, nil, fmt.Errorf("reading archive group: %w", err)
			}
			group = data
		}
	}
}

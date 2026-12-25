package jailimage

import (
	"archive/tar"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var importBounds = build.ArchiveBounds{
	MaxArchiveBytes:      256 << 20,
	MaxDecompressedBytes: 1 << 30,
	MaxFiles:             100000,
	MaxDepth:             64,
}

// Import creates a single-layer image from a validated local tar archive.
func (o *Operations) Import(ctx context.Context, options ImportOptions) (jail.Image, error) {
	if err := ctx.Err(); err != nil {
		return jail.Image{}, err
	}
	if strings.TrimSpace(options.DatasetRoot) == "" {
		return jail.Image{}, fmt.Errorf("%w: dataset root is required", ErrInvalidOptions)
	}
	tagInput := strings.TrimSpace(options.Tag)
	if tagInput == "" {
		tagInput = "imported:latest"
	}
	repo, tag, err := parseCommitTag(tagInput)
	if err != nil {
		return jail.Image{}, err
	}
	config, err := parseChangeConfig(jail.ImageConfig{}, options.Changes)
	if err != nil {
		return jail.Image{}, err
	}
	raw, err := o.readImportArchive(ctx, options)
	if err != nil {
		return jail.Image{}, err
	}
	handler := o.archives
	if handler == nil {
		handler = build.NewArchiveHandler()
	}
	extractOptions := build.ExtractOptions{
		Mode: jailfile.ModeDocker, Profile: jailfile.ProfileFor(jailfile.ModeDocker), Bounds: importBounds,
	}
	if err := handler.Validate(bytes.NewReader(raw), extractOptions); err != nil {
		return jail.Image{}, fmt.Errorf("%w: invalid archive: %s", ErrInvalidOptions, redactText(err.Error()))
	}
	if config.User != "" && (config.UserID == nil || config.GroupID == nil) {
		passwd, group, err := archiveDatabases(raw)
		if err != nil {
			return jail.Image{}, fmt.Errorf("%w: reading archive user databases: %s",
				ErrInvalidOptions, redactText(err.Error()))
		}
		if len(passwd) == 0 {
			return jail.Image{}, fmt.Errorf("%w: archive has no etc/passwd for USER %s", ErrInvalidOptions, config.User)
		}
		if len(group) == 0 {
			return jail.Image{}, fmt.Errorf("%w: archive has no etc/group for USER %s", ErrInvalidOptions, config.User)
		}
		if err := resolveChangeUser(&config, passwd, group); err != nil {
			return jail.Image{}, err
		}
	}
	contentDigest := build.RawDigest(raw)
	configJSON, _ := json.Marshal(config)
	layerIdentity, _ := build.LayerIdentity(build.LayerInput{
		Parent: jail.ScratchParent, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{Kind: "IMPORT", Args: []string{contentDigest, build.RawDigest(configJSON)}},
	})
	layerDataset, _ := build.LayerDataset(options.DatasetRoot, layerIdentity)
	existingImages, err := o.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading images: %w", err)
	}
	layerExists := false
	var layerRecord jail.Layer
	for _, layer := range existingImages.Layers {
		if layer.Identity != layerIdentity {
			continue
		}
		exists, err := o.datasets.SnapshotExists(ctx, layer.Dataset, layer.Snapshot)
		if err != nil {
			return jail.Image{}, fmt.Errorf("checking layer snapshot %s: %w", layer.Identity, err)
		}
		if !exists {
			return jail.Image{}, fmt.Errorf("%w: layer %s snapshot is missing", ErrSourceUnavailable, layer.Identity)
		}
		layerRecord, layerExists = layer, true
		break
	}
	now := o.now().UTC()
	topDataset, topSnapshot := layerDataset, build.LayerSnapshotName
	if layerExists {
		topDataset, topSnapshot = layerRecord.Dataset, layerRecord.Snapshot
	} else {
		layerRecord = jail.Layer{
			Identity: layerIdentity, Parent: jail.ScratchParent, Mode: string(jailfile.ModeDocker),
			Instruction: importSummary(options.Message), Dataset: layerDataset,
			Snapshot: build.LayerSnapshotName, CreatedAt: now,
		}
	}
	recordImage := jail.Image{
		Identity: repo + ":" + tag + "@" + layerIdentity, Repository: repo, Tag: tag,
		Digest: layerIdentity, SizeBytes: int64(len(raw)), Kind: jail.ImageBuilt,
		BaseImage: jail.ScratchParent, Layers: []string{layerIdentity}, Config: config,
		Dataset: topDataset, Snapshot: topSnapshot, EncodingVersion: encode.Version, CreatedAt: now,
	}
	detail := map[string]any{"layer": layerIdentity, "tag": repo + ":" + tag}
	createdLayer := false
	fail := func(cause error) (jail.Image, error) {
		cleanupCtx := context.WithoutCancel(ctx)
		failures := []error{cause}
		if createdLayer {
			if err := o.datasets.Destroy(cleanupCtx, layerDataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
				failures = append(failures, fmt.Errorf("destroying import layer %s: %w", layerDataset, err))
			}
		}
		if eventErr := o.transferFailureEvent(cleanupCtx, "image.import", recordImage.Identity, detail); eventErr != nil {
			failures = append(failures, eventErr)
		}
		return jail.Image{}, errors.Join(failures...)
	}
	if layerExists {
		if _, err := o.registerImage(ctx, recordImage, layerRecord, true, "image.import",
			recordImage.Identity, detail); err != nil {
			return fail(err)
		}
		return recordImage, nil
	}
	layersRoot := strings.TrimRight(options.DatasetRoot, "/") + "/layers"
	if _, err := o.datasets.EnsureDataset(ctx, layersRoot); err != nil {
		return fail(fmt.Errorf("preparing import layer root: %w", err))
	}
	created, err := o.datasets.EnsureDataset(ctx, layerDataset)
	if err != nil {
		return fail(fmt.Errorf("creating import layer dataset %s: %w", layerDataset, err))
	}
	if !created {
		return fail(fmt.Errorf("%w: import layer dataset %s already exists without a record",
			ErrLayerConflict, layerDataset))
	}
	createdLayer = true
	mounted, err := o.datasets.GetProperty(ctx, layerDataset, "mounted")
	if err != nil {
		return fail(fmt.Errorf("checking mount of import layer %s: %w", layerDataset, err))
	}
	if mounted != "yes" {
		if err := o.datasets.Mount(ctx, layerDataset); err != nil {
			return fail(fmt.Errorf("mounting import layer %s: %w", layerDataset, err))
		}
		mounted, err = o.datasets.GetProperty(ctx, layerDataset, "mounted")
		if err != nil {
			return fail(fmt.Errorf("checking mount of import layer %s: %w", layerDataset, err))
		}
		if mounted != "yes" {
			return fail(fmt.Errorf("%w: import layer %s is not mounted", ErrSourceUnavailable, layerDataset))
		}
	}
	root, err := o.datasets.GetProperty(ctx, layerDataset, "mountpoint")
	if err != nil {
		return fail(fmt.Errorf("reading mountpoint of import layer %s: %w", layerDataset, err))
	}
	if !usableMountpoint(root) {
		return fail(fmt.Errorf("%w: import layer %s has unusable mountpoint %q",
			ErrSourceUnavailable, layerDataset, root))
	}
	if err := handler.Extract(ctx, bytes.NewReader(raw), filepath.Clean(root), extractOptions); err != nil {
		return fail(fmt.Errorf("extracting import archive: %w", err))
	}
	for _, property := range []struct{ key, value string }{
		{"harry:layer", layerIdentity}, {"harry:parent", jail.ScratchParent}, {"harry:mode", string(jailfile.ModeDocker)},
	} {
		if err := o.datasets.SetProperty(ctx, layerDataset, property.key, property.value); err != nil {
			return fail(fmt.Errorf("setting %s on import layer: %w", property.key, err))
		}
	}
	if err := o.datasets.Snapshot(ctx, layerDataset, build.LayerSnapshotName); err != nil {
		return fail(fmt.Errorf("snapshotting import layer %s: %w", layerDataset, err))
	}
	if _, err := o.registerImage(ctx, recordImage, layerRecord, false, "image.import",
		recordImage.Identity, detail); err != nil {
		return fail(err)
	}
	return recordImage, nil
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

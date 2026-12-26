package jailimage

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var importBounds = build.ArchiveBounds{
	MaxArchiveBytes:      1 << 30,
	MaxDecompressedBytes: 2 << 30,
	MaxFiles:             200000,
	MaxDepth:             128,
}

type importTempFile interface {
	io.Writer
	Close() error
	Name() string
}

type importArchive struct {
	path      string
	digest    string
	size      int64
	temporary bool
}

// Import creates a single-layer image from a validated local tar archive.
func (o *Operations) Import(ctx context.Context, options ImportOptions) (record jail.Image, err error) {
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
	if raw.temporary {
		defer func() {
			if cleanupErr := o.cleanupImportArchive(raw); cleanupErr != nil {
				record = jail.Image{}
				err = errors.Join(err, cleanupErr)
			}
		}()
	}
	handler := o.archives
	if handler == nil {
		handler = build.NewArchiveHandler()
	}
	extractOptions := build.ExtractOptions{
		Mode: jailfile.ModeDocker, Profile: jailfile.ProfileFor(jailfile.ModeDocker), Bounds: importBounds,
	}
	if err := o.readImportFile(raw, func(reader io.Reader) error {
		if err := handler.Validate(reader, extractOptions); err != nil {
			return fmt.Errorf("%w: invalid archive: %s", ErrInvalidOptions, redactText(err.Error()))
		}
		return nil
	}); err != nil {
		return jail.Image{}, err
	}
	runtime.GC()
	if config.User != "" && (config.UserID == nil || config.GroupID == nil) {
		var passwd, group []byte
		if err := o.readImportFile(raw, func(reader io.Reader) error {
			var err error
			passwd, group, err = archiveDatabases(reader)
			return err
		}); err != nil {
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
	contentDigest := raw.digest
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
		Digest: layerIdentity, SizeBytes: raw.size, Kind: jail.ImageBuilt,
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
	if err := o.readImportFile(raw, func(reader io.Reader) error {
		if err := handler.Extract(ctx, reader, filepath.Clean(root), extractOptions); err != nil {
			return fmt.Errorf("extracting import archive: %w", err)
		}
		return nil
	}); err != nil {
		return fail(err)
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

func (o *Operations) readImportArchive(ctx context.Context, options ImportOptions) (importArchive, error) {
	if err := ctx.Err(); err != nil {
		return importArchive{}, err
	}
	source := options.Source
	if strings.TrimSpace(source) == "" {
		return importArchive{}, fmt.Errorf("%w: import requires a local archive or -", ErrInvalidOptions)
	}
	lowered := strings.ToLower(source)
	if strings.Contains(lowered, "://") || strings.HasPrefix(lowered, "git@") {
		return importArchive{}, fmt.Errorf("%w: remote archive URLs are not supported until Phase 5", ErrInvalidOptions)
	}
	limit := importBounds.MaxArchiveBytes
	if source != "-" {
		reader, err := o.open(source)
		if err != nil {
			return importArchive{}, fmt.Errorf("%w: reading import archive %s: %w", ErrSourceUnavailable, source, err)
		}
		hash := sha256.New()
		written, copyErr := io.Copy(hash, io.LimitReader(reader, limit+1))
		closeErr := reader.Close()
		if readErr := importReadError(copyErr, closeErr, written, limit, source); readErr != nil {
			return importArchive{}, readErr
		}
		return importArchive{path: source, digest: "sha256:" + hex.EncodeToString(hash.Sum(nil)), size: written}, nil
	}
	if options.Stdin == nil {
		return importArchive{}, fmt.Errorf("%w: standard input is unavailable", ErrInvalidOptions)
	}
	temp, err := o.createTemp("", "harry-import-*")
	if err != nil {
		return importArchive{}, fmt.Errorf("creating temporary import archive: %w", err)
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(temp, hash), io.LimitReader(options.Stdin, limit+1))
	closeErr := temp.Close()
	if readErr := importReadError(copyErr, closeErr, written, limit, "standard input"); readErr != nil {
		_ = o.removeFile(temp.Name())
		return importArchive{}, readErr
	}
	return importArchive{
		path: temp.Name(), digest: "sha256:" + hex.EncodeToString(hash.Sum(nil)),
		size: written, temporary: true,
	}, nil
}

func importReadError(copyErr, closeErr error, written, limit int64, label string) error {
	failures := make([]error, 0, 3)
	if written > limit {
		failures = append(failures, fmt.Errorf("%w: archive exceeds maximum compressed size %d bytes",
			ErrInvalidOptions, limit))
	}
	if copyErr != nil {
		failures = append(failures, fmt.Errorf("reading import archive %s: %w", label, copyErr))
	}
	if closeErr != nil {
		failures = append(failures, fmt.Errorf("closing import archive %s: %w", label, closeErr))
	}
	return errors.Join(failures...)
}

func (o *Operations) readImportFile(archive importArchive, read func(io.Reader) error) error {
	reader, err := o.open(archive.path)
	if err != nil {
		return fmt.Errorf("opening import archive %s: %w", archive.path, err)
	}
	readErr := read(reader)
	closeErr := reader.Close()
	if closeErr != nil {
		closeErr = fmt.Errorf("closing import archive %s: %w", archive.path, closeErr)
	}
	return errors.Join(readErr, closeErr)
}

func (o *Operations) cleanupImportArchive(archive importArchive) error {
	if err := o.removeFile(archive.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing temporary import archive %s: %w", archive.path, err)
	}
	return nil
}

func archiveDatabases(reader io.Reader) (passwd, group []byte, err error) {
	buffered := bufio.NewReader(reader)
	header, _ := buffered.Peek(3)
	var source io.Reader = buffered
	switch {
	case len(header) >= 2 && header[0] == 0x1f && header[1] == 0x8b:
		compressed, err := gzip.NewReader(buffered)
		if err != nil {
			return nil, nil, fmt.Errorf("reading gzip archive: %w", err)
		}
		defer func() { _ = compressed.Close() }()
		source = compressed
	case len(header) >= 3 && string(header[:3]) == "BZh":
		source = bzip2.NewReader(buffered)
	}
	archive := tar.NewReader(source)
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

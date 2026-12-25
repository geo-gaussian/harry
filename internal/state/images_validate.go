package state

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
)

var layerIdentityPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func checkImagesSchema(version int, filePath string) error {
	switch {
	case version == ImagesSchemaVersion || version == imagesSchemaVersionV2 || version == SchemaVersion:
		return nil
	case version > ImagesSchemaVersion:
		return fmt.Errorf("%w: %s: schema version %d", ErrSchemaTooNew, filePath, version)
	default:
		return corrupt(filePath, "schema version %d is not 1, %d or %d",
			version, imagesSchemaVersionV2, ImagesSchemaVersion)
	}
}

func normalizeImagesFile(f ImagesFile, filePath string) (ImagesFile, error) {
	if err := checkImagesSchema(f.SchemaVersion, filePath); err != nil {
		return ImagesFile{}, err
	}
	if f.SchemaVersion == SchemaVersion && len(f.Layers) != 0 {
		return ImagesFile{}, corrupt(filePath, "v1 images file cannot contain layer records")
	}
	out := f
	out.SchemaVersion = ImagesSchemaVersion
	out.Images = append([]jail.Image(nil), f.Images...)
	out.Layers = append([]jail.Layer(nil), f.Layers...)
	for index := range out.Images {
		out.Images[index].ApplyDefaults()
	}
	return out, nil
}

func (f ImagesFile) validate(filePath string) error {
	normalized, err := normalizeImagesFile(f, filePath)
	if err != nil {
		return err
	}
	return normalized.validateV3(filePath)
}

func (f ImagesFile) validateV3(filePath string) error {
	layers := make(map[string]jail.Layer, len(f.Layers))
	for _, layer := range f.Layers {
		if err := validateLayer(filePath, layer); err != nil {
			return err
		}
		if _, exists := layers[layer.Identity]; exists {
			return corrupt(filePath, "layer identity %q appears more than once", layer.Identity)
		}
		layers[layer.Identity] = layer
	}

	images := make(map[string]jail.Image, len(f.Images))
	digests := make(map[string]bool, len(f.Images))
	for _, record := range f.Images {
		if record.Identity == "" {
			return corrupt(filePath, "image %q has no identity", record.Dataset)
		}
		if _, exists := images[record.Identity]; exists {
			return corrupt(filePath, "image identity %q appears more than once", record.Identity)
		}
		if err := validateImageRecord(filePath, record, layers); err != nil {
			return err
		}
		images[record.Identity] = record
		if record.Digest != "" {
			digests[record.Digest] = true
		}
	}
	for _, layer := range f.Layers {
		if layer.Parent == jail.ScratchParent {
			continue
		}
		if _, ok := layers[layer.Parent]; ok {
			continue
		}
		if _, ok := images[layer.Parent]; ok {
			continue
		}
		if digests[layer.Parent] {
			continue
		}
		return corrupt(filePath, "layer %q has unknown parent %q", layer.Identity, layer.Parent)
	}
	return nil
}

func validateLayer(filePath string, layer jail.Layer) error {
	if !layerIdentityPattern.MatchString(layer.Identity) {
		return corrupt(filePath, "layer identity %q must be sha256:<64 lowercase hex>", layer.Identity)
	}
	if layer.Parent == "" {
		return corrupt(filePath, "layer %q has no parent", layer.Identity)
	}
	if layer.Mode != "docker" && layer.Mode != "bsd" {
		return corrupt(filePath, "layer %q has unknown mode %q", layer.Identity, layer.Mode)
	}
	if !safeInstruction(layer.Instruction) {
		return corrupt(filePath, "layer %q has an unsafe or empty instruction summary", layer.Identity)
	}
	if layer.Snapshot != "layer" {
		return corrupt(filePath, "layer %q snapshot must be layer", layer.Identity)
	}
	if layer.SizeBytes < 0 {
		return corrupt(filePath, "layer %q has a negative size", layer.Identity)
	}
	if layer.CreatedAt.IsZero() {
		return corrupt(filePath, "layer %q has no creation time", layer.Identity)
	}
	if layer.Skipped {
		if layer.SkipPhase != "3" && layer.SkipPhase != "6" {
			return corrupt(filePath, "layer %q skipped phase %q must be 3 or 6", layer.Identity, layer.SkipPhase)
		}
	} else if layer.SkipPhase != "" {
		return corrupt(filePath, "layer %q has skip phase %q but is not skipped", layer.Identity, layer.SkipPhase)
	}
	id := strings.TrimPrefix(layer.Identity, "sha256:")
	if path.Clean(layer.Dataset) != layer.Dataset ||
		path.Base(layer.Dataset) != id ||
		path.Base(path.Dir(layer.Dataset)) != "layers" ||
		path.Dir(path.Dir(layer.Dataset)) == "." {
		return corrupt(filePath, "layer %q dataset %q must be under <root>/layers/%s", layer.Identity, layer.Dataset, id)
	}
	return nil
}

func validateImageRecord(filePath string, record jail.Image, layers map[string]jail.Layer) error {
	switch record.Kind {
	case jail.ImagePulled:
		if record.BaseImage != "" || len(record.Layers) != 0 {
			return corrupt(filePath, "pulled image %q has built image fields", record.Identity)
		}
	case jail.ImageBuilt:
		if err := validateBuiltImage(filePath, record, layers); err != nil {
			return err
		}
	default:
		return corrupt(filePath, "image %q has unknown kind %q", record.Identity, record.Kind)
	}
	if err := record.Config.Validate(); err != nil {
		return corrupt(filePath, "image %q config: %v", record.Identity, err)
	}
	if (record.Dataset == "") != (record.Snapshot == "") {
		return corrupt(filePath, "image %q dataset and snapshot must be set together", record.Identity)
	}
	if record.Dataset != "" && (path.Clean(record.Dataset) != record.Dataset || strings.Contains(record.Snapshot, "/")) {
		return corrupt(filePath, "image %q has an unsafe dataset or snapshot", record.Identity)
	}
	return nil
}

func validateBuiltImage(filePath string, record jail.Image, layers map[string]jail.Layer) error {
	if record.BaseImage == "" {
		return corrupt(filePath, "built image %q has no base image", record.Identity)
	}
	if !layerIdentityPattern.MatchString(record.Digest) {
		return corrupt(filePath, "built image %q digest %q must be a layer identity", record.Identity, record.Digest)
	}
	if len(record.Layers) == 0 {
		return corrupt(filePath, "built image %q has no layer chain", record.Identity)
	}
	seen := make(map[string]bool, len(record.Layers))
	var previous string
	for index, identity := range record.Layers {
		if seen[identity] {
			return corrupt(filePath, "built image %q repeats layer %q", record.Identity, identity)
		}
		seen[identity] = true
		layer, ok := layers[identity]
		if !ok {
			return corrupt(filePath, "built image %q references missing layer %q", record.Identity, identity)
		}
		if index == 0 {
			if layer.Parent != record.BaseImage {
				return corrupt(filePath, "built image %q first layer parent %q does not match base %q",
					record.Identity, layer.Parent, record.BaseImage)
			}
		} else if layer.Parent != previous {
			return corrupt(filePath, "built image %q layer %q parent %q does not match %q",
				record.Identity, identity, layer.Parent, previous)
		}
		previous = identity
	}
	if record.Digest != previous {
		return corrupt(filePath, "built image %q digest does not match top layer %q", record.Identity, previous)
	}
	top := layers[record.Digest]
	if record.Dataset != top.Dataset || record.Snapshot != top.Snapshot {
		return corrupt(filePath, "built image %q dataset and snapshot must point at its top layer", record.Identity)
	}
	return nil
}

func safeInstruction(summary string) bool {
	if strings.TrimSpace(summary) == "" || len(summary) > 512 {
		return false
	}
	for _, char := range summary {
		if char < 0x20 || char == 0x7f {
			return false
		}
	}
	if strings.HasPrefix(summary, "ENV ") {
		return summary == "ENV <redacted>"
	}
	return true
}

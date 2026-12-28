package state

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

var schemaNow = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func validLayer(hexChar, parent string) jail.Layer {
	id := strings.Repeat(hexChar, 64)
	return jail.Layer{
		Identity:    "sha256:" + id,
		Parent:      parent,
		Mode:        "docker",
		Instruction: "COPY app /app",
		Dataset:     "zroot/harry/layers/" + id,
		Snapshot:    "layer",
		SizeBytes:   10,
		CreatedAt:   schemaNow,
	}
}

func validPulledImage() jail.Image {
	return jail.Image{
		Identity:        "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository:      "freebsd",
		Tag:             "14.5-RELEASE",
		Digest:          "sha256:" + strings.Repeat("a", 64),
		Kind:            jail.ImagePulled,
		Dataset:         "zroot/harry/images/freebsd",
		Snapshot:        "base",
		EncodingVersion: 1,
	}
}

func validBuiltImages() (ImagesFile, jail.Image) {
	layerOne := validLayer("b", "freebsd:14.5-RELEASE@sha256:"+strings.Repeat("a", 64))
	layerTwo := validLayer("c", layerOne.Identity)
	built := jail.Image{
		Identity:   "demo:latest@sha256:" + strings.Repeat("c", 64),
		Repository: "demo",
		Tag:        "latest",
		Digest:     layerTwo.Identity,
		Kind:       jail.ImageBuilt,
		BaseImage:  layerOne.Parent,
		Layers:     []string{layerOne.Identity, layerTwo.Identity},
		Dataset:    layerTwo.Dataset,
		Snapshot:   "layer",
		Config: jail.ImageConfig{
			WorkDir: "/app",
			Labels:  map[string]string{"role": "web"},
		},
	}
	return ImagesFile{
		SchemaVersion: ImagesSchemaVersion,
		Images:        []jail.Image{validPulledImage(), built},
		Layers:        []jail.Layer{layerOne, layerTwo},
	}, built
}

func TestImagesFileValidationV2(t *testing.T) {
	valid, _ := validBuiltImages()
	if err := valid.validate("/state/images.json"); err != nil {
		t.Fatalf("valid v2 images error: %v", err)
	}
	skipped := valid.Images[1]
	skipped.Kind = jail.ImagePulled
	skipped.BaseImage = ""
	skipped.Layers = nil
	skipped.Dataset = ""
	skipped.Snapshot = ""
	if err := (ImagesFile{SchemaVersion: ImagesSchemaVersion, Images: []jail.Image{skipped}}).validate("x"); err != nil {
		t.Errorf("pulled v2 error: %v", err)
	}
	skippedLayer := valid.Layers[0]
	skippedLayer.Skipped = true
	skippedLayer.SkipPhase = "3"
	if err := validateLayer("x", skippedLayer); err != nil {
		t.Errorf("skipped layer error: %v", err)
	}
	skippedLayer.SkipPhase = "6"
	if err := validateLayer("x", skippedLayer); err != nil {
		t.Errorf("phase 6 skipped layer error: %v", err)
	}
	redacted := valid.Layers[0]
	redacted.Instruction = "ENV <redacted>"
	if err := validateLayer("x", redacted); err != nil {
		t.Fatalf("redacted ENV layer error: %v", err)
	}
	base := validPulledImage()
	digestParent := validLayer("d", base.Digest)
	digestParent.Dataset = "zroot/harry/layers/" + strings.Repeat("d", 64)
	if err := (ImagesFile{SchemaVersion: 2, Images: []jail.Image{base},
		Layers: []jail.Layer{digestParent}}).validate("x"); err != nil {
		t.Fatalf("layer with image digest parent error: %v", err)
	}
	scratchLayer := validLayer("e", jail.ScratchParent)
	scratchLayer.Instruction = "IMPORT"
	scratchImage := jail.Image{
		Identity:   "imported:latest@" + scratchLayer.Identity,
		Repository: "imported", Tag: "latest", Digest: scratchLayer.Identity,
		Kind: jail.ImageBuilt, BaseImage: jail.ScratchParent, Layers: []string{scratchLayer.Identity},
		Dataset: scratchLayer.Dataset, Snapshot: scratchLayer.Snapshot,
	}
	if err := (ImagesFile{SchemaVersion: ImagesSchemaVersion,
		Images: []jail.Image{scratchImage}, Layers: []jail.Layer{scratchLayer}}).validate("x"); err != nil {
		t.Fatalf("imported scratch layer validation error: %v", err)
	}

	cases := []struct {
		name string
		file ImagesFile
	}{
		{name: "missing schema", file: ImagesFile{}},
		{name: "newer schema", file: ImagesFile{SchemaVersion: 4}},
		{name: "v1 with layers", file: ImagesFile{SchemaVersion: 1, Layers: []jail.Layer{valid.Layers[0]}}},
		{name: "duplicate layer", file: func() ImagesFile {
			f := valid
			f.Layers = append(append([]jail.Layer(nil), valid.Layers...), valid.Layers[0])
			return f
		}()},
		{name: "bad layer identity", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Identity = "bad"
			return f
		}()},
		{name: "empty layer parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Parent = ""
			return f
		}()},
		{name: "bad layer mode", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Mode = "other"
			return f
		}()},
		{name: "empty instruction", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = " "
			return f
		}()},
		{name: "unsafe instruction", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = "ENTRYPOINT\nbad"
			return f
		}()},
		{name: "long instruction", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = strings.Repeat("x", 513)
			return f
		}()},
		{name: "env instruction leak", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Instruction = "ENV SECRET=value"
			return f
		}()},
		{name: "bad layer snapshot", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Snapshot = "base"
			return f
		}()},
		{name: "negative size", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].SizeBytes = -1
			return f
		}()},
		{name: "zero created", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].CreatedAt = time.Time{}
			return f
		}()},
		{name: "bad skipped phase", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Skipped = true
			f.Layers[0].SkipPhase = "9"
			return f
		}()},
		{name: "not skipped phase", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].SkipPhase = "3"
			return f
		}()},
		{name: "layer dataset path", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Dataset = "layers/" + strings.Repeat("b", 64)
			return f
		}()},
		{name: "layer dataset unclean", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Dataset = "zroot/../layers/" + strings.Repeat("b", 64)
			return f
		}()},
		{name: "unknown layer parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[1].Parent = "sha256:" + strings.Repeat("f", 64)
			return f
		}()},
		{name: "missing image identity", file: ImagesFile{SchemaVersion: 2, Images: []jail.Image{{}}}},
		{name: "duplicate image identity", file: func() ImagesFile {
			f := valid
			f.Images = append(append([]jail.Image(nil), valid.Images...), valid.Images[0])
			return f
		}()},
		{name: "unknown image kind", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Kind = "other"
			return f
		}()},
		{name: "invalid image config", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Config.Env = map[string]string{"1BAD": "x"}
			return f
		}()},
		{name: "pulled with built fields", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].BaseImage = "base"
			return f
		}()},
		{name: "image dataset pair", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Snapshot = ""
			return f
		}()},
		{name: "image unclean dataset", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[0].Dataset = "zroot/../images/image"
			return f
		}()},
		{name: "built missing base", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].BaseImage = ""
			return f
		}()},
		{name: "built bad digest", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Digest = "bad"
			return f
		}()},
		{name: "built no layers", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Layers = nil
			return f
		}()},
		{name: "built repeated layer", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Layers = []string{f.Layers[0].Identity, f.Layers[0].Identity}
			return f
		}()},
		{name: "built missing layer", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Layers = []string{f.Layers[0].Identity, "sha256:" + strings.Repeat("d", 64)}
			return f
		}()},
		{name: "built first parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[0].Parent = "other"
			return f
		}()},
		{name: "built later parent", file: func() ImagesFile {
			f := valid
			f.Layers = append([]jail.Layer(nil), valid.Layers...)
			f.Layers[1].Parent = f.Layers[0].Parent
			f.Images = append([]jail.Image(nil), valid.Images...)
			return f
		}()},
		{name: "built digest mismatch", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Digest = f.Layers[0].Identity
			return f
		}()},
		{name: "built top dataset mismatch", file: func() ImagesFile {
			f := valid
			f.Images = append([]jail.Image(nil), valid.Images...)
			f.Images[1].Dataset = f.Layers[0].Dataset
			return f
		}()},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := testCase.file.validate("/state/images.json"); !errors.Is(err, ErrStateCorrupt) &&
				!errors.Is(err, ErrSchemaTooNew) {
				t.Fatalf("validate error = %v", err)
			}
		})
	}
}

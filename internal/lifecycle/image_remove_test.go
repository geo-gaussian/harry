package lifecycle

import (
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func TestSameImageDigestAndOtherTag(t *testing.T) {
	first := jail.Image{Identity: "demo:latest@sha256:a", Digest: "sha256:a", Dataset: "layers/a", Snapshot: "layer"}
	if !sameImageDigest(first, jail.Image{Identity: "demo:v1@sha256:a", Digest: "sha256:a"}) {
		t.Error("equal digests did not match")
	}
	if sameImageDigest(first, jail.Image{Identity: "demo:v2@sha256:b", Digest: "sha256:b"}) {
		t.Error("different digests matched")
	}
	if sameImageDigest(first, jail.Image{Identity: "demo:v3"}) {
		t.Error("missing second digest matched")
	}
	if sameImageDigest(jail.Image{}, first) {
		t.Error("missing first digest matched")
	}
	if !sameImageDigest(jail.Image{Dataset: "potions/base", Snapshot: "base"},
		jail.Image{Dataset: "potions/base", Snapshot: "base"}) {
		t.Error("legacy dataset/snapshot records did not match")
	}
	if sameImageDigest(jail.Image{}, jail.Image{}) {
		t.Error("empty legacy records matched")
	}
	if !hasOtherTag([]jail.Image{first, {Identity: "demo:v1@sha256:a", Digest: "sha256:a"}}, first) {
		t.Error("shared digest tag was not detected")
	}
	if hasOtherTag([]jail.Image{first}, first) {
		t.Error("target itself was reported as another tag")
	}
}

func TestDependentImages(t *testing.T) {
	target := jail.Image{Identity: "freebsd:14.5-RELEASE@sha256:base", Digest: "sha256:base"}
	if got := dependentImages(nil, jail.Image{Identity: "no-digest"}); got != nil {
		t.Errorf("dependentImages without digest = %v, want nil", got)
	}
	records := []jail.Image{
		target,
		{Identity: "ignored-pulled", Kind: jail.ImagePulled, BaseImage: target.Digest},
		{Identity: "other-base", Kind: jail.ImageBuilt, BaseImage: "sha256:other"},
		{Identity: "a:latest@sha256:one", Kind: jail.ImageBuilt, BaseImage: target.Digest},
		{Identity: "z:latest@sha256:two", Kind: jail.ImageBuilt, BaseImage: target.Digest},
		{Identity: "a:latest@sha256:one", Kind: jail.ImageBuilt, BaseImage: target.Digest},
	}
	dependents := dependentImages(records, target)
	if strings.Join(dependents, ",") != "a:latest@sha256:one,z:latest@sha256:two" {
		t.Errorf("dependentImages = %v", dependents)
	}
}

func TestUnreachableLayersAndRemovalHelpers(t *testing.T) {
	layer := func(id, dataset string) jail.Layer {
		return jail.Layer{Identity: id, Dataset: dataset, Snapshot: "layer"}
	}
	pulled := jail.Image{Identity: "freebsd:14.5-RELEASE@sha256:base", Kind: jail.ImagePulled}
	if got, err := unreachableLayers(nil, nil, pulled); err != nil || got != nil {
		t.Errorf("unreachableLayers(pulled) = %v, %v", got, err)
	}
	layerOne := layer("sha256:one", "layers/one")
	layerTwo := layer("sha256:two", "layers/two")
	layerThree := layer("sha256:three", "layers/three")
	target := jail.Image{Identity: "demo:latest@sha256:three", Kind: jail.ImageBuilt,
		BaseImage: "sha256:base", Layers: []string{"sha256:one", "sha256:two", "sha256:two", "sha256:three"}}
	remaining := []jail.Image{{Identity: "other:latest@sha256:one", Layers: []string{"sha256:one"}}}
	got, err := unreachableLayers([]jail.Layer{layerOne, layerTwo, layerThree}, remaining, target)
	if err != nil {
		t.Fatalf("unreachableLayers error: %v", err)
	}
	if len(got) != 2 || got[0].Identity != "sha256:three" || got[1].Identity != "sha256:two" {
		t.Errorf("unreachable layers = %+v, want three then two", got)
	}
	target.Layers = []string{"sha256:missing"}
	if _, err := unreachableLayers(nil, nil, target); !errors.Is(err, state.ErrStateCorrupt) ||
		!strings.Contains(err.Error(), "missing layer") {
		t.Errorf("missing layer error = %v", err)
	}

	records := []jail.Image{{Identity: "keep"}, {Identity: "drop"}, {Identity: "keep2"}}
	filtered := withoutImage(records, "drop")
	if len(filtered) != 2 || filtered[0].Identity != "keep" || filtered[1].Identity != "keep2" {
		t.Errorf("withoutImage = %+v", filtered)
	}
	if kept := withoutLayers([]jail.Layer{layerOne, layerTwo}, nil); len(kept) != 2 {
		t.Errorf("withoutLayers with no removals = %+v", kept)
	}
	if kept := withoutLayers([]jail.Layer{layerOne, layerTwo}, []jail.Layer{layerTwo}); len(kept) != 1 ||
		kept[0].Identity != "sha256:one" {
		t.Errorf("withoutLayers filtered = %+v", kept)
	}
}

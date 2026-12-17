package build

import (
	"strings"
	"testing"
)

func TestImageDigestAndLayerDataset(t *testing.T) {
	if got := ImageDigest("base", nil); got != "base" {
		t.Errorf("ImageDigest(base) = %q", got)
	}
	if got := ImageDigest("base", []string{"one", "two"}); got != "two" {
		t.Errorf("ImageDigest(layers) = %q", got)
	}
	identity := "sha256:" + strings.Repeat("a", 64)
	hex, err := LayerHex(identity)
	if err != nil || hex != strings.Repeat("a", 64) {
		t.Fatalf("LayerHex = %q, %v", hex, err)
	}
	for _, bad := range []string{"", "sha256:", "sha256:" + strings.Repeat("A", 64), "sha256:short"} {
		if _, err := LayerHex(bad); err == nil {
			t.Errorf("LayerHex(%q) returned no error", bad)
		}
	}
	dataset, err := LayerDataset("zroot/azkaban/", identity)
	if err != nil || dataset != "zroot/azkaban/layers/"+strings.Repeat("a", 64) {
		t.Errorf("LayerDataset = %q, %v", dataset, err)
	}
	if _, err := LayerDataset("", identity); err == nil {
		t.Error("LayerDataset accepted an empty root")
	}
	if _, err := LayerDataset("root", "bad"); err == nil {
		t.Error("LayerDataset accepted a bad identity")
	}
}

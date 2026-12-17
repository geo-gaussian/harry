package build

import (
	"fmt"
	"regexp"
	"strings"
)

// LayerSnapshotName is the immutable snapshot name on every layer dataset.
const LayerSnapshotName = "layer"

var layerIdentityPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ImageDigest returns the top layer identity, or the base digest when a built
// image has no post-FROM layers.
func ImageDigest(baseDigest string, layers []string) string {
	if len(layers) > 0 {
		return layers[len(layers)-1]
	}
	return baseDigest
}

// LayerHex validates a layer identity and returns its 64-hex dataset component.
func LayerHex(identity string) (string, error) {
	if !layerIdentityPattern.MatchString(identity) {
		return "", fmt.Errorf("layer identity %q must be sha256:<64 lowercase hex>", identity)
	}
	return strings.TrimPrefix(identity, "sha256:"), nil
}

// LayerDataset returns the deterministic dataset path for a layer under root.
func LayerDataset(root, identity string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("layer dataset root is empty")
	}
	component, err := LayerHex(identity)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(root, "/") + "/layers/" + component, nil
}

package jailimage

import (
	"context"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestHelperLayerLookupAndResolveJail(t *testing.T) {
	if _, err := ResolveJail(nil, ""); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("empty jail ref = %v", err)
	}
	fixture := newCommitFixture(t, nil)
	if got, err := ResolveJail([]jail.Jail{fixture.record}, "demo"); err != nil || got.ID != fixture.record.ID {
		t.Fatalf("ResolveJail = %+v, %v", got, err)
	}
	var seenIdentity, seenDataset, seenSnapshot string
	lookup := func(_ context.Context, identity, dataset, snapshot string) (jail.Layer, bool, error) {
		seenIdentity, seenDataset, seenSnapshot = identity, dataset, snapshot
		return jail.Layer{Identity: identity}, true, nil
	}
	if fixture.ops.WithLayerLookup(lookup) != fixture.ops {
		t.Fatal("WithLayerLookup returned another operations value")
	}
	var nilOperations *Operations
	if nilOperations.WithLayerLookup(lookup) != nil {
		t.Fatal("nil WithLayerLookup returned non-nil")
	}
	layer, exists, err := fixture.ops.findLayer(
		context.Background(), "id", "tank/harry/layers/x", "layer",
	)
	if err != nil || !exists || layer.Identity != "id" || seenIdentity != "id" ||
		seenDataset != "tank/harry/layers/x" || seenSnapshot != "layer" {
		t.Fatalf("findLayer custom = %+v %v %v seen=%s/%s/%s",
			layer, exists, err, seenIdentity, seenDataset, seenSnapshot)
	}
	fixture.ops.WithLayerLookup(func(context.Context, string, string, string) (jail.Layer, bool, error) {
		return jail.Layer{}, false, errBoom
	})
	if _, _, err := fixture.ops.findLayer(context.Background(), "id", "ds", "snap"); !errors.Is(
		err, errBoom,
	) {
		t.Fatalf("findLayer error = %v", err)
	}
}

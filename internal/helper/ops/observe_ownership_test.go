package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/state"
)

func observeDispatchAs(
	t *testing.T, registry *Registry, ctx context.Context, uid uint32, operation string, params any,
) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: uid}, registryRequest(operation, string(raw)))
}

func ownershipRecord(kind, id, name string, owner uint32) helper.OwnershipRecord {
	when := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	return helper.OwnershipRecord{
		ID: id, Kind: kind, Name: name, OwnerUID: owner, State: "active",
		CreatedAt: when, UpdatedAt: when,
	}
}

func TestObserveHandlerOwnerVisibilityAndRootAccess(t *testing.T) {
	ctx := context.Background()
	backend := &fakeObserveBackend{
		statsResult: []observe.StatsRecord{{ID: "aaaaaaaaaa", Name: "web"}},
	}
	registry, framework := observeHandlerFixture(t, backend)
	ownership := helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
		Records: []helper.OwnershipRecord{
			ownershipRecord("jail", "aaaaaaaaaa", "web", 1000),
			ownershipRecord("jail", "bbbbbbbbbb", "db", 2000),
			ownershipRecord("volume", "cccccccccc", "data", 1000),
			ownershipRecord("volume", "dddddddddd", "other", 2000),
			ownershipRecord("image", "owned:latest", "owned:latest", 1000),
			ownershipRecord("image", "foreign:latest", "foreign:latest", 2000),
			ownershipRecord("network", "eeeeeeeeee", "net", 1000),
		},
	}
	if err := framework.State().SaveOwnership(ownership); err != nil {
		t.Fatal(err)
	}
	jails := []jail.Jail{
		{ID: "aaaaaaaaaa", Name: "web"},
		{ID: "bbbbbbbbbb", Name: "db"},
		{ID: "ffffffffff", Name: "unowned"},
	}
	images := []jail.Image{
		{ID: "i1", Identity: "owned:latest"},
		{ID: "i2", Identity: "foreign:latest"},
		{ID: "i3", Repository: "owned", Tag: "latest"},
		{ID: "i4", Repository: "foreign", Tag: "latest"},
	}
	volumes := []jail.Volume{
		{ID: "cccccccccc", Name: "data"},
		{ID: "dddddddddd", Name: "other"},
		{ID: "eeeeeeeeee", Name: "unowned"},
	}
	params := helper.ObserveDFParams{
		Images:  state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion, Images: images},
		Jails:   state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: jails},
		Volumes: state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion, Volumes: volumes},
	}

	if _, err := observeDispatchAs(t, registry, ctx, 1000, "observe.df", params); err != nil {
		t.Fatalf("owner df error: %v", err)
	}
	if got := backend.dfParams.Images.Images; len(got) != 2 || got[0].Identity != "owned:latest" ||
		got[1].Repository != "owned" {
		t.Fatalf("owner images = %+v", got)
	}
	if got := backend.dfParams.Jails.Jails; len(got) != 1 || got[0].ID != "aaaaaaaaaa" {
		t.Fatalf("owner jails = %+v", got)
	}
	if got := backend.dfParams.Volumes.Volumes; len(got) != 1 || got[0].Name != "data" {
		t.Fatalf("owner volumes = %+v", got)
	}

	if _, err := observeDispatchAs(t, registry, ctx, 2000, "observe.df", params); err != nil {
		t.Fatalf("foreign df error: %v", err)
	}
	if got := backend.dfParams.Images.Images; len(got) != 2 || got[0].ID != "i2" || got[1].ID != "i4" {
		t.Fatalf("foreign images = %+v", got)
	}
	if got := backend.dfParams.Jails.Jails; len(got) != 1 || got[0].ID != "bbbbbbbbbb" {
		t.Fatalf("foreign jails = %+v", got)
	}
	if got := backend.dfParams.Volumes.Volumes; len(got) != 1 || got[0].Name != "other" {
		t.Fatalf("foreign volumes = %+v", got)
	}

	if _, err := observeDispatchAs(t, registry, ctx, 0, "observe.df", params); err != nil {
		t.Fatalf("root df error: %v", err)
	}
	if len(backend.dfParams.Images.Images) != len(images) || len(backend.dfParams.Jails.Jails) != len(jails) ||
		len(backend.dfParams.Volumes.Volumes) != len(volumes) {
		t.Fatalf("root df params = %+v", backend.dfParams)
	}

	if _, err := observeDispatchAs(t, registry, ctx, 1000, "observe.stats",
		helper.ObserveStatsParams{Jails: jails}); err != nil {
		t.Fatalf("owner stats error: %v", err)
	}
	if got := backend.statsParams.Jails; len(got) != 1 || got[0].ID != "aaaaaaaaaa" {
		t.Fatalf("owner stats jails = %+v", got)
	}
	if _, err := observeDispatchAs(t, registry, ctx, 0, "observe.stats",
		helper.ObserveStatsParams{Jails: jails}); err != nil {
		t.Fatalf("root stats error: %v", err)
	}
	if got := backend.statsParams.Jails; len(got) != len(jails) {
		t.Fatalf("root stats jails = %+v", got)
	}
}

func TestObserveVisibilityHelpersAndUnavailableState(t *testing.T) {
	for _, call := range []*Call{nil, {}, {Framework: &Framework{}}} {
		if _, err := observeVisibilityFor(call); !errors.Is(err, observe.ErrUnavailable) {
			t.Fatalf("visibility for %+v = %v", call, err)
		}
	}
	view := observeVisibility{}
	if view.filterJails(nil) != nil || view.filterImages(nil) != nil || view.filterVolumes(nil) != nil {
		t.Fatal("empty filters changed nil slices")
	}
	if view.matches(nil, "", "missing") || view.matches(map[string]struct{}{"a": {}}, "a") != true {
		t.Fatal("matches mismatch")
	}
	root := observeVisibility{root: true}
	jails := []jail.Jail{{ID: "a"}}
	if len(root.filterJails(jails)) != 1 || len(root.filterImages([]jail.Image{{}})) != 1 ||
		len(root.filterVolumes([]jail.Volume{{}})) != 1 {
		t.Fatal("root filters dropped records")
	}

	ctx := context.Background()
	backend := &fakeObserveBackend{}
	framework, _, dir := testFramework(t)
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&ObserveHandler{backend: backend}).Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"observe.stats", "observe.df"} {
		_, err := observeDispatchAs(t, registry, ctx, 1000, operation, map[string]any{})
		if errorCodeOf(err) != protocol.CodeUnavailable {
			t.Fatalf("%s corrupt ownership error = %v", operation, err)
		}
	}
}

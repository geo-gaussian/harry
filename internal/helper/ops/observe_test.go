package ops

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeObserveBackend struct {
	statsParams helper.ObserveStatsParams
	statsResult []observe.StatsRecord
	statsErr    error
	dfParams    helper.ObserveDFParams
	dfPolicy    *helper.Policy
	dfResult    observe.DiskUsage
	dfErr       error
	sysParams   helper.ObserveSystemParams
	sysPolicy   *helper.Policy
	sysResult   observe.HostInfo
	sysErr      error
}

func (f *fakeObserveBackend) Stats(
	_ context.Context, params helper.ObserveStatsParams,
) ([]observe.StatsRecord, error) {
	f.statsParams = params
	return f.statsResult, f.statsErr
}

func (f *fakeObserveBackend) DiskUsage(
	_ context.Context, params helper.ObserveDFParams, policy *helper.Policy,
) (observe.DiskUsage, error) {
	f.dfParams, f.dfPolicy = params, policy
	return f.dfResult, f.dfErr
}

func (f *fakeObserveBackend) HostInfo(
	_ context.Context, params helper.ObserveSystemParams, policy *helper.Policy,
) (observe.HostInfo, error) {
	f.sysParams, f.sysPolicy = params, policy
	return f.sysResult, f.sysErr
}

func observeHandlerFixture(
	t *testing.T, backend observeBackend,
) (*Registry, *Framework) {
	t.Helper()
	framework, _, _ := testFramework(t)
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &ObserveHandler{backend: backend}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry, framework
}

func observeDispatch(
	t *testing.T, registry *Registry, ctx context.Context, operation string, params any,
) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest(operation, string(raw)))
}

func TestObserveHandlerConstructionAndRegistration(t *testing.T) {
	if _, err := NewObserveHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewObserveHandler(runner.NewFake())
	if err != nil || handler == nil {
		t.Fatalf("NewObserveHandler = %v, %v", handler, err)
	}
	backend, ok := handler.backend.(*observeOperations)
	if !ok || backend.runner == nil || backend.datasets == nil || backend.prober == nil {
		t.Fatalf("backend = %#v", handler.backend)
	}
	var nilHandler *ObserveHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&ObserveHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	registry, _ := observeHandlerFixture(t, &fakeObserveBackend{})
	if err := (&ObserveHandler{backend: &fakeObserveBackend{}}).Register(registry); err == nil {
		t.Fatal("duplicate observe registration accepted")
	}
}

func TestObserveHandlerOperations(t *testing.T) {
	ctx := context.Background()
	backend := &fakeObserveBackend{
		statsResult: []observe.StatsRecord{{ID: "abcdef0123", Name: "web"}},
		dfResult: observe.DiskUsage{
			Images: observe.UsageSection{Name: "images", Status: observe.StatusAvailable},
		},
		sysResult: observe.HostInfo{
			Version: observe.InfoValue{Value: "v1", Status: observe.StatusAvailable},
		},
	}
	registry, framework := observeHandlerFixture(t, backend)
	result, err := observeDispatch(t, registry, ctx, "observe.stats", helper.ObserveStatsParams{
		Jails: []jail.Jail{{ID: "abcdef0123", Name: "web"}}, Refs: []string{"web"}, All: true,
	})
	if err != nil || len(result.(helper.ObserveStatsResult).Records) != 1 ||
		backend.statsParams.Refs[0] != "web" || !backend.statsParams.All {
		t.Fatalf("stats = %+v, %v params=%+v", result, err, backend.statsParams)
	}
	result, err = observeDispatch(t, registry, ctx, "observe.df", helper.ObserveDFParams{
		Images: state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion},
	})
	if err != nil || result.(helper.ObserveDFResult).Usage.Images.Name != "images" ||
		backend.dfPolicy != framework.Policy() {
		t.Fatalf("df = %+v, %v", result, err)
	}
	result, err = observeDispatch(t, registry, ctx, "observe.system", helper.ObserveSystemParams{
		Version: "v1",
	})
	if err != nil || result.(helper.ObserveSystemResult).Info.Version.Value != "v1" ||
		backend.sysParams.Version != "v1" || backend.sysPolicy != framework.Policy() {
		t.Fatalf("system = %+v, %v", result, err)
	}
	for _, operation := range []string{"observe.stats", "observe.df", "observe.system"} {
		if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
			registryRequest(operation, `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
			t.Fatalf("%s decode error = %v", operation, err)
		}
	}
	backend.statsErr = observe.ErrJailNotFound
	if _, err := observeDispatch(t, registry, ctx, "observe.stats",
		helper.ObserveStatsParams{}); errorCodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("stats error = %v", err)
	}
	backend.dfErr = observe.ErrHostInfoUnavailable
	if _, err := observeDispatch(t, registry, ctx, "observe.df",
		helper.ObserveDFParams{}); errorCodeOf(err) != protocol.CodeUnavailable {
		t.Fatalf("df error = %v", err)
	}
	backend.sysErr = context.DeadlineExceeded
	if _, err := observeDispatch(t, registry, ctx, "observe.system",
		helper.ObserveSystemParams{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("system error = %v", err)
	}
}

func TestObserveOperationErrorMapping(t *testing.T) {
	if observeOperationError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "detail"}
	if got := observeOperationError(detail); got != detail {
		t.Fatalf("detail passthrough = %v", got)
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		if got := observeOperationError(err); !errors.Is(got, err) {
			t.Fatalf("context map %v = %v", err, got)
		}
	}
	for _, tc := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{observe.ErrJailNotFound, protocol.CodeNotFound},
		{observe.ErrInvalidOptions, protocol.CodeInvalidArgument},
		{observe.ErrHostInfoUnavailable, protocol.CodeUnavailable},
		{observe.ErrUnavailable, protocol.CodeUnavailable},
		{zfs.ErrNotFound, protocol.CodeNotFound},
		{zfs.ErrPermission, protocol.CodeUnauthorized},
		{zfs.ErrBusy, protocol.CodeBusy},
		{errors.New("plain"), protocol.CodeInternal},
	} {
		if got := observeOperationError(tc.err); errorCodeOf(got) != tc.code {
			t.Fatalf("map %v = %v, want %s", tc.err, got, tc.code)
		}
	}
}

type observeTestZFS struct {
	zfs.Manager
	used    string
	err     error
	listErr error
}

func (z *observeTestZFS) List(context.Context) ([]string, error) {
	return []string{"tank/harry"}, z.listErr
}

func (z *observeTestZFS) GetProperty(_ context.Context, _, key string) (string, error) {
	if key != "used" {
		return "", errors.New("unexpected key")
	}
	return z.used, z.err
}

func TestObserveRequestStoreAndProductionBackend(t *testing.T) {
	ctx := context.Background()
	store := &observeRequestStore{
		images:  state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion},
		jails:   state.JailsFile{SchemaVersion: state.JailsSchemaVersion},
		volumes: state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion},
	}
	if _, err := store.LoadImages(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadJails(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadVolumes(ctx); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.LoadImages(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled LoadImages = %v", err)
	}
	if _, err := store.LoadJails(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled LoadJails = %v", err)
	}
	if _, err := store.LoadVolumes(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled LoadVolumes = %v", err)
	}
	datasets := &observeTestZFS{used: "10"}
	operations := &observeOperations{
		runner: runner.NewFake(), datasets: datasets, prober: observeTestProber{},
	}
	records, err := operations.Stats(ctx, helper.ObserveStatsParams{
		Jails: []jail.Jail{{ID: "abcdef0123", Name: "web", State: jail.StateStopped}},
		Refs:  []string{"web"},
	})
	if err != nil || len(records) != 1 || records[0].Name != "web" {
		t.Fatalf("Stats stopped = %+v, %v", records, err)
	}
	records, err = operations.Stats(ctx, helper.ObserveStatsParams{
		Jails: []jail.Jail{{ID: "abcdef0123", Name: "web", State: jail.StateRunning}},
	})
	if err != nil || len(records) != 1 || records[0].CPU.Usage != observe.Unavailable {
		t.Fatalf("Stats running list failure = %+v, %v", records, err)
	}
	policy := &helper.Policy{Version: helper.PolicyVersion, Managed: helper.ManagedRoots{
		Datasets: []string{"tank/harry"},
	}}
	usage, err := operations.DiskUsage(ctx, helper.ObserveDFParams{
		Images: state.ImagesFile{Images: []jail.Image{{
			ID: "img", Identity: "img", Dataset: "tank/harry/images/img",
		}}},
		Jails:   state.JailsFile{},
		Volumes: state.VolumesFile{},
	}, policy)
	if err != nil || usage.Images.TotalBytes != 10 {
		t.Fatalf("DiskUsage = %+v, %v", usage, err)
	}
	_, err = operations.DiskUsage(ctx, helper.ObserveDFParams{
		Images: state.ImagesFile{Images: []jail.Image{{
			ID: "img", Identity: "img", Dataset: "other/images/img",
		}}},
	}, policy)
	if errorCodeOf(err) != protocol.CodeUnauthorized {
		t.Fatalf("unmanaged DiskUsage = %v", err)
	}
	if _, err := (observeZFS{Manager: datasets}).GetProperty(ctx, "tank/harry", "used"); errorCodeOf(
		err,
	) != protocol.CodeUnauthorized {
		t.Fatalf("nil policy GetProperty = %v", err)
	}
	info, err := operations.HostInfo(ctx, helper.ObserveSystemParams{Version: "v1"}, policy)
	if err != nil || info.Version.Value != "v1" || info.Release.Value != "14.5-RELEASE" {
		t.Fatalf("HostInfo = %+v, %v", info, err)
	}
	datasets.listErr = errors.New("list")
	operations.datasets = datasets
	if _, err := operations.HostInfo(ctx, helper.ObserveSystemParams{}, policy); err != nil {
		t.Fatalf("HostInfo list failure = %v", err)
	}
}

type observeTestProber struct{}

func (observeTestProber) Probe(context.Context) (host.Version, error) {
	return host.Version{
		InstalledKernel: "14.5-RELEASE-p5", RunningKernel: "14.5-RELEASE",
		InstalledUserland: "14.5-RELEASE", Machine: "amd64",
	}, nil
}

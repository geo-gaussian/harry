package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/state"
)

type observeClientStore struct {
	state.Store
	images     state.ImagesFile
	jails      state.JailsFile
	volumes    state.VolumesFile
	imagesErr  error
	jailsErr   error
	volumesErr error
}

func (s *observeClientStore) LoadImages(context.Context) (state.ImagesFile, error) {
	return s.images, s.imagesErr
}

func (s *observeClientStore) LoadJails(context.Context) (state.JailsFile, error) {
	return s.jails, s.jailsErr
}

func (s *observeClientStore) LoadVolumes(context.Context) (state.VolumesFile, error) {
	return s.volumes, s.volumesErr
}

func newObserveTestStore() *observeClientStore {
	return &observeClientStore{
		images: state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion,
			Images: []jail.Image{{ID: "img", Identity: "img"}}},
		jails: state.JailsFile{SchemaVersion: state.JailsSchemaVersion,
			Jails: []jail.Jail{{ID: "abcdef0123", Name: "web"}}},
		volumes: state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion,
			Volumes: []jail.Volume{{ID: "1234567890", Name: "data"}}},
	}
}

func TestClientObserveOperations(t *testing.T) {
	var requests []protocol.Request
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		requests = append(requests, request)
		fail := func(code protocol.ErrorCode) {
			writeProto(conn, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
				Error: &protocol.ErrorDetail{Code: code, Message: "failure"},
			})
		}
		switch request.Operation {
		case "observe.stats":
			var params ObserveStatsParams
			_ = json.Unmarshal(request.Params, &params)
			if len(params.Refs) > 0 && params.Refs[0] == "missing" {
				fail(protocol.CodeNotFound)
				return
			}
			writeProto(conn, response(request.ID,
				`{"records":[{"id":"abcdef0123","name":"web","state":"running",`+
					`"cpu":{"usage":"0.50%","limit":"unavailable"}}]}`))
		case "observe.df":
			var params ObserveDFParams
			_ = json.Unmarshal(request.Params, &params)
			if len(params.Images.Images) > 0 && params.Images.Images[0].ID == "unavailable" {
				fail(protocol.CodeUnavailable)
				return
			}
			writeProto(conn, response(request.ID,
				`{"usage":{"images":{"name":"images","status":"available","total":"0 B",`+
					`"reclaimable":"0 B","items":[]}}}`))
		case "observe.system":
			var params ObserveSystemParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Version == "unavailable" {
				fail(protocol.CodeUnavailable)
				return
			}
			if params.Version == "internal" {
				fail(protocol.CodeInternal)
				return
			}
			writeProto(conn, response(request.ID,
				`{"info":{"version":{"value":"`+params.Version+`","status":"available"}}}`))
		default:
			fail(protocol.CodeUnknownOperation)
		}
	})
	store := newObserveTestStore()
	if _, err := NewObserveClient(nil, store, "v1"); err == nil {
		t.Fatal("nil client accepted")
	}
	if _, err := NewObserveClient(client, nil, "v1"); err == nil {
		t.Fatal("nil store accepted")
	}
	observeClient, err := NewObserveClient(client, store, "v1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	records, err := observeClient.Stats(ctx, []string{"web"}, true)
	if err != nil || len(records) != 1 || records[0].Name != "web" ||
		records[0].CPU.Usage != "0.50%" {
		t.Fatalf("Stats = %+v, %v", records, err)
	}
	if _, err := observeClient.Stats(ctx, []string{"missing"}, false); !errors.Is(
		err, observe.ErrJailNotFound,
	) {
		t.Fatalf("Stats missing = %v", err)
	}
	usage, err := observeClient.DiskUsage(ctx)
	if err != nil || usage.Images.Name != "images" {
		t.Fatalf("DiskUsage = %+v, %v", usage, err)
	}
	store.images.Images = []jail.Image{{ID: "unavailable"}}
	if _, err := observeClient.DiskUsage(ctx); !errors.Is(err, observe.ErrUnavailable) {
		t.Fatalf("DiskUsage unavailable = %v", err)
	}
	store.images.Images = []jail.Image{{ID: "img", Identity: "img"}}
	info, err := observeClient.HostInfo(ctx)
	if err != nil || info.Version.Value != "v1" {
		t.Fatalf("HostInfo = %+v, %v", info, err)
	}
	unavailableClient, _ := NewObserveClient(client, store, "unavailable")
	if _, err := unavailableClient.HostInfo(ctx); !errors.Is(err, observe.ErrHostInfoUnavailable) {
		t.Fatalf("HostInfo unavailable = %v", err)
	}
	internalClient, _ := NewObserveClient(client, store, "internal")
	if _, err := internalClient.HostInfo(ctx); !errors.Is(err, observe.ErrUnavailable) {
		t.Fatalf("HostInfo internal = %v", err)
	}
	var statsParams ObserveStatsParams
	if err := json.Unmarshal(requests[0].Params, &statsParams); err != nil {
		t.Fatal(err)
	}
	if statsParams.Jails[0].Name != "web" || statsParams.Refs[0] != "web" || !statsParams.All {
		t.Fatalf("stats params = %+v", statsParams)
	}
	var dfParams ObserveDFParams
	if err := json.Unmarshal(requests[2].Params, &dfParams); err != nil {
		t.Fatal(err)
	}
	if dfParams.Images.Images[0].ID != "img" || dfParams.Jails.Jails[0].Name != "web" ||
		dfParams.Volumes.Volumes[0].Name != "data" {
		t.Fatalf("df params = %+v", dfParams)
	}
	var systemParams ObserveSystemParams
	if err := json.Unmarshal(requests[4].Params, &systemParams); err != nil {
		t.Fatal(err)
	}
	if systemParams.Version != "v1" {
		t.Fatalf("system params = %+v", systemParams)
	}
	store.imagesErr = errors.New("images")
	if _, err := observeClient.DiskUsage(ctx); err == nil || !strings.Contains(err.Error(), "loading images") {
		t.Fatalf("images error = %v", err)
	}
	store.imagesErr = nil
	store.jailsErr = errors.New("jails")
	if _, err := observeClient.DiskUsage(ctx); err == nil || !strings.Contains(err.Error(), "loading jails") {
		t.Fatalf("jails error = %v", err)
	}
	if _, err := observeClient.Stats(ctx, nil, false); err == nil ||
		!strings.Contains(err.Error(), "loading jails") {
		t.Fatalf("Stats store error = %v", err)
	}
	store.jailsErr = nil
	store.volumesErr = errors.New("volumes")
	if _, err := observeClient.DiskUsage(ctx); err == nil || !strings.Contains(err.Error(), "loading volumes") {
		t.Fatalf("volumes error = %v", err)
	}
	var nilClient *ClientObserve
	if _, err := nilClient.Stats(ctx, nil, false); err == nil {
		t.Fatal("nil receiver Stats succeeded")
	}
	if _, err := nilClient.DiskUsage(ctx); err == nil {
		t.Fatal("nil receiver DiskUsage succeeded")
	}
	if _, err := nilClient.HostInfo(ctx); err == nil {
		t.Fatal("nil receiver HostInfo succeeded")
	}
	empty := &ClientObserve{}
	if _, err := empty.Stats(ctx, nil, false); err == nil {
		t.Fatal("empty Stats succeeded")
	}
	if _, err := empty.DiskUsage(ctx); err == nil {
		t.Fatal("empty DiskUsage succeeded")
	}
	if _, err := empty.HostInfo(ctx); err == nil {
		t.Fatal("empty HostInfo succeeded")
	}
}

func TestObserveClientErrorMappingAndUnavailable(t *testing.T) {
	if mapObserveClientError(nil, "observe.stats") != nil {
		t.Fatal("nil error mapped")
	}
	plain := errors.New("plain")
	if err := mapObserveClientError(plain, "observe.stats"); !errors.Is(err, plain) {
		t.Fatalf("plain map = %v", err)
	}
	unmapped := protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unmapped"}
	if err := mapObserveClientError(unmapped, "observe.stats"); err != unmapped {
		t.Fatalf("unmapped detail = %v", err)
	}
	for _, tc := range []struct {
		operation string
		code      protocol.ErrorCode
		want      error
	}{
		{"observe.stats", protocol.CodeInvalidArgument, observe.ErrInvalidOptions},
		{"observe.stats", protocol.CodeInvalidPath, observe.ErrInvalidOptions},
		{"observe.stats", protocol.CodeNotFound, observe.ErrJailNotFound},
		{"observe.df", protocol.CodeNotFound, observe.ErrUnavailable},
		{"observe.stats", protocol.CodeUnavailable, observe.ErrUnavailable},
		{"observe.system", protocol.CodeUnavailable, observe.ErrHostInfoUnavailable},
		{"observe.df", protocol.CodeUnauthorized, observe.ErrUnavailable},
		{"observe.df", protocol.CodeNotOwner, observe.ErrUnavailable},
		{"observe.df", protocol.CodeConflict, observe.ErrUnavailable},
		{"observe.df", protocol.CodeBusy, observe.ErrUnavailable},
		{"observe.df", protocol.CodeInternal, observe.ErrUnavailable},
	} {
		if err := mapObserveClientError(protocol.ErrorDetail{Code: tc.code}, tc.operation); !errors.Is(
			err, tc.want,
		) {
			t.Fatalf("map %s %s = %v, want %v", tc.operation, tc.code, err, tc.want)
		}
	}
	missing, _ := NewClient(ClientOptions{SocketPath: "/tmp/hp-observe-missing.sock"})
	observeClient, _ := NewObserveClient(missing, newObserveTestStore(), "v1")
	if _, err := observeClient.Stats(context.Background(), nil, false); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing helper Stats = %v", err)
	}
	if _, err := observeClient.DiskUsage(context.Background()); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing helper DiskUsage = %v", err)
	}
	if _, err := observeClient.HostInfo(context.Background()); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing helper HostInfo = %v", err)
	}
}

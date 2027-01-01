package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func TestClientNetworkOperations(t *testing.T) {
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
		case "network.create":
			var params NetworkCreateParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Name == "conflict" {
				fail(protocol.CodeConflict)
				return
			}
			writeProto(conn, response(request.ID,
				`{"network":{"id":"abcdef0123","name":"app","driver":"bridge",`+
					`"subnet":"10.50.0.0/24","gateway":"10.50.0.1","bridge":"harryabcdef01",`+
					`"owner_uid":1000,"created_at":"2026-12-28T12:00:00Z"}}`))
		case "network.inspect":
			var params NetworkInspectParams
			_ = json.Unmarshal(request.Params, &params)
			if len(params.Refs) > 0 && params.Refs[0] == "missing" {
				fail(protocol.CodeNotFound)
				return
			}
			writeProto(conn, response(request.ID,
				`{"networks":[{"id":"abcdef0123","name":"app"}]}`))
		case "network.list":
			writeProto(conn, response(request.ID,
				`{"networks":[{"id":"abcdef0123","name":"app","subnet":"10.50.0.0/24"},`+
					`{"id":"1234567890","name":"db"}]}`))
		case "network.remove":
			var params NetworkRemoveParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Ref == "in-use" {
				fail(protocol.CodeConflict)
				return
			}
			if params.Ref == "forbidden" {
				fail(protocol.CodeNotOwner)
				return
			}
			writeProto(conn, response(request.ID,
				`{"network":{"id":"abcdef0123","name":"app"}}`))
		default:
			fail(protocol.CodeUnknownOperation)
		}
	})
	if _, err := NewNetworkClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
	networkClient, err := NewNetworkClient(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	record, err := networkClient.Create(ctx, NetworkCreateParams{
		Name: "app", Subnet: "10.50.0.0/24", Gateway: "10.50.0.1",
	})
	if err != nil || record.Name != "app" || record.Bridge != "harryabcdef01" {
		t.Fatalf("Create = %+v, %v", record, err)
	}
	if _, err := networkClient.Create(ctx, NetworkCreateParams{Name: "conflict"}); !errors.Is(err, ErrNetworkConflict) {
		t.Fatalf("Create conflict = %v", err)
	}
	records, err := networkClient.Inspect(ctx, []string{"app"})
	if err != nil || len(records) != 1 || records[0].Name != "app" {
		t.Fatalf("Inspect = %+v, %v", records, err)
	}
	if _, err := networkClient.Inspect(ctx, []string{"missing"}); !errors.Is(err, ErrNetworkNotFound) {
		t.Fatalf("Inspect missing = %v", err)
	}
	records, err = networkClient.List(ctx)
	if err != nil || len(records) != 2 || records[1].Name != "db" {
		t.Fatalf("List = %+v, %v", records, err)
	}
	removed, err := networkClient.Remove(ctx, "app")
	if err != nil || removed.ID != "abcdef0123" {
		t.Fatalf("Remove = %+v, %v", removed, err)
	}
	if _, err := networkClient.Remove(ctx, "in-use"); !errors.Is(err, ErrNetworkConflict) {
		t.Fatalf("Remove in-use = %v", err)
	}
	if _, err := networkClient.Remove(ctx, "forbidden"); !errors.Is(err, ErrNetworkPermission) {
		t.Fatalf("Remove forbidden = %v", err)
	}
	var createParams NetworkCreateParams
	_ = json.Unmarshal(requests[0].Params, &createParams)
	if createParams.Name != "app" || createParams.Gateway != "10.50.0.1" {
		t.Fatalf("create params = %+v", createParams)
	}
	var inspectParams NetworkInspectParams
	_ = json.Unmarshal(requests[2].Params, &inspectParams)
	if len(inspectParams.Refs) != 1 || inspectParams.Refs[0] != "app" {
		t.Fatalf("inspect params = %+v", inspectParams)
	}
	var removeParams NetworkRemoveParams
	_ = json.Unmarshal(requests[5].Params, &removeParams)
	if removeParams.Ref != "app" {
		t.Fatalf("remove params = %+v", removeParams)
	}
	ensured, err := networkClient.EnsureDefaultNetwork(ctx, "app", "10.50.0.0/24")
	if err != nil || ensured.Name != "app" {
		t.Fatalf("EnsureDefaultNetwork existing = %+v, %v", ensured, err)
	}
	requestsBefore := len(requests)
	ensured, err = networkClient.EnsureDefaultNetwork(ctx, "app", "10.60.0.0/24")
	if err != nil || ensured.Name != "app" || len(requests) != requestsBefore+2 {
		t.Fatalf("EnsureDefaultNetwork replace = %+v, %v requests=%d", ensured, err, len(requests))
	}
	var ensureParams NetworkCreateParams
	_ = json.Unmarshal(requests[len(requests)-1].Params, &ensureParams)
	if ensureParams.Name != "app" || ensureParams.Subnet != "10.60.0.0/24" ||
		!ensureParams.ReplaceDefault {
		t.Fatalf("replace params = %+v", ensureParams)
	}
	if _, err := networkClient.EnsureDefaultNetwork(ctx, "conflict", "10.50.0.0/24"); !errors.Is(
		err, ErrNetworkConflict) {
		t.Fatalf("EnsureDefaultNetwork create error = %v", err)
	}
	if ensured, err = networkClient.EnsureDefaultNetwork(ctx, "new", "10.90.0.0/24"); err != nil ||
		ensured.Name != "app" {
		t.Fatalf("EnsureDefaultNetwork create = %+v, %v", ensured, err)
	}
	ensureParams = NetworkCreateParams{}
	_ = json.Unmarshal(requests[len(requests)-1].Params, &ensureParams)
	if ensureParams.Name != "new" || ensureParams.Subnet != "10.90.0.0/24" ||
		ensureParams.ReplaceDefault {
		t.Fatalf("ensure params = %+v", ensureParams)
	}
}

func TestClientNetworkMembershipOperations(t *testing.T) {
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
		case "network.connect":
			var params NetworkConnectParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Jail == "conflict" {
				fail(protocol.CodeConflict)
				return
			}
			writeProto(conn, response(request.ID,
				`{"network":{"id":"abcdef0123","name":"app"},"membership":{`+
					`"id":"b1b2c3d4e5","network_id":"abcdef0123","jail_id":"aaaaaaaaaa",`+
					`"ip_address":"10.50.0.2","epair_host":"hvb1b2c3d4a","epair_jail":"hvb1b2c3d4b",`+
					`"state":"active"}}`))
		case "network.disconnect":
			var params NetworkDisconnectParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Jail == "missing" {
				fail(protocol.CodeNotFound)
				return
			}
			writeProto(conn, response(request.ID,
				`{"network":{"id":"abcdef0123","name":"app"},"membership":{`+
					`"id":"b1b2c3d4e5","network_id":"abcdef0123","jail_id":"aaaaaaaaaa",`+
					`"ip_address":"10.50.0.2","state":"active"}}`))
		case "network.prune":
			var params NetworkPruneParams
			_ = json.Unmarshal(request.Params, &params)
			if len(params.Labels) == 1 && params.Labels[0].Value == "conflict" {
				fail(protocol.CodeConflict)
				return
			}
			writeProto(conn, response(request.ID,
				`{"removed":[{"id":"abcdef0123","name":"app"}],"failed":["busy"]}`))
		default:
			fail(protocol.CodeUnknownOperation)
		}
	})
	networkClient, err := NewNetworkClient(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	network, membership, err := networkClient.Connect(ctx, NetworkConnectParams{
		Network: "app", Jail: "web", IPAddress: "10.50.0.2", Aliases: []string{"web"},
	})
	if err != nil || network.ID != "abcdef0123" || membership.ID != "b1b2c3d4e5" ||
		membership.IPAddress != "10.50.0.2" {
		t.Fatalf("Connect = %+v, %+v, %v", network, membership, err)
	}
	conflictParams := NetworkConnectParams{Network: "app", Jail: "conflict"}
	if _, _, err := networkClient.Connect(ctx, conflictParams); !errors.Is(err, ErrNetworkConflict) {
		t.Fatalf("Connect conflict = %v", err)
	}
	network, membership, err = networkClient.Disconnect(ctx, NetworkDisconnectParams{
		Network: "app", Jail: "web", Force: true,
	})
	if err != nil || network.ID != "abcdef0123" || membership.ID != "b1b2c3d4e5" {
		t.Fatalf("Disconnect = %+v, %+v, %v", network, membership, err)
	}
	if _, _, err := networkClient.Disconnect(ctx, NetworkDisconnectParams{
		Network: "app", Jail: "missing",
	}); !errors.Is(err, ErrNetworkNotFound) {
		t.Fatalf("Disconnect missing = %v", err)
	}
	pruneParams := NetworkPruneParams{Labels: []NetworkLabelFilter{{
		Key: "role", Value: "backend", HasValue: true,
	}}}
	pruned, err := networkClient.Prune(ctx, pruneParams)
	if err != nil || len(pruned.Removed) != 1 || pruned.Removed[0].ID != "abcdef0123" ||
		len(pruned.Failed) != 1 || pruned.Failed[0] != "busy" {
		t.Fatalf("Prune = %+v, %v", pruned, err)
	}
	conflictPrune := NetworkPruneParams{Labels: []NetworkLabelFilter{{
		Key: "role", Value: "conflict", HasValue: true,
	}}}
	if _, err := networkClient.Prune(ctx, conflictPrune); !errors.Is(err, ErrNetworkConflict) {
		t.Fatalf("Prune conflict = %v", err)
	}
	var connectParams NetworkConnectParams
	_ = json.Unmarshal(requests[0].Params, &connectParams)
	if connectParams.Network != "app" || connectParams.Jail != "web" ||
		len(connectParams.Aliases) != 1 {
		t.Fatalf("connect params = %+v", connectParams)
	}
	var disconnectParams NetworkDisconnectParams
	_ = json.Unmarshal(requests[2].Params, &disconnectParams)
	if disconnectParams.Network != "app" || disconnectParams.Jail != "web" || !disconnectParams.Force {
		t.Fatalf("disconnect params = %+v", disconnectParams)
	}
	var capturedPrune NetworkPruneParams
	_ = json.Unmarshal(requests[4].Params, &capturedPrune)
	if len(capturedPrune.Labels) != 1 || capturedPrune.Labels[0].Key != "role" ||
		!capturedPrune.Labels[0].HasValue || capturedPrune.Labels[0].Value != "backend" {
		t.Fatalf("prune params = %+v", capturedPrune)
	}
}

func TestClientNetworkNilReceiverAndHelperUnavailable(t *testing.T) {
	ctx := context.Background()
	empty := &ClientNetwork{}
	var nilClient *ClientNetwork
	for _, configured := range []*ClientNetwork{empty, nilClient} {
		if _, err := configured.Create(ctx, NetworkCreateParams{}); err == nil {
			t.Fatal("Create accepted empty client")
		}
		if _, err := configured.Inspect(ctx, []string{"app"}); err == nil {
			t.Fatal("Inspect accepted empty client")
		}
		if _, err := configured.List(ctx); err == nil {
			t.Fatal("List accepted empty client")
		}
		if _, err := configured.EnsureDefaultNetwork(ctx, "harry", "10.0.0.0/24"); err == nil {
			t.Fatal("EnsureDefaultNetwork accepted empty client")
		}
		if _, err := configured.Remove(ctx, "app"); err == nil {
			t.Fatal("Remove accepted empty client")
		}
		if _, _, err := configured.Connect(ctx, NetworkConnectParams{}); err == nil {
			t.Fatal("Connect accepted empty client")
		}
		if _, _, err := configured.Disconnect(ctx, NetworkDisconnectParams{}); err == nil {
			t.Fatal("Disconnect accepted empty client")
		}
		if _, err := configured.Prune(ctx, NetworkPruneParams{}); err == nil {
			t.Fatal("Prune accepted empty client")
		}
	}
	missing, _ := NewClient(ClientOptions{SocketPath: "/tmp/hp-network-missing.sock"})
	networkClient, _ := NewNetworkClient(missing)
	if _, err := networkClient.Create(ctx, NetworkCreateParams{Name: "app"}); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("missing Create = %v", err)
	}
	if _, err := networkClient.Inspect(ctx, []string{"app"}); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("missing Inspect = %v", err)
	}
	if _, err := networkClient.List(ctx); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("missing List = %v", err)
	}
	if _, err := networkClient.Remove(ctx, "app"); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("missing Remove = %v", err)
	}
	if _, _, err := networkClient.Connect(ctx, NetworkConnectParams{}); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing Connect = %v", err)
	}
	if _, _, err := networkClient.Disconnect(ctx, NetworkDisconnectParams{}); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing Disconnect = %v", err)
	}
	if _, err := networkClient.Prune(ctx, NetworkPruneParams{}); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing Prune = %v", err)
	}
}

func TestNetworkClientErrorMapping(t *testing.T) {
	if mapNetworkClientError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	plain := errors.New("plain")
	if err := mapNetworkClientError(plain); !errors.Is(err, plain) {
		t.Fatalf("plain map = %v", err)
	}
	unmapped := protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unmapped"}
	if err := mapNetworkClientError(unmapped); err != unmapped {
		t.Fatalf("unmapped detail = %v", err)
	}
	for _, testCase := range []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeInvalidArgument, vnet.ErrInvalidNetwork},
		{protocol.CodeInvalidPath, vnet.ErrInvalidNetwork},
		{protocol.CodeNotFound, ErrNetworkNotFound},
		{protocol.CodeConflict, ErrNetworkConflict},
		{protocol.CodeUnauthorized, ErrNetworkPermission},
		{protocol.CodeNotOwner, ErrNetworkPermission},
		{protocol.CodeUnavailable, ErrNetworkUnavailable},
		{protocol.CodeBusy, ErrNetworkUnavailable},
		{protocol.CodeInternal, ErrNetworkUnavailable},
	} {
		if err := mapNetworkClientError(protocol.ErrorDetail{Code: testCase.code}); !errors.Is(err, testCase.want) {
			t.Fatalf("map %s = %v, want %v", testCase.code, err, testCase.want)
		}
	}
}

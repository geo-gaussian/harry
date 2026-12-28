package ops

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func registryRequest(operation, params string) protocol.Request {
	return protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version, ID: "req-1",
		Operation: operation, Params: json.RawMessage(params),
	}
}

func TestRegistryRegistrationAndDispatch(t *testing.T) {
	framework, _, _ := testFramework(t)
	if _, err := NewRegistry(nil); err == nil {
		t.Fatal("nil framework registry accepted")
	}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	if err := (*Registry)(nil).Register("helper.info", HandlerFunc(nil)); err == nil {
		t.Fatal("nil registry accepted handler")
	}
	handler := HandlerFunc(func(ctx context.Context, call *Call) (any, error) {
		var params struct {
			Name string `json:"name"`
		}
		if err := call.Decode(&params); err != nil {
			return nil, err
		}
		if call.Peer.UID != 1000 || call.Framework != framework || params.Name != "demo" {
			return nil, errors.New("unexpected call")
		}
		return map[string]string{"name": params.Name}, nil
	})
	if err := registry.Register("bad.operation", handler); err == nil {
		t.Fatal("unknown operation registered")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnknownOperation {
		t.Fatalf("unknown operation error = %v", err)
	}
	if err := registry.Register("helper.info", nil); err == nil {
		t.Fatal("nil handler registered")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeInvalidArgument {
		t.Fatalf("nil handler error = %v", err)
	}
	if err := registry.Register("helper.info", handler); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register("helper.info", handler); err == nil {
		t.Fatal("duplicate operation registered")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeConflict {
		t.Fatalf("duplicate operation error = %v", err)
	}
	if _, err := (*Registry)(nil).Dispatch(
		context.Background(), helper.PeerIdentity{}, registryRequest("helper.info", `{}`),
	); err == nil {
		t.Fatal("nil registry dispatched")
	}
	result, err := registry.Dispatch(context.Background(), helper.PeerIdentity{UID: 1000},
		registryRequest("helper.info", `{"name":"demo"}`))
	if err != nil || result.(map[string]string)["name"] != "demo" {
		t.Fatalf("Dispatch() = %#v, %v", result, err)
	}
	if _, err := registry.Dispatch(context.Background(), helper.PeerIdentity{},
		registryRequest("helper.info", `{"name":1}`)); err == nil {
		t.Fatal("invalid params dispatched")
	}
	badRequest := registryRequest("helper.info", `{}`)
	badRequest.Kind = protocol.KindResponse
	if _, err := registry.Dispatch(context.Background(), helper.PeerIdentity{}, badRequest); err == nil {
		t.Fatal("invalid request dispatched")
	}
	unregistered := registryRequest("helper.repair", `{}`)
	if _, err := registry.Dispatch(context.Background(), helper.PeerIdentity{}, unregistered); err == nil {
		t.Fatal("unregistered operation dispatched")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnknownOperation {
		t.Fatalf("unregistered error = %v", err)
	}
}

func TestRegistryBind(t *testing.T) {
	framework, _, _ := testFramework(t)
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := HandlerFunc(func(context.Context, *Call) (any, error) {
		return map[string]bool{"ok": true}, nil
	})
	if err := registry.Register("helper.info", handler); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register("helper.repair", handler); err != nil {
		t.Fatal(err)
	}
	if err := (*Registry)(nil).Bind(nil); err == nil {
		t.Fatal("nil registry bound")
	}
	if err := registry.Bind(nil); err == nil {
		t.Fatal("nil dispatcher bound")
	}
	dispatcher := helper.NewDispatcher()
	if err := registry.Bind(dispatcher); err != nil {
		t.Fatalf("Bind() = %v", err)
	}
	result, err := dispatcher.Dispatch(context.Background(), helper.PeerIdentity{UID: 1000},
		registryRequest("helper.repair", `{}`))
	if err != nil || result.(map[string]bool)["ok"] != true {
		t.Fatalf("bound dispatch = %#v, %v", result, err)
	}
	if err := registry.Bind(dispatcher); err == nil {
		t.Fatal("duplicate bind accepted")
	}
}

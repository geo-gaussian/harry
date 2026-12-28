package helper

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func dispatchRequest(operation string) protocol.Request {
	return protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version,
		ID: "req-1", Operation: operation, Params: json.RawMessage(`{}`),
	}
}

func TestDispatcherRegisterAndDispatch(t *testing.T) {
	dispatcher := NewDispatcher()
	var nilDispatcher *Dispatcher
	handler := HandlerFunc(func(
		ctx context.Context, peer PeerIdentity, request protocol.Request,
	) (any, error) {
		if ctx == nil || peer.UID != 1000 || request.ID != "req-1" {
			t.Fatalf("handler args ctx=%v peer=%+v request=%+v", ctx, peer, request)
		}
		return map[string]any{"ok": true}, nil
	})
	if err := nilDispatcher.Register("helper.info", handler); err == nil {
		t.Fatal("nil dispatcher accepted registration")
	}
	if err := dispatcher.Register("not.an.operation", handler); err == nil {
		t.Fatal("unknown operation accepted registration")
	}
	if err := dispatcher.Register("helper.info", nil); err == nil {
		t.Fatal("nil handler accepted registration")
	}
	if err := dispatcher.Register("helper.info", handler); err != nil {
		t.Fatalf("Register() = %v", err)
	}
	if err := dispatcher.Register("helper.info", handler); err == nil {
		t.Fatal("duplicate operation accepted registration")
	}
	request := dispatchRequest("helper.info")
	result, err := dispatcher.Dispatch(context.Background(), PeerIdentity{UID: 1000}, request)
	if err != nil || result.(map[string]any)["ok"] != true {
		t.Fatalf("Dispatch() = %#v, %v", result, err)
	}
	if _, err := nilDispatcher.Dispatch(context.Background(), PeerIdentity{}, request); err == nil {
		t.Fatal("nil dispatcher dispatched request")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnknownOperation {
		t.Fatalf("nil dispatcher error = %v", err)
	}
	unregistered := dispatchRequest("helper.repair")
	if _, err := dispatcher.Dispatch(context.Background(), PeerIdentity{}, unregistered); err == nil {
		t.Fatal("unregistered operation dispatched")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnknownOperation {
		t.Fatalf("unregistered error = %v", err)
	}
	badRequest := request
	badRequest.Kind = protocol.KindResponse
	if _, err := dispatcher.Dispatch(context.Background(), PeerIdentity{}, badRequest); err == nil {
		t.Fatal("invalid request dispatched")
	}
	if err := dispatcher.Register("helper.repair", HandlerFunc(func(
		context.Context, PeerIdentity, protocol.Request,
	) (any, error) {
		return nil, protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"}
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := dispatcher.Dispatch(context.Background(), PeerIdentity{}, unregistered); err == nil {
		t.Fatal("failing handler returned nil error")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeConflict {
		t.Fatalf("handler error = %v", err)
	}
}

func TestDecodeParamsAndNormalizeErrors(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	var got payload
	if err := DecodeParams(json.RawMessage(`{"name":"demo"}`), &got); err != nil || got.Name != "demo" {
		t.Fatalf("DecodeParams(valid) = %+v, %v", got, err)
	}
	cases := []struct {
		raw    string
		target any
		code   protocol.ErrorCode
	}{
		{`{}`, nil, protocol.CodeInvalidArgument},
		{``, &got, protocol.CodeInvalidArgument},
		{`[]`, &got, protocol.CodeInvalidArgument},
		{`{"name":"a","extra":1}`, &got, protocol.CodeUnknownField},
		{`{"name":1}`, &got, protocol.CodeInvalidArgument},
		{`{"name":"a"} {}`, &got, protocol.CodeInvalidArgument},
	}
	for _, tc := range cases {
		err := DecodeParams(json.RawMessage(tc.raw), tc.target)
		if detail, ok := protocol.AsErrorDetail(err); !ok || detail.Code != tc.code {
			t.Fatalf("DecodeParams(%q) = %v, want %s", tc.raw, err, tc.code)
		}
	}
	invalid := normalizeErrorDetail(protocol.ErrorDetail{Code: "bad", Message: "ignored"})
	if invalid.Code != protocol.CodeInternal || invalid.Message == "" {
		t.Fatalf("normalize invalid = %+v", invalid)
	}
	blank := normalizeErrorDetail(protocol.ErrorDetail{Code: protocol.CodeConflict, Message: " \n\t"})
	if blank.Message != "conflict" {
		t.Fatalf("normalize blank = %+v", blank)
	}
	long := normalizeErrorDetail(protocol.ErrorDetail{
		Code: protocol.CodeInvalidArgument, Message: "a\x01" + strings.Repeat("b", protocol.MaxErrorMessageBytes+10),
	})
	if len(long.Message) > protocol.MaxErrorMessageBytes || strings.Contains(long.Message, "\x01") {
		t.Fatalf("normalize long len=%d %q", len(long.Message), long.Message)
	}
	if failureOutcome(protocol.ErrorDetail{Code: protocol.CodeUnauthorized}) != AuditOutcomeDenied ||
		failureOutcome(protocol.ErrorDetail{Code: protocol.CodeNotOwner}) != AuditOutcomeDenied ||
		failureOutcome(protocol.ErrorDetail{Code: protocol.CodeNotFound}) != AuditOutcomeFailure {
		t.Fatal("failureOutcome classification is incorrect")
	}
}

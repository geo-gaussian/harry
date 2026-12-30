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
	"github.com/geo-gaussian/harry/internal/limits"
)

func TestClientLimitsOperations(t *testing.T) {
	var requests []protocol.Request
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		requests = append(requests, request)
		switch request.Operation {
		case "limits.apply":
			var params LimitsApplyParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Jail.Name == "conflict" {
				writeProto(conn, protocol.Response{
					Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
					Error: &protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"},
				})
				return
			}
			writeProto(conn, response(request.ID,
				`{"applied":{"cpus":"1.5","memory":"256m","pids_limit":16}}`))
		case "limits.clear":
			var params LimitsClearParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Jail.Name == "conflict" {
				writeProto(conn, protocol.Response{
					Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
					Error: &protocol.ErrorDetail{Code: protocol.CodeBusy, Message: "busy"},
				})
				return
			}
			writeProto(conn, response(request.ID, `{}`))
		default:
			writeProto(conn, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
				Error: &protocol.ErrorDetail{Code: protocol.CodeUnknownOperation, Message: "unknown"},
			})
		}
	})
	if _, err := NewLimitsClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
	limitsClient, err := NewLimitsClient(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	canonical, err := limitsClient.Validate(jail.ResourceConfig{CPUs: "0.50", Memory: "1g"})
	if err != nil || canonical.CPUs != "0.5" || canonical.Memory != "1g" || len(requests) != 0 {
		t.Fatalf("Validate = %+v, %v requests=%d", canonical, err, len(requests))
	}
	target := jail.Jail{ID: "abcdef0123", Name: "web", Resources: jail.ResourceConfig{CPUs: "1"}}
	applied, err := limitsClient.Apply(ctx, target, limits.CanonicalLimits{
		CPUs: "1.5", Memory: "256m", PidsLimit: 16,
	})
	if err != nil || applied.CPUs != "1.5" || applied.Memory != "256m" || applied.PidsLimit != 16 {
		t.Fatalf("Apply = %+v, %v", applied, err)
	}
	if err := limitsClient.Clear(ctx, target); err != nil {
		t.Fatalf("Clear = %v", err)
	}
	if len(requests) != 2 || requests[0].Operation != "limits.apply" ||
		requests[1].Operation != "limits.clear" {
		t.Fatalf("requests = %+v", requests)
	}
	var applyParams LimitsApplyParams
	if err := json.Unmarshal(requests[0].Params, &applyParams); err != nil {
		t.Fatal(err)
	}
	if applyParams.Jail.Name != "web" || applyParams.Spec.CPUs != "1.5" ||
		applyParams.Spec.PidsLimit != 16 {
		t.Fatalf("apply params = %+v", applyParams)
	}
	var clearParams LimitsClearParams
	if err := json.Unmarshal(requests[1].Params, &clearParams); err != nil {
		t.Fatal(err)
	}
	if clearParams.Jail.Name != "web" {
		t.Fatalf("clear params = %+v", clearParams)
	}
	conflict := jail.Jail{Name: "conflict"}
	if _, err := limitsClient.Apply(ctx, conflict, limits.CanonicalLimits{CPUs: "1"}); !errors.Is(
		err, limits.ErrControlFailed,
	) {
		t.Fatalf("Apply conflict = %v", err)
	}
	if err := limitsClient.Clear(ctx, conflict); !errors.Is(err, limits.ErrControlFailed) {
		t.Fatalf("Clear busy = %v", err)
	}
	for _, bad := range []string{"", "bad name"} {
		if _, err := limitsClient.Apply(ctx, jail.Jail{Name: bad}, limits.CanonicalLimits{}); !errors.Is(
			err, limits.ErrInvalidJail,
		) {
			t.Fatalf("invalid Apply target %q = %v", bad, err)
		}
		if err := limitsClient.Clear(ctx, jail.Jail{Name: bad}); !errors.Is(err, limits.ErrInvalidJail) {
			t.Fatalf("invalid Clear target %q = %v", bad, err)
		}
	}
	var nilClient *ClientLimits
	if _, err := nilClient.Apply(ctx, target, limits.CanonicalLimits{}); err == nil {
		t.Fatal("nil receiver Apply succeeded")
	}
	if err := nilClient.Clear(ctx, target); err == nil {
		t.Fatal("nil receiver Clear succeeded")
	}
	empty := &ClientLimits{}
	if _, err := empty.Apply(ctx, target, limits.CanonicalLimits{}); err == nil {
		t.Fatal("empty Apply succeeded")
	}
	if err := empty.Clear(ctx, target); err == nil {
		t.Fatal("empty Clear succeeded")
	}
}

func TestLimitsClientErrorMappingAndUnavailable(t *testing.T) {
	if mapLimitsClientError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	plain := errors.New("plain")
	if err := mapLimitsClientError(plain); !errors.Is(err, plain) {
		t.Fatalf("plain map = %v", err)
	}
	internal := protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "internal"}
	if err := mapLimitsClientError(internal); !errors.Is(err, internal) {
		t.Fatalf("internal detail = %v", err)
	}
	unmapped := protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unmapped"}
	if err := mapLimitsClientError(unmapped); err != unmapped {
		t.Fatalf("unmapped detail = %v", err)
	}
	for _, tc := range []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeInvalidArgument, limits.ErrInvalidLimit},
		{protocol.CodeInvalidPath, limits.ErrInvalidLimit},
		{protocol.CodeUnavailable, limits.ErrUnsupportedControl},
		{protocol.CodeInternal, limits.ErrControlFailed},
		{protocol.CodeBusy, limits.ErrControlFailed},
		{protocol.CodeConflict, limits.ErrControlFailed},
		{protocol.CodeNotFound, limits.ErrControlFailed},
		{protocol.CodeUnauthorized, limits.ErrControlFailed},
		{protocol.CodeNotOwner, limits.ErrControlFailed},
	} {
		if err := mapLimitsClientError(protocol.ErrorDetail{Code: tc.code}); !errors.Is(err, tc.want) {
			t.Fatalf("map %s = %v, want %v", tc.code, err, tc.want)
		}
	}
	for _, tc := range []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeInvalidArgument, limits.ErrInvalidLimit},
		{protocol.CodeUnavailable, limits.ErrUnsupportedControl},
		{protocol.CodeNotFound, limits.ErrControlFailed},
	} {
		server := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
			request, ok := readClientRequest(conn)
			if !ok {
				return
			}
			writeProto(conn, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
				Error: &protocol.ErrorDetail{Code: tc.code, Message: "failure"},
			})
		})
		client, _ := NewLimitsClient(server)
		if _, err := client.Apply(context.Background(), jail.Jail{Name: "web"},
			limits.CanonicalLimits{}); !errors.Is(err, tc.want) {
			t.Fatalf("Apply %s error = %v, want %v", tc.code, err, tc.want)
		}
		if err := client.Clear(context.Background(), jail.Jail{Name: "web"}); !errors.Is(
			err, tc.want,
		) {
			t.Fatalf("Clear %s error = %v, want %v", tc.code, err, tc.want)
		}
	}
	missing, _ := NewClient(ClientOptions{SocketPath: "/tmp/hp-limits-missing.sock"})
	limitsClient, _ := NewLimitsClient(missing)
	if _, err := limitsClient.Apply(context.Background(), jail.Jail{Name: "web"},
		limits.CanonicalLimits{}); !errors.Is(err, ErrHelperUnavailable) ||
		!strings.Contains(err.Error(), ErrHelperUnavailable.Error()) {
		t.Fatalf("missing helper Apply = %v", err)
	}
	if err := limitsClient.Clear(context.Background(), jail.Jail{Name: "web"}); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing helper Clear = %v", err)
	}
}

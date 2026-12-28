package helper

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func TestSourceProberProbe(t *testing.T) {
	if prober := NewSourceProber(); prober == nil || prober.executable == nil || prober.run == nil {
		t.Fatalf("NewSourceProber() = %+v", prober)
	}
	peer := PeerIdentity{UID: 1001, GID: 4500, Groups: []uint32{4500, 20}}
	var got probeCall
	prober := &SourceProber{
		executable: func() (string, error) { return "/usr/local/bin/harry", nil },
		run: func(_ context.Context, peer PeerIdentity, executable string, args []string) (int, error) {
			got = probeCall{peer: peer, executable: executable, args: append([]string(nil), args...)}
			return probeExitOK, nil
		},
	}
	for _, tc := range []struct {
		kind SourceKind
		path string
	}{
		{SourceBind, "/srv/data"},
		{SourceCopy, "/srv/file"},
	} {
		if err := prober.Probe(context.Background(), peer, tc.kind, tc.path); err != nil {
			t.Fatalf("Probe(%s) = %v", tc.kind, err)
		}
		wantArgs := []string{probeChildArgument, string(tc.kind), tc.path}
		if !reflect.DeepEqual(got.peer, peer) || got.executable != "/usr/local/bin/harry" ||
			!reflect.DeepEqual(got.args, wantArgs) {
			t.Fatalf("Probe(%s) call = %+v, want args %v", tc.kind, got, wantArgs)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		prober *SourceProber
		kind   SourceKind
		path   string
		code   protocol.ErrorCode
	}{
		{"nil context", nil, prober, SourceBind, "/srv/data", protocol.CodeCancelled},
		{"cancelled", cancelled, prober, SourceBind, "/srv/data", protocol.CodeCancelled},
		{"kind", context.Background(), prober, SourceKind("other"), "/srv/data", protocol.CodeInvalidArgument},
		{"relative", context.Background(), prober, SourceBind, "relative", protocol.CodeInvalidPath},
		{"root", context.Background(), prober, SourceBind, "/", protocol.CodeInvalidPath},
		{"nil prober", context.Background(), nil, SourceBind, "/srv/data", protocol.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireErrorCode(t, tc.prober.Probe(tc.ctx, peer, tc.kind, tc.path), tc.code)
		})
	}
	exeErr := &SourceProber{executable: func() (string, error) { return "", errors.New("exe") }, run: prober.run}
	if err := exeErr.Probe(context.Background(), peer, SourceBind, "/srv/data"); err == nil ||
		!strings.Contains(err.Error(), "resolving") {
		t.Fatalf("Probe(executable error) = %v", err)
	}
	runErr := &SourceProber{
		executable: prober.executable,
		run: func(context.Context, PeerIdentity, string, []string) (int, error) {
			return 0, errors.New("run")
		},
	}
	if err := runErr.Probe(context.Background(), peer, SourceBind, "/srv/data"); err == nil ||
		!strings.Contains(err.Error(), "probing") {
		t.Fatalf("Probe(runner error) = %v", err)
	}
	for code, want := range map[int]protocol.ErrorCode{
		probeExitOK: "", probeExitDenied: protocol.CodeUnauthorized, probeExitNotFound: protocol.CodeNotFound,
		probeExitInvalidPath: protocol.CodeInvalidPath, probeExitUnsupported: protocol.CodeUnavailable,
		999: protocol.CodeInternal,
	} {
		err := sourceProbeResult(code)
		if want == "" {
			if err != nil {
				t.Fatalf("sourceProbeResult(%d) = %v", code, err)
			}
			continue
		}
		requireErrorCode(t, err, want)
	}
}

type probeCall struct {
	peer       PeerIdentity
	executable string
	args       []string
}

func TestRunSourceProbeChildValidation(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		wantCode    int
		wantHandled bool
	}{
		{nil, 0, false}, {[]string{"version"}, 0, false},
		{[]string{probeChildArgument}, probeExitInvalidPath, true},
		{[]string{probeChildArgument, "other", "/tmp"}, probeExitInvalidPath, true},
	} {
		code, handled := RunSourceProbeChild(tc.args)
		if code != tc.wantCode || handled != tc.wantHandled {
			t.Fatalf("RunSourceProbeChild(%v) = %d, %v; want %d, %v", tc.args, code, handled, tc.wantCode, tc.wantHandled)
		}
	}
	if _, handled := RunSourceProbeChild(
		[]string{probeChildArgument, string(SourceBind), "/definitely/missing"}); !handled {
		t.Fatal("RunSourceProbeChild(valid) handled = false")
	}
}

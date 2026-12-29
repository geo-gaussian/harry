package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

type serviceServerStub struct {
	err   error
	calls int
}

func (s *serviceServerStub) Serve(context.Context) error {
	s.calls++
	return s.err
}

func newServiceFixture(t *testing.T) (*Service, *Policy, *serviceServerStub) {
	t.Helper()
	dir := t.TempDir()
	policy := &Policy{
		Version: PolicyVersion,
		State: StatePolicy{
			Dir: dir, AuditLog: filepath.Join(dir, "audit.jsonl"), MaxAuditBytes: 1 << 20,
		},
		Limits: Limits{MaxConnections: 2, MaxControlBytes: protocol.MaxFrameBytes,
			MaxStreamBytes: protocol.MaxStreamBytes, UnaryTimeout: time.Second, StreamIdleTimeout: time.Second},
	}
	server := &serviceServerStub{}
	service := &Service{
		isRoot:     func() bool { return true },
		loadPolicy: func(string) (*Policy, error) { return policy, nil },
		openState:  OpenHelperState,
		newServer: func(*Policy, *HelperState, *Dispatcher) (serviceServer, error) {
			return server, nil
		},
	}
	return service, policy, server
}

func TestServiceRunSuccessAndInfo(t *testing.T) {
	service, policy, server := newServiceFixture(t)
	var dispatcher *Dispatcher
	service.newServer = func(gotPolicy *Policy, _ *HelperState, got *Dispatcher) (serviceServer, error) {
		if gotPolicy != policy {
			t.Fatal("policy mismatch")
		}
		dispatcher = got
		return server, nil
	}
	service.loadPolicy = func(path string) (*Policy, error) {
		if path != DefaultPolicyPath {
			t.Fatalf("default policy path = %q", path)
		}
		return policy, nil
	}
	if err := service.Run(context.Background(), ""); err != nil || server.calls != 1 {
		t.Fatalf("Run() = %v calls=%d", err, server.calls)
	}
	request := protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version, ID: "req-1",
		Operation: "helper.info", Params: []byte(`{}`),
	}
	result, err := dispatcher.Dispatch(context.Background(), PeerIdentity{UID: 1000}, request)
	if err != nil || result.(struct {
		Protocol      int `json:"protocol"`
		PolicyVersion int `json:"policy_version"`
	}).Protocol != protocol.Version {
		t.Fatalf("helper.info = %#v, %v", result, err)
	}
	serveErr := errors.New("serve failed")
	server.err = serveErr
	if err := service.Run(context.Background(), ""); !errors.Is(err, serveErr) {
		t.Fatalf("Run(serve error) = %v", err)
	}
}

func TestServiceRunValidationAndRecovery(t *testing.T) {
	ctx := context.Background()
	service, policy, server := newServiceFixture(t)
	service.isRoot = func() bool { return false }
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); !errors.Is(err, ErrServiceRoot) {
		t.Fatalf("non-root = %v", err)
	}
	service, _, _ = newServiceFixture(t)
	if err := service.Run(ctx, "relative"); err == nil {
		t.Fatal("relative config accepted")
	}
	service, _, _ = newServiceFixture(t)
	service.loadPolicy = func(string) (*Policy, error) { return nil, errors.New("load policy") }
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); err == nil {
		t.Fatal("policy error ignored")
	}
	service, _, _ = newServiceFixture(t)
	service.loadPolicy = func(string) (*Policy, error) { return nil, nil }
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); err == nil {
		t.Fatal("nil policy accepted")
	}
	service, policy, _ = newServiceFixture(t)
	policy.Version = PolicyVersion + 1
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); err == nil {
		t.Fatal("wrong policy version accepted")
	}
	service, policy, _ = newServiceFixture(t)
	service.openState = func(string, string, int64) (*HelperState, error) { return nil, errors.New("state") }
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); err == nil {
		t.Fatal("state error ignored")
	}
	service, policy, _ = newServiceFixture(t)
	if _, err := OpenHelperState(policy.State.Dir, policy.State.AuditLog, policy.State.MaxAuditBytes); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(policy.State.Dir, JournalsDirName, "bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); err == nil || !strings.Contains(err.Error(), "recovering") {
		t.Fatalf("recovery error = %v", err)
	}
	service, policy, _ = newServiceFixture(t)
	state, err := OpenHelperState(policy.State.Dir, policy.State.AuditLog, policy.State.MaxAuditBytes)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	journal := OperationJournal{
		ID: "abcdef0123", Operation: "jail.start", OwnerUID: 1000, ResourceID: "jail-1",
		Phase: JournalPending, StartedAt: now, UpdatedAt: now,
	}
	if err := state.SaveJournal(journal); err != nil {
		t.Fatal(err)
	}
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); !errors.Is(err, ErrPendingJournals) ||
		!strings.Contains(err.Error(), "abcdef0123") {
		t.Fatalf("pending journal error = %v", err)
	}
	service, _, _ = newServiceFixture(t)
	service.newServer = func(*Policy, *HelperState, *Dispatcher) (serviceServer, error) {
		return nil, errors.New("new server")
	}
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); err == nil {
		t.Fatal("server error ignored")
	}
	service, _, _ = newServiceFixture(t)
	service.newServer = func(*Policy, *HelperState, *Dispatcher) (serviceServer, error) { return nil, nil }
	if err := service.Run(ctx, "/etc/harry/potter.yaml"); err == nil {
		t.Fatal("nil server accepted")
	}
	_ = server
}

func TestServiceDefaultSeams(t *testing.T) {
	if err := RunService(context.Background(), filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("RunService accepted missing policy")
	}
	service := NewService()
	if !service.isRoot() {
		// The test may run unprivileged; invoking the closure is enough here.
	}
	if _, err := service.loadPolicy(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("default policy loader accepted missing file")
	}
	dir := t.TempDir()
	state, err := service.openState(dir, filepath.Join(dir, "audit.jsonl"), 1024)
	if err != nil || state == nil {
		t.Fatalf("default state opener = %v, %v", state, err)
	}
	if _, err := service.newServer(&Policy{}, state, nil); err == nil {
		t.Fatal("default server factory accepted invalid policy")
	}
}

func TestServiceOperationBinder(t *testing.T) {
	service, policy, server := newServiceFixture(t)
	called := false
	service.WithOperations(func(gotPolicy *Policy, gotState *HelperState, dispatcher *Dispatcher) error {
		called = gotPolicy == policy && gotState != nil && dispatcher != nil
		return nil
	})
	if err := service.Run(context.Background(), "/etc/harry/potter.yaml"); err != nil || !called || server.calls != 1 {
		t.Fatalf("Run() = %v called=%v calls=%d", err, called, server.calls)
	}
	service, _, _ = newServiceFixture(t)
	service.WithOperations(func(*Policy, *HelperState, *Dispatcher) error {
		return errors.New("bind failed")
	})
	if err := service.Run(context.Background(), "/etc/harry/potter.yaml"); err == nil {
		t.Fatal("binder error ignored")
	}
	if (*Service)(nil).WithOperations(nil) != nil {
		t.Fatal("nil service WithOperations returned non-nil")
	}
}

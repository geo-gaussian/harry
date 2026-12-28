package helper

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func testLimits() Limits {
	return Limits{
		MaxConnections: 4, MaxControlBytes: 4096, MaxStreamBytes: 64,
		UnaryTimeout: time.Second, StreamIdleTimeout: time.Second,
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hp-helper-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func testPolicyAndState(t *testing.T, limits Limits) (*Policy, *HelperState) {
	t.Helper()
	dir := shortTempDir(t)
	stateDir := filepath.Join(dir, "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	policy := &Policy{
		Version: PolicyVersion,
		Socket: SocketPolicy{
			Path: filepath.Join(dir, "helper.sock"), Group: "harry", GroupID: 4500, Mode: 0o660,
		},
		State: StatePolicy{
			Dir: stateDir, AuditLog: filepath.Join(stateDir, "audit.jsonl"), MaxAuditBytes: 1 << 20,
		},
		Policy: AccessPolicy{
			AllowedUIDs: map[uint32]struct{}{1000: {}},
			AllowedGIDs: map[uint32]struct{}{4500: {}},
		},
		Limits: limits,
	}
	state, err := OpenHelperState(policy.State.Dir, policy.State.AuditLog, policy.State.MaxAuditBytes)
	if err != nil {
		t.Fatal(err)
	}
	return policy, state
}

func newTestServer(t *testing.T, limits Limits, dispatcher *Dispatcher) (*Server, *Policy, *HelperState) {
	t.Helper()
	policy, state := testPolicyAndState(t, limits)
	if dispatcher == nil {
		dispatcher = NewDispatcher()
	}
	server, err := NewServer(policy, state, dispatcher)
	if err != nil {
		t.Fatal(err)
	}
	return server, policy, state
}

func withServerHooks(t *testing.T, set func()) {
	t.Helper()
	oldGeteuid, oldListen, oldOwner := serverGeteuid, serverListen, serverOwner
	oldRemove, oldChown, oldChmod, oldDial := serverRemove, serverChown, serverChmod, serverDial
	oldAuth, oldDrain := serverAuthenticate, serverDrainTimeout
	t.Cleanup(func() {
		serverGeteuid, serverListen, serverOwner = oldGeteuid, oldListen, oldOwner
		serverRemove, serverChown, serverChmod, serverDial = oldRemove, oldChown, oldChmod, oldDial
		serverAuthenticate, serverDrainTimeout = oldAuth, oldDrain
	})
	set()
}

func installTestServerHooks(t *testing.T) {
	t.Helper()
	withServerHooks(t, func() {
		serverGeteuid = func() int { return 0 }
		serverOwner = func(os.FileInfo) (uint32, bool) { return 0, true }
		serverChown = func(string, int, int) error { return nil }
		serverAuthenticate = func(net.Conn, *Policy) (PeerIdentity, error) {
			return PeerIdentity{UID: 1000, GID: 4500, Groups: []uint32{4500}}, nil
		}
		serverDrainTimeout = 100 * time.Millisecond
	})
}

func validRequest(operation string) protocol.Request {
	return protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version,
		ID: "req-1", Operation: operation, Params: []byte(`{}`),
	}
}

func auditRecords(t *testing.T, state *HelperState) []AuditRecord {
	t.Helper()
	data, err := os.ReadFile(state.auditLog)
	if err != nil {
		t.Fatalf("reading audit log: %v", err)
	}
	var records []AuditRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var record AuditRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	return records
}

func writeFrame(t *testing.T, conn net.Conn, message any) {
	t.Helper()
	body, err := protocol.EncodeMessage(message)
	if err != nil {
		t.Fatalf("EncodeMessage: %v", err)
	}
	if err := protocol.WriteFrame(conn, body); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
}

func readMessage(t *testing.T, conn net.Conn) any {
	t.Helper()
	body, err := protocol.ReadFrame(conn)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	message, err := protocol.DecodeMessage(body)
	if err != nil {
		t.Fatalf("DecodeMessage: %v", err)
	}
	return message
}

func waitChannel(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out")
	}
}

func serverWithHandler(t *testing.T, limits Limits, handler HandlerFunc) (*Server, *HelperState) {
	t.Helper()
	dispatcher := NewDispatcher()
	if err := dispatcher.Register("helper.info", handler); err != nil {
		t.Fatal(err)
	}
	server, _, state := newTestServer(t, limits, dispatcher)
	return server, state
}

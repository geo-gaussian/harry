package helper

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type preparedListener struct{ closed bool }

func (l *preparedListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (l *preparedListener) Close() error              { l.closed = true; return nil }
func (l *preparedListener) Addr() net.Addr            { return nil }

func TestNewServerValidation(t *testing.T) {
	policy, state := testPolicyAndState(t, testLimits())
	dispatcher := NewDispatcher()
	if server, err := NewServer(policy, state, dispatcher); err != nil || server == nil {
		t.Fatalf("NewServer(valid) = %v, %v", server, err)
	}
	cases := []struct {
		name   string
		mutate func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher)
	}{
		{"nil policy", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			return nil, state, dispatcher
		}},
		{"version", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			copyPolicy := *policy
			copyPolicy.Version = 2
			return &copyPolicy, state, dispatcher
		}},
		{"path", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			copyPolicy := *policy
			copyPolicy.Socket.Path = "relative"
			return &copyPolicy, state, dispatcher
		}},
		{"limits", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			copyPolicy := *policy
			copyPolicy.Limits.MaxConnections = 0
			return &copyPolicy, state, dispatcher
		}},
		{"mode", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			copyPolicy := *policy
			copyPolicy.Socket.Mode = 0o606
			return &copyPolicy, state, dispatcher
		}},
		{"nil state", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			return policy, nil, dispatcher
		}},
		{"nil dispatcher", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			return policy, state, nil
		}},
		{"state dir", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			otherDir := shortTempDir(t)
			other, err := OpenHelperState(otherDir, filepath.Join(otherDir, "audit.jsonl"), policy.State.MaxAuditBytes)
			if err != nil {
				t.Fatal(err)
			}
			return policy, other, dispatcher
		}},
		{"state audit", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			other, err := OpenHelperState(policy.State.Dir, filepath.Join(policy.State.Dir, "other.jsonl"),
				policy.State.MaxAuditBytes)
			if err != nil {
				t.Fatal(err)
			}
			return policy, other, dispatcher
		}},
		{"state size", func(*Policy, *HelperState, *Dispatcher) (*Policy, *HelperState, *Dispatcher) {
			other, err := OpenHelperState(policy.State.Dir, policy.State.AuditLog,
				policy.State.MaxAuditBytes+1)
			if err != nil {
				t.Fatal(err)
			}
			return policy, other, dispatcher
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, s, d := tc.mutate(policy, state, dispatcher)
			if _, err := NewServer(p, s, d); err == nil {
				t.Fatal("NewServer accepted invalid input")
			}
		})
	}
}

func TestValidateServerLimits(t *testing.T) {
	if err := validateServerLimits(testLimits()); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Limits){
		func(l *Limits) { l.MaxConnections = 0 },
		func(l *Limits) { l.MaxControlBytes = 0 },
		func(l *Limits) { l.MaxControlBytes = 65537 },
		func(l *Limits) { l.MaxStreamBytes = 0 },
		func(l *Limits) { l.MaxStreamBytes = 32769 },
		func(l *Limits) { l.UnaryTimeout = 0 },
		func(l *Limits) { l.StreamIdleTimeout = 0 },
	} {
		limits := testLimits()
		mutate(&limits)
		if err := validateServerLimits(limits); err == nil {
			t.Fatalf("validateServerLimits accepted %+v", limits)
		}
	}
}

func TestPrepareSocketLifecycleAndCleanup(t *testing.T) {
	installTestServerHooks(t)
	server, policy, _ := newTestServer(t, testLimits(), nil)
	listener, err := server.prepareSocket()
	if err != nil {
		t.Fatalf("prepareSocket() = %v", err)
	}
	info, err := os.Lstat(policy.Socket.Path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o660 {
		t.Fatalf("socket stat = %+v, %v", info, err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := server.cleanupSocket(); err != nil {
		t.Fatalf("cleanupSocket() = %v", err)
	}
	if _, err := os.Lstat(policy.Socket.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket remained after cleanup: %v", err)
	}
	if err := server.cleanupSocket(); err != nil {
		t.Fatalf("cleanupSocket(missing) = %v", err)
	}
	active, err := net.ListenUnix("unix", &net.UnixAddr{Name: policy.Socket.Path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	active.SetUnlinkOnClose(false)
	if _, err := server.prepareSocket(); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("prepareSocket(active) = %v", err)
	}
	if err := active.Close(); err != nil {
		t.Fatal(err)
	}
	if err := server.cleanupSocket(); err != nil {
		t.Fatal(err)
	}
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: policy.Socket.Path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err = server.prepareSocket()
	if err != nil {
		t.Fatalf("prepareSocket(stale) = %v", err)
	}
	_ = listener.Close()
	if err := server.cleanupSocket(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policy.Socket.Path, []byte("plain"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := server.prepareSocket(); !errors.Is(err, ErrUnsafeSocketPath) {
		t.Fatalf("prepareSocket(file) = %v", err)
	}
	if err := os.Remove(policy.Socket.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(policy.Socket.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := server.cleanupSocket(); !errors.Is(err, ErrUnsafeSocketPath) {
		t.Fatalf("cleanupSocket(file) = %v", err)
	}
}

func TestPrepareSocketErrors(t *testing.T) {
	installTestServerHooks(t)
	server, policy, _ := newTestServer(t, testLimits(), nil)
	serverGeteuid = func() int { return 1 }
	if _, err := server.prepareSocket(); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("prepareSocket(nonroot) = %v", err)
	}
	serverGeteuid = func() int { return 0 }

	dir := shortTempDir(t)
	policy.Socket.Path = filepath.Join(dir, "helper.sock")
	policy.State.Dir = filepath.Join(dir, "missing")
	if _, err := server.prepareSocket(); err == nil || !strings.Contains(err.Error(), "state directory") {
		t.Fatalf("prepareSocket(missing state) = %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	policy.State.Dir = filepath.Join(shortTempDir(t), "state")
	if err := os.Mkdir(policy.State.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := server.prepareSocket(); err == nil || !strings.Contains(err.Error(), "writable") {
		t.Fatalf("prepareSocket(writable socket dir) = %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := server.prepareSocket(); err == nil || !strings.Contains(err.Error(), "inspecting") {
		t.Fatalf("prepareSocket(stat error) = %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	serverListen = func(string) (net.Listener, error) { return nil, errors.New("listen") }
	if _, err := server.prepareSocket(); err == nil || !strings.Contains(err.Error(), "binding") {
		t.Fatalf("prepareSocket(bind) = %v", err)
	}
	for _, tc := range []struct {
		name   string
		chown  error
		chmod  error
		remove error
	}{
		{"chown", errors.New("chown"), nil, nil},
		{"chmod", nil, errors.New("chmod"), nil},
		{"cleanup", errors.New("chown"), nil, errors.New("remove")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, _ := newTestServer(t, testLimits(), nil)
			listener := &preparedListener{}
			serverListen = func(string) (net.Listener, error) { return listener, nil }
			serverChown = func(string, int, int) error { return tc.chown }
			serverChmod = func(string, os.FileMode) error { return tc.chmod }
			serverRemove = func(string) error { return tc.remove }
			if _, err := server.prepareSocket(); err == nil {
				t.Fatal("prepareSocket accepted failure")
			}
			if !listener.closed {
				t.Fatal("listener was not closed")
			}
		})
	}
	staleDir := shortTempDir(t)
	staleState := filepath.Join(shortTempDir(t), "state")
	if err := os.Mkdir(staleState, 0o700); err != nil {
		t.Fatal(err)
	}
	policy.Socket.Path = filepath.Join(staleDir, "sock")
	policy.State.Dir = staleState
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: policy.Socket.Path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	serverListen = listenUnixSocket
	serverDial = dialUnixSocket
	serverRemove = func(string) error { return errors.New("remove stale") }
	if _, err := server.prepareSocket(); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("prepareSocket(stale remove) = %v", err)
	}
	serverRemove = func(string) error { return os.ErrNotExist }
	info, err := os.Lstat(policy.Socket.Path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("stale socket stat = %v, %v", info, err)
	}
	if err := os.Remove(policy.Socket.Path); err != nil {
		t.Fatal(err)
	}
	// cleanupSocket remove error path.
	if err := os.Mkdir(policy.Socket.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(policy.Socket.Path); err != nil {
		t.Fatal(err)
	}
	stale, err = net.ListenUnix("unix", &net.UnixAddr{Name: policy.Socket.Path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	serverRemove = func(string) error { return errors.New("remove cleanup") }
	if err := server.cleanupSocket(); err == nil || !strings.Contains(err.Error(), "removing") {
		t.Fatalf("cleanupSocket(remove) = %v", err)
	}
}

func TestValidateServerDirAndHelpers(t *testing.T) {
	installTestServerHooks(t)
	dir := shortTempDir(t)
	if err := validateServerDir(dir, "dir"); err != nil {
		t.Fatalf("validateServerDir(valid) = %v", err)
	}
	if err := validateServerDir(filepath.Join(dir, "missing"), "dir"); err == nil {
		t.Fatal("validateServerDir accepted missing path")
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateServerDir(file, "dir"); err == nil {
		t.Fatal("validateServerDir accepted file")
	}
	if err := os.Symlink(dir, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := validateServerDir(filepath.Join(dir, "link"), "dir"); err == nil {
		t.Fatal("validateServerDir accepted symlink")
	}
	serverOwner = func(os.FileInfo) (uint32, bool) { return 0, false }
	if err := validateServerDir(dir, "dir"); err == nil {
		t.Fatal("validateServerDir accepted unknown owner")
	}
	serverOwner = func(os.FileInfo) (uint32, bool) { return 1, true }
	if err := validateServerDir(dir, "dir"); err == nil {
		t.Fatal("validateServerDir accepted non-root owner")
	}
	serverOwner = func(os.FileInfo) (uint32, bool) { return 0, true }
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := validateServerDir(dir, "dir"); err == nil {
		t.Fatal("validateServerDir accepted writable directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	serverDial = func(string) (net.Conn, error) { return nil, errors.New("dial") }
	if err := checkActiveSocket("unused"); err == nil {
		t.Fatal("checkActiveSocket accepted generic dial error")
	}
	serverDial = func(string) (net.Conn, error) { return nil, syscall.ECONNREFUSED }
	if err := checkActiveSocket("unused"); err != nil {
		t.Fatalf("checkActiveSocket(stale) = %v", err)
	}
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()
	serverDial = func(string) (net.Conn, error) { return serverConn, nil }
	if err := checkActiveSocket("unused"); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("checkActiveSocket(active) = %v", err)
	}

	if listener, err := listenUnixSocket(file); err == nil {
		_ = listener.Close()
		t.Fatal("listenUnixSocket accepted regular file")
	}
	serverRemove = func(string) error { return errors.New("remove") }
	path := filepath.Join(dir, "socket")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	if err := (&Server{policy: &Policy{Socket: SocketPolicy{Path: path}}}).cleanupSocket(); err == nil ||
		!strings.Contains(err.Error(), "removing") {
		t.Fatalf("cleanupSocket(remove) = %v", err)
	}
	serverRemove = func(string) error { return os.ErrNotExist }
	if err := (&Server{policy: &Policy{Socket: SocketPolicy{Path: path}}}).cleanupSocket(); err != nil {
		t.Fatalf("cleanupSocket(missing remove) = %v", err)
	}
	locked := shortTempDir(t)
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if err := (&Server{policy: &Policy{Socket: SocketPolicy{
		Path: filepath.Join(locked, "sock"),
	}}}).cleanupSocket(); err == nil || !strings.Contains(err.Error(), "cleanup") {
		t.Fatalf("cleanupSocket(stat) = %v", err)
	}
}

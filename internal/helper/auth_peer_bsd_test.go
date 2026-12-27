//go:build freebsd || darwin

// cspell:ignore GetsockoptXucred Ngroups PEERCRED Xucred xucred

package helper

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"golang.org/x/sys/unix"
)

type fakeRawConn struct {
	control func(func(uintptr)) error
}

func (f fakeRawConn) Control(fn func(uintptr)) error {
	if f.control == nil {
		return nil
	}
	return f.control(fn)
}

func (fakeRawConn) Read(func(uintptr) bool) error {
	return errors.New("unused")
}

func (fakeRawConn) Write(func(uintptr) bool) error {
	return errors.New("unused")
}

func TestReadPeerCredentialsSeams(t *testing.T) {
	syscallErr := errors.New("syscall")
	controlErr := errors.New("control")
	queryErr := errors.New("query")
	validRaw := func() (syscall.RawConn, error) {
		return fakeRawConn{control: func(fn func(uintptr)) error { fn(42); return nil }}, nil
	}
	var gotFD, gotLevel, gotOpt int
	getCalls := 0
	cases := []struct {
		name        string
		syscallConn func() (syscall.RawConn, error)
		get         xucredReader
		wantErr     string
		want        PeerIdentity
	}{
		{
			name:        "syscall error",
			syscallConn: func() (syscall.RawConn, error) { return nil, syscallErr },
			wantErr:     "peer credentials socket",
		},
		{
			name: "control error",
			syscallConn: func() (syscall.RawConn, error) {
				return fakeRawConn{control: func(func(uintptr)) error { return controlErr }}, nil
			},
			wantErr: "peer credentials control",
		},
		{
			name:        "query error",
			syscallConn: validRaw,
			get: func(fd, level, opt int) (*unix.Xucred, error) {
				gotFD, gotLevel, gotOpt = fd, level, opt
				getCalls++
				return nil, queryErr
			},
			wantErr: "peer credentials query",
		},
		{
			name:        "missing credentials",
			syscallConn: validRaw,
			get: func(int, int, int) (*unix.Xucred, error) {
				getCalls++
				return nil, nil
			},
			wantErr: "peer credentials are missing",
		},
		{
			name:        "invalid group count",
			syscallConn: validRaw,
			get: func(int, int, int) (*unix.Xucred, error) {
				getCalls++
				return &unix.Xucred{Uid: 1, Ngroups: 0}, nil
			},
			wantErr: "invalid peer group count",
		},
		{
			name:        "valid credentials",
			syscallConn: validRaw,
			get: func(fd, level, opt int) (*unix.Xucred, error) {
				gotFD, gotLevel, gotOpt = fd, level, opt
				getCalls++
				return &unix.Xucred{
					Uid:     1234,
					Ngroups: 2,
					Groups:  [16]uint32{4500, 42},
				}, nil
			},
			want: PeerIdentity{UID: 1234, GID: 4500, Groups: []uint32{4500, 42}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readPeerCredentials(tc.syscallConn, tc.get)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("readPeerCredentials() error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("readPeerCredentials() error = %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("readPeerCredentials() = %+v, want %+v", got, tc.want)
			}
		})
	}
	if getCalls != 4 || gotFD != 42 || gotLevel != unix.SOL_LOCAL || gotOpt != unix.LOCAL_PEERCRED {
		t.Fatalf("getsockopt calls = %d, fd/level/opt = %d/%d/%d", getCalls, gotFD, gotLevel, gotOpt)
	}
}

func TestReadPeerCredentialsUnixSocket(t *testing.T) {
	client, server := unixSocketPair(t)
	peer, err := ReadPeerCredentials(server)
	if err != nil {
		t.Fatalf("ReadPeerCredentials(server) = %v", err)
	}
	if peer.UID != uint32(os.Geteuid()) || peer.GID != uint32(os.Getegid()) {
		t.Fatalf("peer = %+v, want uid %d gid %d", peer, os.Geteuid(), os.Getegid())
	}
	if len(peer.Groups) == 0 || peer.Groups[0] != peer.GID || !peer.HasGroup(peer.GID) {
		t.Fatalf("peer groups = %+v", peer)
	}
	clientPeer, err := ReadPeerCredentials(client)
	if err != nil || clientPeer.UID != peer.UID || clientPeer.GID != peer.GID {
		t.Fatalf("ReadPeerCredentials(client) = %+v, %v", clientPeer, err)
	}
	policy := &Policy{Version: PolicyVersion, Policy: AccessPolicy{
		AllowedUIDs: map[uint32]struct{}{peer.UID: {}},
	}}
	authenticated, err := Authenticate(server, policy)
	if err != nil || !reflect.DeepEqual(authenticated, peer) {
		t.Fatalf("Authenticate(user policy) = %+v, %v", authenticated, err)
	}
	groupPolicy := &Policy{Version: PolicyVersion, Policy: AccessPolicy{
		AllowedGIDs: map[uint32]struct{}{peer.GID: {}},
	}}
	authenticated, err = Authenticate(server, groupPolicy)
	if err != nil || !reflect.DeepEqual(authenticated, peer) {
		t.Fatalf("Authenticate(group policy) = %+v, %v", authenticated, err)
	}
	denied, err := Authenticate(server, nil)
	detail, ok := protocol.AsErrorDetail(err)
	if !ok || detail.Code != protocol.CodeUnauthorized || !reflect.DeepEqual(denied, peer) {
		t.Fatalf("Authenticate(nil policy) = %+v, %v", denied, err)
	}
}

func TestReadPeerCredentialsRejectsNonUnixConnections(t *testing.T) {
	var typedNil *net.UnixConn
	left, right := net.Pipe()
	defer func() { _ = left.Close() }()
	defer func() { _ = right.Close() }()
	for _, conn := range []net.Conn{nil, typedNil, left} {
		if _, err := ReadPeerCredentials(conn); err == nil {
			t.Fatalf("ReadPeerCredentials(%T) accepted a non-Unix connection", conn)
		}
	}
}

func TestReadPeerCredentialsClosedSocket(t *testing.T) {
	_, server := unixSocketPair(t)
	if err := server.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if _, err := ReadPeerCredentials(server); err == nil {
		t.Fatal("ReadPeerCredentials accepted a closed socket")
	}
}

func unixSocketPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	dir, err := os.MkdirTemp("", "hp-auth-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "peer.sock")
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatalf("ListenUnix: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	client, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatalf("DialUnix: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	server, err := listener.AcceptUnix()
	if err != nil {
		t.Fatalf("AcceptUnix: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return client, server
}

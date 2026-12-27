//go:build freebsd || darwin

// cspell:ignore GetsockoptXucred Ngroups PEERCRED Xucred xucred

package helper

import (
	"errors"
	"fmt"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// ReadPeerCredentials reads the kernel effective UID, effective GID and
// supplementary groups from a connected Unix-domain socket with
// GetsockoptXucred. Caller-supplied identity is never accepted.
func ReadPeerCredentials(conn net.Conn) (PeerIdentity, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok || unixConn == nil {
		return PeerIdentity{}, errors.New("peer credentials require a Unix-domain socket connection")
	}
	return readPeerCredentials(unixConn.SyscallConn, unix.GetsockoptXucred)
}

type xucredReader func(fd, level, opt int) (*unix.Xucred, error)

func readPeerCredentials(syscallConn func() (syscall.RawConn, error), get xucredReader) (PeerIdentity, error) {
	raw, err := syscallConn()
	if err != nil {
		return PeerIdentity{}, fmt.Errorf("peer credentials socket: %w", err)
	}
	var cred *unix.Xucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = get(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return PeerIdentity{}, fmt.Errorf("peer credentials control: %w", err)
	}
	if credErr != nil {
		return PeerIdentity{}, fmt.Errorf("peer credentials query: %w", credErr)
	}
	if cred == nil {
		return PeerIdentity{}, errors.New("peer credentials are missing")
	}
	return normalizePeerIdentity(cred.Uid, cred.Ngroups, cred.Groups[:])
}

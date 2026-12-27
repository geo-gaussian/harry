//go:build !freebsd && !darwin

package helper

import (
	"errors"
	"net"
)

// ReadPeerCredentials reports that kernel Unix-domain peer credentials are
// unavailable on this platform.
func ReadPeerCredentials(net.Conn) (PeerIdentity, error) {
	return PeerIdentity{}, errors.New("peer credentials are not supported on this platform")
}

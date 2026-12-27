// cspell:ignore ngroups

package helper

import (
	"fmt"
	"net"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// PeerIdentity is the kernel-authenticated identity of a helper client.
type PeerIdentity struct {
	UID    uint32
	GID    uint32
	Groups []uint32
}

// HasGroup reports whether the peer belongs to gid as its effective or
// supplementary group.
func (p PeerIdentity) HasGroup(gid uint32) bool {
	if p.GID == gid {
		return true
	}
	for _, group := range p.Groups {
		if group == gid {
			return true
		}
	}
	return false
}

// AuthorizePeer checks kernel peer credentials against the root-owned policy
// allowlist. Root UID 0 is always an administrator and all other peers are
// denied unless their UID or one of their groups is explicitly allowed.
func (p *Policy) AuthorizePeer(peer PeerIdentity) error {
	if p == nil || p.Version != PolicyVersion {
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "helper policy is unavailable"}
	}
	if peer.UID == 0 {
		return nil
	}
	if _, ok := p.Policy.AllowedUIDs[peer.UID]; ok {
		return nil
	}
	for gid := range p.Policy.AllowedGIDs {
		if peer.HasGroup(gid) {
			return nil
		}
	}
	return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "peer is not authorised"}
}

// Authenticate reads kernel peer credentials from conn and authorises them
// against policy. On authorisation failure the kernel-derived identity is
// returned so the server can audit the denial.
func Authenticate(conn net.Conn, policy *Policy) (PeerIdentity, error) {
	return authenticate(conn, policy, ReadPeerCredentials)
}

type peerReader func(net.Conn) (PeerIdentity, error)

func authenticate(conn net.Conn, policy *Policy, read peerReader) (PeerIdentity, error) {
	peer, err := read(conn)
	if err != nil {
		return PeerIdentity{}, err
	}
	if err := policy.AuthorizePeer(peer); err != nil {
		return peer, err
	}
	return peer, nil
}

func normalizePeerIdentity(uid uint32, ngroups int16, groups []uint32) (PeerIdentity, error) {
	if ngroups <= 0 || int(ngroups) > len(groups) {
		return PeerIdentity{}, fmt.Errorf("invalid peer group count %d", ngroups)
	}
	count := int(ngroups)
	normalized := append([]uint32(nil), groups[:count]...)
	return PeerIdentity{UID: uid, GID: normalized[0], Groups: normalized}, nil
}

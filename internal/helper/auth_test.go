// cspell:ignore ngroups

package helper

import (
	"errors"
	"net"
	"reflect"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func TestNormalizePeerIdentity(t *testing.T) {
	groups := []uint32{4500, 100, 200, 999}
	peer, err := normalizePeerIdentity(1234, 3, groups)
	if err != nil {
		t.Fatalf("normalizePeerIdentity(valid) = %v", err)
	}
	want := PeerIdentity{UID: 1234, GID: 4500, Groups: []uint32{4500, 100, 200}}
	if !reflect.DeepEqual(peer, want) {
		t.Fatalf("normalizePeerIdentity(valid) = %+v, want %+v", peer, want)
	}
	groups[0] = 7
	if peer.Groups[0] != 4500 {
		t.Fatal("normalizePeerIdentity aliased the source group slice")
	}
	for _, ngroups := range []int16{0, -1, 5} {
		if _, err := normalizePeerIdentity(1, ngroups, groups); err == nil {
			t.Fatalf("normalizePeerIdentity(ngroups=%d) accepted invalid input", ngroups)
		}
	}
	single, err := normalizePeerIdentity(0, 1, []uint32{0})
	if err != nil || single.GID != 0 || len(single.Groups) != 1 {
		t.Fatalf("normalizePeerIdentity(single) = %+v, %v", single, err)
	}
}

func TestAuthorizePeer(t *testing.T) {
	allowed := &Policy{Version: PolicyVersion, Policy: AccessPolicy{
		AllowedUIDs: map[uint32]struct{}{1001: {}},
		AllowedGIDs: map[uint32]struct{}{4500: {}, 2000: {}},
	}}
	cases := []struct {
		name   string
		policy *Policy
		peer   PeerIdentity
		want   bool
	}{
		{"root", &Policy{Version: PolicyVersion}, PeerIdentity{UID: 0}, true},
		{"allowed user", allowed, PeerIdentity{UID: 1001, GID: 1, Groups: []uint32{1}}, true},
		{"allowed effective group", allowed, PeerIdentity{UID: 1002, GID: 4500, Groups: []uint32{4500}}, true},
		{"allowed supplementary group", allowed, PeerIdentity{UID: 1003, GID: 10, Groups: []uint32{10, 2000}}, true},
		{"allowed direct group", allowed, PeerIdentity{UID: 1004, GID: 2000}, true},
		{"denied uid", allowed, PeerIdentity{UID: 1005, GID: 10, Groups: []uint32{10}}, false},
		{"nil policy", nil, PeerIdentity{UID: 0}, false},
		{"wrong version", &Policy{Version: 0, Policy: allowed.Policy}, PeerIdentity{UID: 1001}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.policy.AuthorizePeer(tc.peer)
			if tc.want {
				if err != nil {
					t.Fatalf("AuthorizePeer() = %v", err)
				}
				return
			}
			detail, ok := protocol.AsErrorDetail(err)
			if !ok || detail.Code != protocol.CodeUnauthorized || detail.Message == "" {
				t.Fatalf("AuthorizePeer() error = %v, want unauthorized detail", err)
			}
		})
	}
}

func TestAuthenticateFlow(t *testing.T) {
	policy := &Policy{Version: PolicyVersion, Policy: AccessPolicy{
		AllowedUIDs: map[uint32]struct{}{1001: {}},
	}}
	peer := PeerIdentity{UID: 1001, GID: 4500, Groups: []uint32{4500}}
	got, err := authenticate(nil, policy, func(net.Conn) (PeerIdentity, error) {
		return PeerIdentity{}, errors.New("read")
	})
	if err == nil || got.UID != 0 || len(got.Groups) != 0 {
		t.Fatalf("authenticate(read error) = %+v, %v", got, err)
	}
	got, err = authenticate(nil, policy, func(net.Conn) (PeerIdentity, error) { return peer, nil })
	if err != nil || !reflect.DeepEqual(got, peer) {
		t.Fatalf("authenticate(allowed) = %+v, %v", got, err)
	}
	got, err = authenticate(
		nil,
		&Policy{Version: PolicyVersion},
		func(net.Conn) (PeerIdentity, error) { return peer, nil },
	)
	detail, ok := protocol.AsErrorDetail(err)
	if !ok || detail.Code != protocol.CodeUnauthorized || !reflect.DeepEqual(got, peer) {
		t.Fatalf("authenticate(denied) = %+v, %v", got, err)
	}
	if got, err := Authenticate(nil, policy); err == nil || got.UID != 0 || len(got.Groups) != 0 {
		t.Fatalf("Authenticate(invalid conn) = %+v, %v", got, err)
	}
}

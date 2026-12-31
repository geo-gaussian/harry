package helper

import (
	"context"
	"encoding/json"
	"net"
	"testing"

	"github.com/geo-gaussian/harry/internal/lifecycle"
)

func TestClientNetworkLifecycleMembershipAdapter(t *testing.T) {
	var connectParams NetworkConnectParams
	var disconnectParams NetworkDisconnectParams
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		switch request.Operation {
		case "network.connect":
			_ = json.Unmarshal(request.Params, &connectParams)
			writeProto(conn, response(request.ID,
				`{"network":{"id":"abcdef0123","name":"app"},"membership":{`+
					`"id":"b1b2c3d4e5","network_id":"abcdef0123","jail_id":"aaaaaaaaaa",`+
					`"ip_address":"10.50.0.2","state":"active"}}`))
		case "network.disconnect":
			_ = json.Unmarshal(request.Params, &disconnectParams)
			writeProto(conn, response(request.ID,
				`{"network":{"id":"abcdef0123","name":"app"},"membership":{`+
					`"id":"b1b2c3d4e5","network_id":"abcdef0123","jail_id":"aaaaaaaaaa",`+
					`"ip_address":"10.50.0.2","state":"active"}}`))
		}
	})
	networkClient, err := NewNetworkClient(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	network, membership, err := networkClient.ConnectJail(ctx, lifecycle.NetworkConnectRequest{
		Network: "app", JailID: "aaaaaaaaaa", JailName: "web",
		IPAddress: "10.50.0.2", Aliases: []string{"web"},
	})
	if err != nil || network.ID != "abcdef0123" || membership.ID != "b1b2c3d4e5" ||
		connectParams.Jail != "aaaaaaaaaa" || connectParams.JailID != "aaaaaaaaaa" ||
		connectParams.JailName != "web" || connectParams.IPAddress != "10.50.0.2" ||
		len(connectParams.Aliases) != 1 || connectParams.Aliases[0] != "web" {
		t.Fatalf("ConnectJail = %+v, %+v, %v params=%+v", network, membership, err, connectParams)
	}
	_, _, err = networkClient.DisconnectJail(ctx, "app", "aaaaaaaaaa", true)
	if err != nil || disconnectParams.Network != "app" || disconnectParams.Jail != "aaaaaaaaaa" ||
		!disconnectParams.Force {
		t.Fatalf("DisconnectJail = %v params=%+v", err, disconnectParams)
	}
}

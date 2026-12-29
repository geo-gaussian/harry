//go:build unix

package helper

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

func TestClientJailStartWithLogDescriptor(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "logs", "a1b2c3d4e5.log")
	clientConn, serverConn := unixConnPair(t)
	serverErr := make(chan error, 1)
	go func() {
		body, descriptor, err := readInitialFrame(serverConn)
		if err != nil {
			serverErr <- err
			return
		}
		message, err := protocol.DecodeMessage(body)
		if err != nil {
			serverErr <- err
			return
		}
		request, ok := message.(protocol.Request)
		if !ok || request.Operation != "jail.start" {
			serverErr <- jail.ErrInvalidParams
			return
		}
		var params JailStartParams
		if err := json.Unmarshal(request.Params, &params); err != nil {
			serverErr <- err
			return
		}
		if params.Name != "demo" || descriptor == nil {
			serverErr <- jail.ErrInvalidParams
			return
		}
		if _, err := descriptor.WriteString("logged"); err != nil {
			serverErr <- err
			return
		}
		_ = descriptor.Close()
		writeProto(serverConn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			OK: true, Result: json.RawMessage(`{"jid":9}`),
		})
		serverErr <- nil
	}()
	client, err := NewClient(ClientOptions{SocketPath: "/tmp/harry-jail-client.sock"})
	if err != nil {
		t.Fatal(err)
	}
	client.dial = func(context.Context, string) (net.Conn, error) { return clientConn, nil }
	jailClient, _ := NewJailClient(client)
	jid, err := jailClient.Start(context.Background(), jail.Params{
		ID: "a1b2c3d4e5", Name: "demo", Dataset: "tank/harry/jails/a1b2c3d4e5",
		IP4Addr: "10.0.0.2", DevfsRuleset: "10", LogPath: logPath,
	})
	if err != nil || jid != 9 {
		t.Fatalf("Start = %d, %v", jid, err)
	}
	if err := <-serverErr; err != nil {
		t.Fatalf("server = %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil || string(data) != "logged" {
		t.Fatalf("log = %q, %v", data, err)
	}
}

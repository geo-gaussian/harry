//go:build unix

package helper

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func unixConnPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	path := filepath.Join(shortTempDir(t), "pair.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan *net.UnixConn, 1)
	go func() {
		conn, acceptErr := listener.AcceptUnix()
		if acceptErr == nil {
			accepted <- conn
		}
		close(accepted)
	}()
	clientConn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	server := <-accepted
	if server == nil {
		t.Fatal("unix listener did not accept")
	}
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = server.Close()
		_ = listener.Close()
	})
	return clientConn, server
}

func TestClientDescriptorValidation(t *testing.T) {
	dir := shortTempDir(t)
	valid, err := os.CreateTemp(dir, "valid")
	if err != nil {
		t.Fatal(err)
	}
	defer valid.Close()
	closed, err := os.CreateTemp(dir, "closed")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	directory, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	if err := validateDescriptor(nil); !errors.Is(err, ErrInvalidDescriptor) {
		t.Fatalf("nil descriptor = %v", err)
	}
	for _, file := range []*os.File{directory, closed} {
		if err := validateDescriptor(file); !errors.Is(err, ErrInvalidDescriptor) {
			t.Fatalf("invalid descriptor = %v", err)
		}
	}
	if err := validateDescriptor(valid); err != nil {
		t.Fatalf("valid descriptor = %v", err)
	}
	oldGeteuid := clientGeteuid
	clientGeteuid = func() int { return oldGeteuid() + 1 }
	defer func() { clientGeteuid = oldGeteuid }()
	if err := validateDescriptor(valid); !errors.Is(err, ErrInvalidDescriptor) {
		t.Fatalf("foreign descriptor = %v", err)
	}
	client, _ := NewClient(ClientOptions{SocketPath: "/tmp/harry-client-test.sock"})
	client.dial = func(context.Context, string) (net.Conn, error) {
		t.Fatal("dial called after invalid descriptor")
		return nil, nil
	}
	if err := client.Call(context.Background(), CallOptions{
		Operation: "helper.info", Descriptor: directory,
	}, nil); !errors.Is(err, ErrInvalidDescriptor) {
		t.Fatalf("call invalid descriptor = %v", err)
	}
}

func TestClientDescriptorPassing(t *testing.T) {
	file, err := os.CreateTemp(shortTempDir(t), "pass")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("payload"); err != nil {
		t.Fatal(err)
	}
	clientSide, serverSide := unixConnPair(t)
	client, _ := NewClient(ClientOptions{SocketPath: "/tmp/harry-client-test.sock"})
	client.dial = func(context.Context, string) (net.Conn, error) { return clientSide, nil }
	client.idSource = func() (string, error) { return "req-1", nil }
	done := make(chan bool, 1)
	go func() {
		buffer := make([]byte, 4096)
		oob := make([]byte, syscall.CmsgSpace(4))
		n, controlBytes, _, _, readErr := serverSide.ReadMsgUnix(buffer, oob)
		if readErr != nil || n < protocol.FrameHeaderSize ||
			int(binary.BigEndian.Uint32(buffer[:protocol.FrameHeaderSize])) != n-protocol.FrameHeaderSize {
			done <- false
			return
		}
		message, decodeErr := protocol.DecodeMessage(buffer[protocol.FrameHeaderSize:n])
		request, ok := message.(protocol.Request)
		if decodeErr != nil || !ok || request.ID != "req-1" {
			done <- false
			return
		}
		controls, err := syscall.ParseSocketControlMessage(oob[:controlBytes])
		if err != nil || len(controls) != 1 {
			done <- false
			return
		}
		fds, err := syscall.ParseUnixRights(&controls[0])
		if err != nil || len(fds) != 1 {
			done <- false
			return
		}
		received := os.NewFile(uintptr(fds[0]), "received")
		info, statErr := received.Stat()
		received.Close()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != int64(len("payload")) {
			done <- false
			return
		}
		writeProto(serverSide, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			OK: true, Result: json.RawMessage(`{}`),
		})
		done <- true
	}()
	if err := client.Call(context.Background(), CallOptions{
		Operation: "helper.info", Descriptor: file,
	}, nil); err != nil {
		t.Fatalf("descriptor call = %v", err)
	}
	if !<-done {
		t.Fatal("server did not receive the verified descriptor and request")
	}
}

func TestClientDescriptorWriteFailures(t *testing.T) {
	file, err := os.CreateTemp(shortTempDir(t), "fail")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	clientSide, _ := unixConnPair(t)
	oldWrite := writeUnixMsg
	defer func() { writeUnixMsg = oldWrite }()
	writeUnixMsg = func(*net.UnixConn, []byte, []byte) (int, int, error) { return 1, 1, nil }
	if err := writeFrameWithDescriptor(clientSide, []byte(`{}`), file); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short descriptor write = %v", err)
	}
	writeUnixMsg = func(*net.UnixConn, []byte, []byte) (int, int, error) { return 0, 0, errors.New("send") }
	if err := writeFrameWithDescriptor(clientSide, []byte(`{}`), file); err == nil || err.Error() != "send" {
		t.Fatalf("descriptor write error = %v", err)
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	if err := writeFrameWithDescriptor(clientConn, []byte(`{}`), file); !errors.Is(err, ErrDescriptorUnsupported) {
		t.Fatalf("descriptor non-unix connection = %v", err)
	}
}

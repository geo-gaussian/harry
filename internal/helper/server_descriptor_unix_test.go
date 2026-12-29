// cspell:ignore oobn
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
	"syscall"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func descriptorRequest(operation string) protocol.Request {
	return protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version, ID: "req-1",
		Operation: operation, Params: json.RawMessage(`{}`),
	}
}

func writeRawDescriptorRequest(t *testing.T, conn *net.UnixConn, request protocol.Request, fds ...int) {
	t.Helper()
	body, err := protocol.EncodeMessage(request)
	if err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, protocol.FrameHeaderSize+len(body))
	binary.BigEndian.PutUint32(frame[:protocol.FrameHeaderSize], uint32(len(body)))
	copy(frame[protocol.FrameHeaderSize:], body)
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	if _, _, err := conn.WriteMsgUnix(frame, oob, nil); err != nil {
		t.Fatal(err)
	}
}

func descriptorTempFile(t *testing.T, content string, mode os.FileMode) *os.File {
	t.Helper()
	file, err := os.CreateTemp(shortTempDir(t), "descriptor")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if err := file.Chmod(mode); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func TestServerDescriptorPassingAndRejection(t *testing.T) {
	installTestServerHooks(t)
	uid := uint32(os.Geteuid())
	serverAuthenticate = func(net.Conn, *Policy) (PeerIdentity, error) {
		return PeerIdentity{UID: uid, GID: uid, Groups: []uint32{uid}}, nil
	}
	dispatcher := NewDispatcher()
	if err := dispatcher.Register("jail.start", HandlerFunc(func(
		ctx context.Context, _ PeerIdentity, _ protocol.Request,
	) (any, error) {
		file := RequestDescriptorFromContext(ctx)
		if file == nil {
			return nil, errors.New("descriptor missing")
		}
		data, err := io.ReadAll(file)
		if err != nil {
			return nil, err
		}
		return map[string]string{"content": string(data)}, nil
	})); err != nil {
		t.Fatal(err)
	}
	server, _, _ := newTestServer(t, testLimits(), dispatcher)
	serverConn, clientConn := unixConnPair(t)
	done := startHandleConn(t, server, serverConn)
	file := descriptorTempFile(t, "payload", 0o600)
	writeRawDescriptorRequest(t, clientConn, descriptorRequest("jail.start"), int(file.Fd()))
	message := readMessage(t, clientConn).(protocol.Response)
	if !message.OK || string(message.Result) != `{"content":"payload"}` {
		t.Fatalf("descriptor response = %#v", message)
	}
	_ = clientConn.Close()
	waitChannel(t, done)

	for _, tc := range []struct {
		name string
		file func(t *testing.T) *os.File
		code protocol.ErrorCode
	}{
		{"not regular", func(t *testing.T) *os.File {
			dir, err := os.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dir.Close() })
			return dir
		}, protocol.CodeInvalidArgument},
		{"compatible mode", func(t *testing.T) *os.File {
			return descriptorTempFile(t, "x", 0o666)
		}, protocol.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serverConn, clientConn := unixConnPair(t)
			done := startHandleConn(t, server, serverConn)
			file := tc.file(t)
			writeRawDescriptorRequest(t, clientConn, descriptorRequest("jail.start"), int(file.Fd()))
			response := readMessage(t, clientConn).(protocol.Response)
			if response.OK || response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("response = %#v", response)
			}
			_ = clientConn.Close()
			waitChannel(t, done)
		})
	}
	t.Run("foreign owner", func(t *testing.T) {
		serverAuthenticate = func(net.Conn, *Policy) (PeerIdentity, error) {
			return PeerIdentity{UID: uid + 1, GID: uid + 1}, nil
		}
		defer func() {
			serverAuthenticate = func(net.Conn, *Policy) (PeerIdentity, error) {
				return PeerIdentity{UID: uid, GID: uid}, nil
			}
		}()
		serverConn, clientConn := unixConnPair(t)
		done := startHandleConn(t, server, serverConn)
		file := descriptorTempFile(t, "payload", 0o600)
		writeRawDescriptorRequest(t, clientConn, descriptorRequest("jail.start"), int(file.Fd()))
		response := readMessage(t, clientConn).(protocol.Response)
		if response.OK || response.Error == nil || response.Error.Code != protocol.CodeUnauthorized {
			t.Fatalf("foreign response = %#v", response)
		}
		_ = clientConn.Close()
		waitChannel(t, done)
	})
	t.Run("operation rejects descriptor", func(t *testing.T) {
		infoDispatcher := NewDispatcher()
		if err := infoDispatcher.Register("helper.info", HandlerFunc(func(
			context.Context, PeerIdentity, protocol.Request,
		) (any, error) {
			return map[string]bool{"ok": true}, nil
		})); err != nil {
			t.Fatal(err)
		}
		infoServer, _, _ := newTestServer(t, testLimits(), infoDispatcher)
		serverConn, clientConn := unixConnPair(t)
		done := startHandleConn(t, infoServer, serverConn)
		file := descriptorTempFile(t, "payload", 0o600)
		writeRawDescriptorRequest(t, clientConn, descriptorRequest("helper.info"), int(file.Fd()))
		response := readMessage(t, clientConn).(protocol.Response)
		if response.OK || response.Error == nil || response.Error.Code != protocol.CodeInvalidArgument {
			t.Fatalf("helper.info response = %#v", response)
		}
		_ = clientConn.Close()
		waitChannel(t, done)
	})
}

func TestReadInitialFrameDescriptorErrors(t *testing.T) {
	file := descriptorTempFile(t, "x", 0o600)
	closed, err := os.CreateTemp(t.TempDir(), "closed")
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	uid := uint32(os.Geteuid())
	if err := validateServerDescriptor(PeerIdentity{UID: uid}, nil); err != nil {
		t.Fatalf("nil descriptor = %v", err)
	}
	if err := validateServerDescriptor(PeerIdentity{UID: uid}, closed); err == nil {
		t.Fatal("closed descriptor accepted")
	}
	if err := validateServerDescriptor(PeerIdentity{UID: uid + 1}, file); err == nil {
		t.Fatal("foreign owner accepted")
	}
	closeRequestDescriptors([]*os.File{nil, file})

	oldRead, oldParse, oldRights := readUnixMessage, parseControlMessages, parseUnixRights
	defer func() {
		readUnixMessage, parseControlMessages, parseUnixRights = oldRead, oldParse, oldRights
	}()
	serverConn, clientConn := unixConnPair(t)
	_ = clientConn.Close()
	if body, descriptor, err := readInitialFrame(serverConn); err == nil || body != nil || descriptor != nil {
		_ = body
		t.Fatalf("empty connection = %v", err)
	}
	readUnixMessage = func(*net.UnixConn, []byte, []byte) (int, int, int, error) {
		return 0, 0, 0, io.EOF
	}
	if _, _, err := readInitialFrame(serverConn); !errors.Is(err, io.EOF) {
		t.Fatalf("EOF read error = %v", err)
	}
	readUnixMessage = func(*net.UnixConn, []byte, []byte) (int, int, int, error) {
		return 0, 0, 0, errors.New("read")
	}
	if _, _, err := readInitialFrame(serverConn); err == nil {
		t.Fatal("read error ignored")
	}
	readUnixMessage = func(*net.UnixConn, []byte, []byte) (int, int, int, error) {
		return 0, 0, syscall.MSG_CTRUNC, nil
	}
	if _, _, err := readInitialFrame(serverConn); err == nil {
		t.Fatal("truncated control message accepted")
	}
	readUnixMessage = func(*net.UnixConn, []byte, []byte) (int, int, int, error) {
		return 0, 0, 0, nil
	}
	if _, _, err := readInitialFrame(serverConn); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("zero prefix = %v", err)
	}
	readUnixMessage = oldRead

	// Partial prefix and body read failures.
	serverConn, clientConn = unixConnPair(t)
	readUnixMessage = func(conn *net.UnixConn, frame, oob []byte) (int, int, int, error) {
		n, oobn, flags, _, err := conn.ReadMsgUnix(frame[:2], oob)
		return n, oobn, flags, err
	}
	go func() {
		writeFrame(t, clientConn, descriptorRequest("helper.info"))
	}()
	body, descriptor, err := readInitialFrame(serverConn)
	if err != nil || descriptor != nil || len(body) == 0 {
		_ = body
		t.Fatalf("partial prefix = %v", err)
	}
	_ = clientConn.Close()
	_ = serverConn.Close()

	serverConn, clientConn = unixConnPair(t)
	if _, err := clientConn.Write([]byte{0, 0}); err != nil {
		t.Fatal(err)
	}
	_ = clientConn.Close()
	if _, _, err := readInitialFrame(serverConn); err == nil {
		t.Fatal("truncated prefix accepted")
	}
	_ = serverConn.Close()
	readUnixMessage = oldRead

	serverConn, clientConn = unixConnPair(t)
	length := make([]byte, 4)
	if _, err := clientConn.Write(length); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readInitialFrame(serverConn); err == nil {
		t.Fatal("zero frame length accepted")
	}
	_ = clientConn.Close()
	_ = serverConn.Close()

	// Truncated body closes a received descriptor.
	serverConn, clientConn = unixConnPair(t)
	bodyBytes := []byte(`{"kind":"request"}`)
	frame := make([]byte, protocol.FrameHeaderSize+3)
	binary.BigEndian.PutUint32(frame[:protocol.FrameHeaderSize], uint32(len(bodyBytes)))
	copy(frame[protocol.FrameHeaderSize:], bodyBytes[:3])
	bodyFile := descriptorTempFile(t, "body", 0o600)
	oob := syscall.UnixRights(int(bodyFile.Fd()))
	if _, _, err := clientConn.WriteMsgUnix(frame, oob, nil); err != nil {
		t.Fatal(err)
	}
	_ = clientConn.Close()
	if _, _, err := readInitialFrame(serverConn); err == nil {
		t.Fatal("truncated body accepted")
	}
	_ = serverConn.Close()

	// Multiple descriptors in one control and malformed control messages.
	serverConn, clientConn = unixConnPair(t)
	one := descriptorTempFile(t, "one", 0o600)
	two := descriptorTempFile(t, "two", 0o600)
	writeRawDescriptorRequest(t, clientConn, descriptorRequest("jail.start"),
		int(one.Fd()), int(two.Fd()))
	if body, descriptor, err := readInitialFrame(serverConn); err == nil || body != nil || descriptor != nil {
		_ = body
		t.Fatal("multiple descriptors accepted")
	}
	_ = clientConn.Close()
	_ = serverConn.Close()

	parseControlMessages = func([]byte) ([]syscall.SocketControlMessage, error) {
		return nil, errors.New("control parse")
	}
	if _, err := parseRequestDescriptor([]byte{1}); err == nil {
		t.Fatal("control parse error ignored")
	}
	parseControlMessages = func([]byte) ([]syscall.SocketControlMessage, error) {
		return []syscall.SocketControlMessage{{Header: syscall.Cmsghdr{
			Level: syscall.SOL_SOCKET, Type: 0,
		}}}, nil
	}
	if _, err := parseRequestDescriptor([]byte{1}); err == nil {
		t.Fatal("unexpected control message accepted")
	}
	parseControlMessages = func([]byte) ([]syscall.SocketControlMessage, error) {
		return []syscall.SocketControlMessage{{Header: syscall.Cmsghdr{
			Level: syscall.SOL_SOCKET, Type: syscall.SCM_RIGHTS,
		}}}, nil
	}
	parseUnixRights = func(*syscall.SocketControlMessage) ([]int, error) {
		return nil, errors.New("rights parse")
	}
	if _, err := parseRequestDescriptor([]byte{1}); err == nil {
		t.Fatal("rights parse error ignored")
	}
	parseUnixRights = func(*syscall.SocketControlMessage) ([]int, error) { return nil, nil }
	if _, err := parseRequestDescriptor([]byte{1}); err == nil {
		t.Fatal("empty rights accepted")
	}
	parseUnixRights = func(*syscall.SocketControlMessage) ([]int, error) {
		return []int{int(one.Fd()), int(two.Fd())}, nil
	}
	if _, err := parseRequestDescriptor([]byte{1}); err == nil {
		t.Fatal("two rights accepted")
	}
}

// cspell:ignore oobn
//go:build unix

package helper

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

var (
	readUnixMessage = func(conn *net.UnixConn, frame, oob []byte) (int, int, int, error) {
		n, oobn, flags, _, err := conn.ReadMsgUnix(frame, oob)
		return n, oobn, flags, err
	}
	parseControlMessages = syscall.ParseSocketControlMessage
	parseUnixRights      = syscall.ParseUnixRights
)

func readInitialFrame(conn net.Conn) ([]byte, *os.File, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		body, err := protocol.ReadFrame(conn)
		return body, nil, err
	}
	header := make([]byte, protocol.FrameHeaderSize)
	oob := make([]byte, syscall.CmsgSpace(16*4))
	n, oobn, flags, err := readUnixMessage(unixConn, header, oob)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil, io.EOF
		}
		return nil, nil, fmt.Errorf("reading helper frame prefix: %w", err)
	}
	if flags&syscall.MSG_CTRUNC != 0 {
		return nil, nil, protocol.ErrorDetail{
			Code: protocol.CodeTooLarge, Message: "descriptor control message was truncated",
		}
	}
	if n == 0 {
		return nil, nil, io.ErrUnexpectedEOF
	}
	if n < len(header) {
		if _, err := io.ReadFull(conn, header[n:]); err != nil {
			return nil, nil, err
		}
	}
	length := binary.BigEndian.Uint32(header)
	if length == 0 || length > protocol.MaxFrameBytes {
		return nil, nil, protocol.ErrorDetail{
			Code: protocol.CodeBadFrame, Message: "invalid helper frame length",
		}
	}
	descriptor, err := parseRequestDescriptor(oob[:oobn])
	if err != nil {
		return nil, nil, err
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(conn, body); err != nil {
		closeRequestDescriptor(descriptor)
		return nil, nil, err
	}
	return body, descriptor, nil
}

func parseRequestDescriptor(oob []byte) (*os.File, error) {
	if len(oob) == 0 {
		return nil, nil
	}
	controls, err := parseControlMessages(oob)
	if err != nil {
		return nil, err
	}
	files := make([]*os.File, 0, 1)
	for _, control := range controls {
		if control.Header.Level != syscall.SOL_SOCKET || control.Header.Type != syscall.SCM_RIGHTS {
			closeRequestDescriptors(files)
			return nil, protocol.ErrorDetail{
				Code:    protocol.CodeInvalidArgument,
				Message: "unsupported descriptor control message",
			}
		}
		fds, err := parseUnixRights(&control)
		if err != nil {
			closeRequestDescriptors(files)
			return nil, err
		}
		for _, fd := range fds {
			if len(files) >= 1 {
				_ = syscall.Close(fd)
				closeRequestDescriptors(files)
				return nil, protocol.ErrorDetail{
					Code:    protocol.CodeInvalidArgument,
					Message: "at most one descriptor may accompany a request",
				}
			}
			files = append(files, os.NewFile(uintptr(fd), "helper-request-descriptor"))
		}
	}
	if len(files) == 0 {
		return nil, protocol.ErrorDetail{
			Code:    protocol.CodeInvalidArgument,
			Message: "descriptor control message carried no file",
		}
	}
	return files[0], nil
}

func closeRequestDescriptors(files []*os.File) {
	for _, file := range files {
		closeRequestDescriptor(file)
	}
}

func closeRequestDescriptor(file *os.File) {
	if file != nil {
		_ = file.Close()
	}
}

func validateServerDescriptor(peer PeerIdentity, file *os.File) error {
	if file == nil {
		return nil
	}
	info, err := file.Stat()
	if err != nil {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "descriptor is unreadable"}
	}
	if !info.Mode().IsRegular() {
		return protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "descriptor must be a regular file",
		}
	}
	uid, ok := fileOwnerUID(info)
	if !ok || uid != peer.UID {
		return protocol.ErrorDetail{
			Code: protocol.CodeUnauthorized, Message: "descriptor must be owned by the peer",
		}
	}
	if info.Mode().Perm()&0o022 != 0 || info.Mode().Perm()&0o200 == 0 {
		return protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "descriptor mode is not compatible",
		}
	}
	return nil
}

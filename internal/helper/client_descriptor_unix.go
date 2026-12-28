//go:build unix

package helper

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

var writeUnixMsg = func(conn *net.UnixConn, frame, oob []byte) (int, int, error) {
	return conn.WriteMsgUnix(frame, oob, nil)
}

func validateDescriptor(file *os.File) error {
	if file == nil {
		return ErrInvalidDescriptor
	}
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidDescriptor, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: not a regular file", ErrInvalidDescriptor)
	}
	uid, ok := fileOwnerUID(info)
	if !ok || uid != uint32(clientGeteuid()) {
		return fmt.Errorf("%w: not owned by caller", ErrInvalidDescriptor)
	}
	return nil
}

func writeFrameWithDescriptor(conn net.Conn, body []byte, file *os.File) error {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return ErrDescriptorUnsupported
	}
	frame := make([]byte, protocol.FrameHeaderSize+len(body))
	binary.BigEndian.PutUint32(frame[:protocol.FrameHeaderSize], uint32(len(body)))
	copy(frame[protocol.FrameHeaderSize:], body)
	oob := syscall.UnixRights(int(file.Fd()))
	written, oobWritten, err := writeUnixMsg(unixConn, frame, oob)
	if err != nil {
		return err
	}
	if written != len(frame) || oobWritten != len(oob) {
		return io.ErrShortWrite
	}
	return nil
}

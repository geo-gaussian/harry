//go:build !unix

package helper

import (
	"net"
	"os"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func readInitialFrame(conn net.Conn) ([]byte, *os.File, error) {
	body, err := protocol.ReadFrame(conn)
	return body, nil, err
}

func validateServerDescriptor(PeerIdentity, *os.File) error {
	return protocol.ErrorDetail{
		Code: protocol.CodeUnavailable, Message: "descriptor passing is unavailable",
	}
}

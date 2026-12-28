//go:build !unix

package helper

import (
	"net"
	"os"
)

func validateDescriptor(*os.File) error { return ErrDescriptorUnsupported }

func writeFrameWithDescriptor(net.Conn, []byte, *os.File) error { return ErrDescriptorUnsupported }

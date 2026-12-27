//go:build !unix

package helper

import (
	"context"
	"errors"
)

func runProbeProcess(context.Context, PeerIdentity, string, []string) (int, error) {
	return 0, errors.New("source probing is not supported on this platform")
}

func probeSourcePath(SourceKind, string) int {
	return probeExitUnsupported
}

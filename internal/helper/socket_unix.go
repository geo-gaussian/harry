//go:build unix

package helper

import (
	"errors"
	"syscall"
)

func setRestrictiveUmask() func() {
	previous := syscall.Umask(0o177)
	return func() { syscall.Umask(previous) }
}

func staleSocketError(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT)
}

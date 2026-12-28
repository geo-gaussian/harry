//go:build !unix

package helper

func setRestrictiveUmask() func() { return func() {} }

func staleSocketError(error) bool { return false }

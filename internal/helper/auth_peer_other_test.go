//go:build !freebsd && !darwin

package helper

import "testing"

func TestReadPeerCredentialsUnsupported(t *testing.T) {
	if _, err := ReadPeerCredentials(nil); err == nil {
		t.Fatal("ReadPeerCredentials accepted an unsupported platform")
	}
}

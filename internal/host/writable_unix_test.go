//go:build freebsd || linux || darwin

package host

import (
	"path/filepath"
	"testing"
)

func TestWritable(t *testing.T) {
	if err := writable(t.TempDir()); err != nil {
		t.Fatalf("writable(temp dir) error: %v", err)
	}
	if err := writable(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("writable(missing) returned no error")
	}
}

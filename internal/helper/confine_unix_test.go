//go:build unix

// cspell:ignore Mkfifo

package helper

import (
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"golang.org/x/sys/unix"
)

func TestManagedRootRejectsSpecialFiles(t *testing.T) {
	rootDir := t.TempDir()
	fifo := filepath.Join(rootDir, "fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	root, err := OpenManagedRoot(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	_, err = root.OpenRegular("fifo")
	requireErrorCode(t, err, protocol.CodeInvalidPath)
	err = root.WriteRegular("fifo", []byte("x"), 0o600)
	requireErrorCode(t, err, protocol.CodeInvalidPath)
}

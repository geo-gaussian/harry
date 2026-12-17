//go:build freebsd || linux || darwin

package state

import (
	"errors"
	"os"
	"testing"
)

func TestLockFileAndUnlockFile(t *testing.T) {
	dir := t.TempDir()
	file, err := os.CreateTemp(dir, "lock")
	if err != nil {
		t.Fatalf("create lock file: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })

	if err := lockFile(file); err != nil {
		t.Fatalf("lockFile error: %v", err)
	}
	second, err := os.OpenFile(file.Name(), os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open second handle: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if err := lockFile(second); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lockFile error = %v, want ErrLocked", err)
	}
	if err := unlockFile(file); err != nil {
		t.Fatalf("unlockFile error: %v", err)
	}

	invalid := &fakeFile{fd: ^uintptr(0)}
	if err := lockFile(invalid); err == nil {
		t.Error("lockFile accepted an invalid file descriptor")
	}
	if err := unlockFile(invalid); err == nil {
		t.Error("unlockFile accepted an invalid file descriptor")
	}
}

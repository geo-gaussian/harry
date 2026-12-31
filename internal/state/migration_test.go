package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatePrivatePathValidation(t *testing.T) {
	ctx := context.Background()
	for _, dir := range []string{"/var/db/harry", "/var/db/harry/state", "/var/log/harry"} {
		if _, err := New(dir).LoadJails(ctx); !errors.Is(err, ErrLegacyState) {
			t.Fatalf("legacy dir %q error = %v", dir, err)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := New(missing).LoadJails(ctx); err != nil {
		t.Fatalf("missing dir load = %v", err)
	}
	oldLstat, oldOwner, oldRead := stateLstat, stateOwnedByUser, stateReadFile
	t.Cleanup(func() { stateLstat, stateOwnedByUser, stateReadFile = oldLstat, oldOwner, oldRead })
	stateLstat = func(string) (os.FileInfo, error) { return nil, errors.New("lstat failed") }
	if _, err := New(t.TempDir()).LoadJails(ctx); err == nil ||
		!strings.Contains(err.Error(), "inspecting state directory") {
		t.Fatalf("dir lstat error = %v", err)
	}
	stateLstat = oldLstat
	fileDir := filepath.Join(t.TempDir(), "not-dir")
	if err := os.WriteFile(fileDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(fileDir).LoadJails(ctx); !errors.Is(err, ErrLegacyState) {
		t.Fatalf("non-directory state dir error = %v", err)
	}
	stateOwnedByUser = func(os.FileInfo) bool { return false }
	if _, err := New(t.TempDir()).LoadJails(ctx); !errors.Is(err, ErrLegacyState) {
		t.Fatalf("foreign owned directory error = %v", err)
	}
	stateOwnedByUser = oldOwner
	if err := New(t.TempDir()).validatePrivatePath(""); err != nil {
		t.Fatalf("empty target error = %v", err)
	}
	calls := 0
	stateLstat = func(path string) (os.FileInfo, error) {
		calls++
		if calls == 2 {
			return nil, errors.New("file lstat failed")
		}
		return oldLstat(path)
	}
	dir := t.TempDir()
	if err := New(dir).validatePrivatePath(filepath.Join(dir, JailsName)); err == nil ||
		!strings.Contains(err.Error(), "inspecting state file") {
		t.Fatalf("file lstat error = %v", err)
	}
	stateLstat = oldLstat
	stateOwnedByUser = func(info os.FileInfo) bool { return info.IsDir() }
	path := filepath.Join(dir, JailsName)
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New(dir).validatePrivatePath(path); !errors.Is(err, ErrLegacyState) {
		t.Fatalf("foreign owned file error = %v", err)
	}
	stateOwnedByUser = oldOwner
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := New(dir).validatePrivatePath(path); !errors.Is(err, ErrLegacyState) {
		t.Fatalf("file permissions error = %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := New(dir).validatePrivatePath(link); !errors.Is(err, ErrLegacyState) {
		t.Fatalf("symlink state file error = %v", err)
	}
	stateReadFile = func(string) ([]byte, error) { return nil, errors.New("read failed") }
	if _, err := New(dir).LoadJails(ctx); err == nil || !strings.Contains(err.Error(), "reading") {
		t.Fatalf("read error = %v", err)
	}
	stateReadFile = oldRead
	if _, err := New("/var/db/harry").Lock(ctx); !errors.Is(err, ErrLegacyState) {
		t.Fatalf("legacy lock error = %v", err)
	}
	if err := New("/var/db/harry").SaveJails(ctx, JailsFile{}); !errors.Is(err, ErrLegacyState) {
		t.Fatalf("legacy save error = %v", err)
	}
}

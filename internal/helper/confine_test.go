package helper

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func requireErrorCode(t *testing.T, err error, code protocol.ErrorCode) {
	t.Helper()
	detail, ok := protocol.AsErrorDetail(err)
	if !ok || detail.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

func managedContent(t *testing.T, root *ManagedRoot, name string) string {
	file, err := root.OpenRegular(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOpenManagedRootValidation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for path, code := range map[string]protocol.ErrorCode{
		"managed":                     protocol.CodeInvalidPath,
		dir + "\x00x":                 protocol.CodeInvalidPath,
		filepath.Join(dir, "missing"): protocol.CodeNotFound,
		link:                          protocol.CodeInvalidPath,
		file:                          protocol.CodeInvalidPath,
	} {
		_, err := OpenManagedRoot(path)
		requireErrorCode(t, err, code)
	}
	root, err := OpenManagedRoot(dir)
	if err != nil {
		t.Fatalf("OpenManagedRoot() = %v", err)
	}
	if err := root.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if os.Geteuid() != 0 {
		locked := filepath.Join(dir, "locked")
		if err := os.Mkdir(locked, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
		_, err := OpenManagedRoot(locked)
		requireErrorCode(t, err, protocol.CodeInvalidPath)
	}
}

func TestManagedRootOperations(t *testing.T) {
	rootDir := t.TempDir()
	root, err := OpenManagedRoot(rootDir)
	if err != nil {
		t.Fatalf("OpenManagedRoot() = %v", err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if err := root.WriteRegular("file.txt", []byte("first"), 0o600); err != nil {
		t.Fatalf("WriteRegular() = %v", err)
	}
	if got := managedContent(t, root, "file.txt"); got != "first" {
		t.Fatalf("file content = %q", got)
	}
	if err := root.WriteRegular("file.txt", []byte("next"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := managedContent(t, root, "file.txt"); got != "next" {
		t.Fatalf("overwritten content = %q", got)
	}
	if err := os.Mkdir(filepath.Join(rootDir, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteRegular("dir/nested", []byte("nested"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := managedContent(t, root, "dir/nested"); got != "nested" {
		t.Fatalf("nested content = %q", got)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "locked"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(rootDir, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(rootDir, "locked"), 0o600) })
	if err := os.Symlink("file.txt", filepath.Join(rootDir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(rootDir, "dir-link"), 0o700); err != nil {
		t.Fatal(err)
	}
	escapeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(escapeDir, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(escapeDir, filepath.Join(rootDir, "escape")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		run  func() error
		code protocol.ErrorCode
	}{
		{"link open", func() error { _, err := root.OpenRegular("link"); return err }, protocol.CodeInvalidPath},
		{"link write", func() error { return root.WriteRegular("link", []byte("x"), 0o600) }, protocol.CodeInvalidPath},
		{"directory open", func() error { _, err := root.OpenRegular("dir-link"); return err }, protocol.CodeInvalidPath},
		{
			"directory write",
			func() error { return root.WriteRegular("dir-link", []byte("x"), 0o600) },
			protocol.CodeInvalidPath,
		},
		{"missing open", func() error { _, err := root.OpenRegular("missing"); return err }, protocol.CodeNotFound},
		{
			"missing parent write",
			func() error { return root.WriteRegular("missing/file", nil, 0o600) },
			protocol.CodeNotFound,
		},
		{
			"bad write mode",
			func() error { return root.WriteRegular("file.txt", nil, os.ModeDir|0o700) },
			protocol.CodeInvalidArgument,
		},
		{"escape read", func() error { _, err := root.OpenRegular("escape/secret"); return err }, protocol.CodePathEscape},
		{
			"escape write",
			func() error { return root.WriteRegular("escape/new", []byte("x"), 0o600) },
			protocol.CodePathEscape,
		},
		{"invalid open", func() error { _, err := root.OpenRegular("a/../b"); return err }, protocol.CodeInvalidPath},
		{"invalid write", func() error { return root.WriteRegular("/abs", nil, 0o600) }, protocol.CodeInvalidPath},
	}
	for _, tc := range cases {
		requireErrorCode(t, tc.run(), tc.code)
	}
	if os.Geteuid() != 0 {
		requireErrorCode(t, func() error { _, err := root.OpenRegular("locked"); return err }(), protocol.CodeInvalidPath)
	}
	for _, name := range []string{"", ".", "..", "../out", "a/../b", "a//b", "/abs", "a\x00b", "a/"} {
		requireErrorCode(t, validateRelativePath(name), protocol.CodeInvalidPath)
	}
}

func TestMapManagedError(t *testing.T) {
	for err, code := range map[error]protocol.ErrorCode{
		fs.ErrNotExist:   protocol.CodeNotFound,
		fs.ErrPermission: protocol.CodeInvalidPath,
		errors.New("openat bad: path escapes from parent"): protocol.CodePathEscape,
		errors.New("boom"): protocol.CodeInternal,
	} {
		requireErrorCode(t, mapManagedError(err), code)
	}
}

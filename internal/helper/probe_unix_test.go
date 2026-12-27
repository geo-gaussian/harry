//go:build unix

package helper

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNewProbeCommand(t *testing.T) {
	peer := PeerIdentity{UID: 123, GID: 456, Groups: []uint32{456, 7}}
	cmd := newProbeCommand(context.Background(), peer, "/usr/local/bin/harry", []string{"arg"})
	if cmd.Path != "/usr/local/bin/harry" || !reflect.DeepEqual(cmd.Args, []string{"/usr/local/bin/harry", "arg"}) ||
		cmd.Dir != "/" || !reflect.DeepEqual(cmd.Env, []string{"PATH=/usr/bin:/bin"}) {
		t.Fatalf("command = %+v", cmd)
	}
	cred := cmd.SysProcAttr.Credential
	if cred == nil || cred.Uid != 123 || cred.Gid != 456 || !reflect.DeepEqual(cred.Groups, []uint32{456, 7}) {
		t.Fatalf("credential = %+v", cred)
	}
	peer.Groups[0] = 999
	if cred.Groups[0] != 456 {
		t.Fatal("newProbeCommand aliased peer groups")
	}
	if _, err := runProbeProcess(context.Background(), peer, filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Fatal("runProbeProcess accepted a missing executable")
	}
}

func TestExecuteProbeProcess(t *testing.T) {
	run := func(env []string) (int, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExecuteProbeProcessHelper$")
		cmd.Env = append(os.Environ(), env...)
		return executeProbeProcess(cmd)
	}
	if code, err := run(nil); err != nil || code != probeExitOK {
		t.Fatalf("executeProbeProcess(success) = %d, %v", code, err)
	}
	if code, err := run([]string{"HARRY_PROBE_HELPER_EXIT=1"}); err != nil || code != 23 {
		t.Fatalf("executeProbeProcess(exit 23) = %d, %v", code, err)
	}
	if code, err := executeProbeProcess(exec.Command(filepath.Join(t.TempDir(), "missing"))); err == nil || code != 0 {
		t.Fatalf("executeProbeProcess(missing) = %d, %v", code, err)
	}
}

func TestExecuteProbeProcessHelper(t *testing.T) {
	if os.Getenv("HARRY_PROBE_HELPER_EXIT") == "1" {
		os.Exit(23)
	}
}

func TestProbeSourcePath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(root, "fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		kind SourceKind
		path string
		want int
	}{
		{SourceKind("other"), dir, probeExitInvalidPath},
		{SourceBind, "relative", probeExitInvalidPath},
		{SourceCopy, filepath.Join(root, "missing"), probeExitNotFound},
		{SourceCopy, link, probeExitInvalidPath},
		{SourceCopy, fifo, probeExitInvalidPath},
		{SourceBind, file, probeExitInvalidPath},
		{SourceCopy, filepath.Join(file, "child"), probeExitInvalidPath},
		{SourceBind, dir, probeExitOK},
		{SourceCopy, file, probeExitOK},
		{SourceCopy, dir, probeExitOK},
	}
	for _, tc := range cases {
		if got := probeSourcePath(tc.kind, tc.path); got != tc.want {
			t.Fatalf("probeSourcePath(%q, %q) = %d, want %d", tc.kind, tc.path, got, tc.want)
		}
	}
	if code, handled := RunSourceProbeChild([]string{probeChildArgument, string(SourceCopy), file}); !handled ||
		code != probeExitOK {
		t.Fatalf("RunSourceProbeChild(valid) = %d, %v", code, handled)
	}
}

func TestProbeSourcePathPermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks require an unprivileged user")
	}
	root := t.TempDir()
	file := filepath.Join(root, "unreadable-file")
	noRead := filepath.Join(root, "unreadable-dir")
	noExec := filepath.Join(root, "no-exec-dir")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{noRead, noExec} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, mode := range map[string]os.FileMode{file: 0, noRead: 0, noExec: 0o400} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	}
	for _, tc := range []struct {
		kind SourceKind
		path string
	}{{SourceCopy, file}, {SourceBind, noRead}, {SourceBind, noExec}, {SourceCopy, noExec}} {
		if got := probeSourcePath(tc.kind, tc.path); got != probeExitDenied {
			t.Fatalf("probeSourcePath(%q, %q) = %d, want %d", tc.kind, tc.path, got, probeExitDenied)
		}
	}
}

func TestClassifyProbeError(t *testing.T) {
	for err, want := range map[error]int{
		unix.ELOOP: probeExitInvalidPath, unix.EMLINK: probeExitInvalidPath, unix.ENOENT: probeExitNotFound,
		unix.EACCES: probeExitDenied, unix.EPERM: probeExitDenied, unix.ENOTDIR: probeExitInvalidPath,
		errors.New("boom"): probeExitFailed,
	} {
		if got := classifyProbeError(err); got != want {
			t.Fatalf("classifyProbeError(%v) = %d, want %d", err, got, want)
		}
	}
}

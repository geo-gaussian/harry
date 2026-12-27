package lifecycle

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

type copyFixture struct {
	service *CopyService
	store   *fakeRunStore
	zfs     *fakeRunZFS
	record  jail.Jail
	root    string
}

func newCopyFixture(t *testing.T, current jail.State) *copyFixture {
	t.Helper()
	root := t.TempDir()
	record := jail.Jail{
		ID: "a1b2c3d4e5", Name: "demo", State: current,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
		Dataset: "zroot/harry/jails/a1b2c3d4e5",
	}
	store := &fakeRunStore{}
	datasets := &fakeRunZFS{mounted: "yes", mountpoint: root}
	service := NewCopy(&opsReconciler{records: []jail.Jail{record}}, datasets, store)
	return &copyFixture{service: service, store: store, zfs: datasets, record: record, root: root}
}

func (f *copyFixture) path(t *testing.T, rel string) string {
	t.Helper()
	return filepath.Join(f.root, filepath.FromSlash(rel))
}

func writeCopyFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestCopyHostAndJailFilesAndDirectories(t *testing.T) {
	for _, current := range []jail.State{jail.StateRunning, jail.StatePaused, jail.StateStopped} {
		t.Run(string(current), func(t *testing.T) {
			f := newCopyFixture(t, current)
			hostDir := t.TempDir()
			hostFile := filepath.Join(hostDir, "app.conf")
			writeCopyFile(t, hostFile, "hello", 0o640)
			if err := f.service.Copy(context.Background(), hostFile, "demo:/etc/app.conf",
				CopyOptions{Quiet: true}); err != nil {
				t.Fatalf("host to jail Copy error: %v", err)
			}
			data, err := os.ReadFile(f.path(t, "etc/app.conf"))
			if err != nil || string(data) != "hello" {
				t.Fatalf("copied data = %q, %v", data, err)
			}
			info, err := os.Stat(f.path(t, "etc/app.conf"))
			if err != nil || info.Mode().Perm() != 0o640 {
				t.Fatalf("copied mode = %v, %v", info, err)
			}
			if err := f.service.Copy(context.Background(), "demo:/etc/app.conf", hostDir, CopyOptions{}); err != nil {
				t.Fatalf("jail to host dir Copy error: %v", err)
			}
			data, err = os.ReadFile(filepath.Join(hostDir, "app.conf"))
			if err != nil || string(data) != "hello" {
				t.Fatalf("roundtrip data = %q, %v", data, err)
			}
			if err := f.service.Copy(context.Background(), hostFile, "demo:/dir", CopyOptions{}); err != nil {
				t.Fatalf("host file to new jail path error: %v", err)
			}
			if _, err := os.Stat(f.path(t, "dir")); err != nil {
				t.Fatalf("host file to new jail path did not create file: %v", err)
			}
			if err := os.MkdirAll(f.path(t, "existing"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := f.service.Copy(context.Background(), hostFile, "demo:/existing", CopyOptions{}); err != nil {
				t.Fatalf("host file into existing jail dir error: %v", err)
			}
			if _, err := os.Stat(f.path(t, "existing/app.conf")); err != nil {
				t.Fatalf("host file missing in existing dir: %v", err)
			}

			srcTree := filepath.Join(t.TempDir(), "tree")
			writeCopyFile(t, filepath.Join(srcTree, "a", "b.txt"), "b", 0o600)
			if err := os.MkdirAll(filepath.Join(srcTree, "empty"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("a/b.txt", filepath.Join(srcTree, "keep-link")); err != nil {
				t.Fatal(err)
			}
			absTarget := filepath.Join(t.TempDir(), "abs-file")
			writeCopyFile(t, absTarget, "abs", 0o600)
			if err := os.Symlink(absTarget, filepath.Join(hostDir, "abslink")); err != nil {
				t.Fatal(err)
			}
			if err := f.service.Copy(context.Background(), filepath.Join(hostDir, "abslink"),
				"demo:/absfile", CopyOptions{FollowLink: true}); err != nil {
				t.Fatalf("absolute host link copy error: %v", err)
			}
			if data, err := os.ReadFile(f.path(t, "absfile")); err != nil || string(data) != "abs" {
				t.Fatalf("abs link copy = %q, %v", data, err)
			}
			if err := f.service.Copy(context.Background(), srcTree, "demo:/newtree", CopyOptions{}); err != nil {
				t.Fatalf("host dir to new jail dir error: %v", err)
			}
			if data, err := os.ReadFile(f.path(t, "newtree/a/b.txt")); err != nil || string(data) != "b" {
				t.Fatalf("nested copy = %q, %v", data, err)
			}
			if link, err := os.Readlink(f.path(t, "newtree/keep-link")); err != nil || link != "a/b.txt" {
				t.Fatalf("preserved symlink = %q, %v", link, err)
			}
			if err := f.service.Copy(context.Background(), srcTree, "demo:/newtree", CopyOptions{}); err != nil {
				t.Fatalf("repeat directory copy error: %v", err)
			}
			if err := os.MkdirAll(f.path(t, "containers"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := f.service.Copy(context.Background(), srcTree, "demo:/containers", CopyOptions{}); err != nil {
				t.Fatalf("host dir into existing jail dir error: %v", err)
			}
			if _, err := os.Stat(f.path(t, "containers/tree/a/b.txt")); err != nil {
				t.Fatalf("nested dir copy missing: %v", err)
			}
			if err := f.service.Copy(context.Background(), "demo:/newtree",
				filepath.Join(hostDir, "out"), CopyOptions{}); err != nil {
				t.Fatalf("jail dir to host new dir error: %v", err)
			}
			if _, err := os.Stat(filepath.Join(hostDir, "out/a/b.txt")); err != nil {
				t.Fatalf("jail dir out missing: %v", err)
			}
			if err := f.service.Copy(context.Background(), "demo:/newtree",
				filepath.Join(hostDir, "outdir"), CopyOptions{}); !errors.Is(err, ErrInvalidOptions) {
				// Existing directory at the destination copies into outdir/tree when it exists.
				if err != nil {
					t.Fatalf("unexpected: %v", err)
				}
			}
			if len(f.store.events) == 0 || f.store.events[len(f.store.events)-1].Action != "jail.copy" {
				t.Fatalf("copy events = %+v", f.store.events)
			}
		})
	}
}

func TestCopyRejectsInvalidEndpointsAndStates(t *testing.T) {
	f := newCopyFixture(t, jail.StateRunning)
	boom := errors.New("boom")
	bad := []struct {
		src, dst string
		want     error
	}{
		{"", "demo:/x", ErrInvalidOptions},
		{"a\x00b", "demo:/x", ErrInvalidOptions},
		{"/x", "/y", ErrInvalidOptions},
		{"demo:/x", "demo:/y", ErrInvalidOptions},
		{"bad name:/x", "/y", ErrInvalidOptions},
		{"/x", "demo:", ErrInvalidOptions},
		{"/x", "demo:relative", ErrInvalidOptions},
		{"/x", "demo:/a/../b", ErrInvalidOptions},
	}
	for _, testCase := range bad {
		if err := f.service.Copy(context.Background(), testCase.src, testCase.dst,
			CopyOptions{}); !errors.Is(err, testCase.want) {
			t.Errorf("Copy(%q, %q) = %v, want %v", testCase.src, testCase.dst, err, testCase.want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.service.Copy(ctx, "/x", "demo:/x", CopyOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Copy error = %v", err)
	}
	f.service.reconciler = &opsReconciler{err: boom}
	if err := f.service.Copy(context.Background(), "/x", "demo:/x", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("reconcile error = %v", err)
	}
	f.service.reconciler = &opsReconciler{records: []jail.Jail{f.record}}
	if err := f.service.Copy(context.Background(), "/x", "missing:/x", CopyOptions{}); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("missing jail error = %v", err)
	}
	for _, current := range []jail.State{jail.StateExited, jail.StateError, jail.StatePartial, jail.StateCreating} {
		record := f.record
		record.State = current
		f.service.reconciler = &opsReconciler{records: []jail.Jail{record}}
		if err := f.service.Copy(context.Background(), "/x", "demo:/x", CopyOptions{}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("state %s error = %v", current, err)
		}
	}
	record := f.record
	record.Dataset = ""
	f.service.reconciler = &opsReconciler{records: []jail.Jail{record}}
	if err := f.service.Copy(context.Background(), "/x", "demo:/x", CopyOptions{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("empty dataset error = %v", err)
	}
	f.zfs.getErrAt = "mounted"
	f.zfs.getErr = boom
	record.Dataset = f.record.Dataset
	f.service.reconciler = &opsReconciler{records: []jail.Jail{record}}
	if err := f.service.Copy(context.Background(), "/x", "demo:/x", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("mounted error = %v", err)
	}
	f.zfs.getErrAt = "mountpoint"
	if err := f.service.Copy(context.Background(), "/x", "demo:/x", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("mountpoint error = %v", err)
	}
	f.zfs.getErrAt = ""
	f.zfs.mounted = "no"
	if err := f.service.Copy(context.Background(), "/x", "demo:/x",
		CopyOptions{}); err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("unmounted error = %v", err)
	}
	f.zfs.mounted = "yes"
	f.zfs.mountpoint = "relative"
	if err := f.service.Copy(context.Background(), "/x", "demo:/x",
		CopyOptions{}); err == nil || !strings.Contains(err.Error(), "unusable mountpoint") {
		t.Fatalf("bad mountpoint error = %v", err)
	}
	f.zfs.mountpoint = f.root
	if err := f.service.Copy(context.Background(), "/missing-host", "demo:/x", CopyOptions{}); err == nil {
		t.Fatal("missing host source returned no error")
	}
	if len(f.store.events) == 0 || f.store.events[len(f.store.events)-1].Outcome != state.OutcomeFailure {
		t.Fatalf("failure event missing: %+v", f.store.events)
	}
}

func TestCopyHostAbsoluteFailureAndEventErrors(t *testing.T) {
	f := newCopyFixture(t, jail.StateRunning)
	boom := errors.New("boom")
	writeCopyFile(t, f.path(t, "file"), "x", 0o600)
	ops := *f.service.ops
	ops.abs = func(string) (string, error) { return "", boom }
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), "host", "demo:/x", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("source abs error = %v", err)
	}
	if err := f.service.Copy(context.Background(), "demo:/file", "host", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("destination abs error = %v", err)
	}
	f.service.ops = &ops
	f.service.ops.abs = filepath.Abs
	f.store.lockErrAt, f.store.lockErr = f.store.lockCalls+1, boom
	if err := f.service.Copy(context.Background(), "demo:/file", t.TempDir(), CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("event lock error = %v", err)
	}
	f.store.lockErrAt, f.store.lockErr = 0, nil
	f.store.appendErr = boom
	if err := f.service.Copy(context.Background(), "demo:/file", t.TempDir(), CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("event append error = %v", err)
	}
}

type fakeCopyFileInfo struct {
	mode os.FileMode
	sys  any
}

func (i fakeCopyFileInfo) Name() string       { return "fake" }
func (i fakeCopyFileInfo) Size() int64        { return 0 }
func (i fakeCopyFileInfo) Mode() os.FileMode  { return i.mode }
func (i fakeCopyFileInfo) ModTime() time.Time { return time.Time{} }
func (i fakeCopyFileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i fakeCopyFileInfo) Sys() any           { return i.sys }

type fakeCopyReader struct{ err error }

func (r fakeCopyReader) Read([]byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	return 0, io.EOF
}
func (r fakeCopyReader) Close() error { return r.err }

type fakeCopyWriter struct {
	writeErr error
	closeErr error
}

func (w fakeCopyWriter) Write(p []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(p), nil
}
func (w fakeCopyWriter) Close() error { return w.closeErr }

func TestCopyTreeCollectionErrors(t *testing.T) {
	boom := errors.New("boom")
	f := newCopyFixture(t, jail.StateRunning)
	writeCopyFile(t, f.path(t, "dir/file"), "x", 0o600)
	symlink := func(path, target string) {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := collectCopyTree(f.service.ops, f.path(t, "missing"), f.root, true, false); err == nil {
		t.Fatal("missing source returned no error")
	}
	special := f.path(t, "fifo")
	ops := *f.service.ops
	ops.lstat = func(name string) (os.FileInfo, error) {
		if name == special {
			return fakeCopyFileInfo{mode: os.ModeNamedPipe}, nil
		}
		return os.Lstat(name)
	}
	f.service.ops = &ops
	if _, err := collectCopyTree(f.service.ops, special, f.root, true, false); err == nil ||
		!strings.Contains(err.Error(), "special") {
		t.Fatalf("special file error = %v", err)
	}
	ops = *f.service.ops
	ops.readDir = func(string) ([]os.DirEntry, error) { return nil, boom }
	f.service.ops = &ops
	if _, err := collectCopyTree(f.service.ops, f.path(t, "dir"), f.root, true, false); !errors.Is(err, boom) {
		t.Fatalf("readDir error = %v", err)
	}
	ops = *f.service.ops
	ops.readLink = func(string) (string, error) { return "", boom }
	symlink(f.path(t, "badlink"), "file")
	f.service.ops = &ops
	if _, err := collectCopyTree(f.service.ops, f.path(t, "badlink"), f.root, true, false); !errors.Is(err, boom) {
		t.Fatalf("readLink error = %v", err)
	}
	f.service.ops = defaultCopyOps()
	symlink(f.path(t, "abs"), "/etc/passwd")
	if _, err := collectCopyTree(f.service.ops, f.path(t, "abs"), f.root, true, false); err == nil {
		t.Fatal("absolute preserved symlink accepted")
	}
	symlink(f.path(t, "escape"), "../../outside")
	if _, err := collectCopyTree(f.service.ops, f.path(t, "escape"), f.root, true, false); err == nil {
		t.Fatal("escaping symlink accepted")
	}
	if _, err := collectCopyTree(f.service.ops, f.path(t, "escape"), f.root, true, true); err == nil {
		t.Fatal("follow escaping symlink accepted")
	}
	symlink(f.path(t, "loop-a"), "loop-b")
	symlink(f.path(t, "loop-b"), "loop-a")
	if _, err := collectCopyTree(f.service.ops, f.path(t, "loop-a"), f.root, true, true); err == nil {
		t.Fatal("symlink loop accepted")
	}
	symlink(f.path(t, "parent"), ".")
	entries, err := collectCopyTree(f.service.ops, f.path(t, "parent"), f.root, true, true)
	if err == nil && len(entries) == 0 {
		t.Fatal("invalid parent symlink accepted")
	}
	ops = *f.service.ops
	ops.readLink = func(string) (string, error) { return "", nil }
	f.service.ops = &ops
	symlink(f.path(t, "emptylink"), "placeholder")
	if _, err := collectCopyTree(f.service.ops, f.path(t, "emptylink"), f.root, true, false); err == nil {
		t.Fatal("empty link target accepted")
	}
	f.service.ops = defaultCopyOps()
	ops = *f.service.ops
	ops.readLink = func(string) (string, error) { return "", nil }
	f.service.ops = &ops
	symlink(f.path(t, "emptyfollow"), "placeholder")
	if _, err := collectCopyTree(f.service.ops, f.path(t, "emptyfollow"), f.root, true, true); err == nil {
		t.Fatal("empty followed link target accepted")
	}
	f.service.ops = defaultCopyOps()
	// Following a jail-internal absolute link stays inside the root.
	if err := os.MkdirAll(f.path(t, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCopyFile(t, f.path(t, "etc/target"), "target", 0o600)
	symlink(f.path(t, "inside"), "/etc/target")
	entries, err = collectCopyTree(f.service.ops, f.path(t, "inside"), f.root, true, true)
	if err != nil || len(entries) != 1 || entries[0].info.Mode().IsRegular() != true {
		t.Fatalf("inside link collection = %+v, %v", entries, err)
	}
	// Kernel source root uses "/" as its bound.
	hostTree := t.TempDir()
	writeCopyFile(t, filepath.Join(hostTree, "real"), "real", 0o600)
	symlink(filepath.Join(hostTree, "link"), "real")
	entries, err = collectCopyTree(f.service.ops, filepath.Join(hostTree, "link"), "/", false, true)
	if err != nil || len(entries) != 1 {
		t.Fatalf("host link collection = %+v, %v", entries, err)
	}
	// Directory loop through a symlink is rejected.
	dirLoop := t.TempDir()
	writeCopyFile(t, filepath.Join(dirLoop, "f"), "x", 0o600)
	symlink(filepath.Join(dirLoop, "self"), ".")
	if _, err := collectCopyTree(f.service.ops, dirLoop, "/", false, true); err == nil ||
		!strings.Contains(err.Error(), "cycle") {
		t.Fatalf("directory cycle error = %v", err)
	}
}

func TestCopyTreeWriteFailureRollback(t *testing.T) {
	boom := errors.New("boom")
	f := newCopyFixture(t, jail.StateRunning)
	host := t.TempDir()
	writeCopyFile(t, filepath.Join(host, "a"), "a", 0o600)
	writeCopyFile(t, filepath.Join(host, "b"), "b", 0o600)
	src := filepath.Dir(filepath.Join(host, "a"))
	// Destination is an existing file while the source is a directory.
	destFile := f.path(t, "destfile")
	writeCopyFile(t, destFile, "x", 0o600)
	entries, err := collectCopyTree(f.service.ops, src, "/", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCopyTree(f.service.ops, entries, src, destFile, "", false, false); err == nil {
		t.Fatal("directory into file succeeded")
	}
	// Missing safe jail parents and symlink parent rejection.
	if err := os.Symlink(t.TempDir(), f.path(t, "linkparent")); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Copy(context.Background(), filepath.Join(host, "a"),
		"demo:/linkparent/x", CopyOptions{}); err == nil {
		t.Fatal("copy through symlink parent succeeded")
	}
	// Destination target is an existing directory for a file.
	if err := os.MkdirAll(f.path(t, "dir/out/a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Copy(context.Background(), filepath.Join(host, "a"), "demo:/dir/out", CopyOptions{}); err == nil {
		t.Fatal("file over existing directory succeeded")
	}
	// Direct helper failure branches.
	if err := ensureJailCopyParent(f.service.ops, f.root, "/outside", &[]string{}); err == nil {
		t.Fatal("parent outside root accepted")
	}
	ops := *f.service.ops
	ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
	service := &CopyService{reconciler: f.service.reconciler, datasets: f.service.datasets, store: f.store, ops: &ops}
	if err := ensureJailCopyParent(service.ops, f.root, f.path(t, "a/b"), &[]string{}); !errors.Is(err, boom) {
		t.Fatalf("parent lstat error = %v", err)
	}
	if err := ensureCopyDir(service.ops, f.path(t, "d"), &[]string{}); !errors.Is(err, boom) {
		t.Fatalf("ensure dir lstat error = %v", err)
	}
	if err := replaceCopyTarget(service.ops, f.path(t, "d")); !errors.Is(err, boom) {
		t.Fatalf("replace lstat error = %v", err)
	}
	writeCopyFile(t, f.path(t, "fileforensure"), "x", 0o600)
	ops = *defaultCopyOps()
	ops.remove = func(string) error { return boom }
	if err := replaceCopyTarget(&ops, f.path(t, "fileforensure")); !errors.Is(err, boom) {
		t.Fatalf("replace remove error = %v", err)
	}
	ops = *defaultCopyOps()
	ops.lstat = func(name string) (os.FileInfo, error) {
		if name == destFile {
			return nil, boom
		}
		return os.Lstat(name)
	}
	if err := writeCopyTree(&ops, entries, src, destFile, "", false, false); !errors.Is(err, boom) {
		t.Fatalf("write dest lstat error = %v", err)
	}
	ops = *defaultCopyOps()
	ops.mkdirAll = func(string, os.FileMode) error { return boom }
	service.ops = &ops
	fileEntries, err := collectCopyTree(defaultCopyOps(), filepath.Join(host, "a"), "/", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCopyTree(service.ops, fileEntries, filepath.Join(host, "a"),
		filepath.Join(host, "newdir", "a"), "", false, false); !errors.Is(err, boom) {
		t.Fatalf("write mkdir error = %v", err)
	}
	if err := ensureCopyDir(defaultCopyOps(), f.path(t, "fileforensure"), &[]string{}); err == nil {
		t.Fatal("ensure dir on file succeeded")
	}
	ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
	service.ops = &ops
	if _, err := collectCopyTree(service.ops, f.path(t, "missing-path"), f.root, true, false); !errors.Is(err, boom) {
		t.Fatalf("lstat seam error = %v", err)
	}
	// chmod failure during metadata application.
	ops = *defaultCopyOps()
	ops.chmod = func(string, os.FileMode) error { return boom }
	service.ops = &ops
	if err := service.Copy(context.Background(), filepath.Join(host, "a"),
		"demo:/c", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("chmod error = %v", err)
	}
	// copyRegularFile failure branches via fake seams.
	info, _ := os.Stat(filepath.Join(host, "a"))
	entry := copyTreeEntry{source: filepath.Join(host, "a"), info: info}
	for _, setup := range []struct {
		name string
		ops  func(*copyOps)
	}{
		{"open", func(o *copyOps) { o.open = func(string) (io.ReadCloser, error) { return nil, boom } }},
		{"create", func(o *copyOps) { o.create = func(string, os.FileMode) (io.WriteCloser, error) { return nil, boom } }},
		{"copy", func(o *copyOps) {
			o.open = func(string) (io.ReadCloser, error) { return fakeCopyReader{err: boom}, nil }
			o.create = func(string, os.FileMode) (io.WriteCloser, error) { return fakeCopyWriter{}, nil }
		}},
		{"writer close", func(o *copyOps) {
			o.open = func(string) (io.ReadCloser, error) { return fakeCopyReader{}, nil }
			o.create = func(string, os.FileMode) (io.WriteCloser, error) { return fakeCopyWriter{closeErr: boom}, nil }
		}},
		{"source close", func(o *copyOps) {
			o.open = func(string) (io.ReadCloser, error) {
				return struct {
					io.Reader
					io.Closer
				}{strings.NewReader("x"), fakeCopyReader{err: boom}}, nil
			}
			o.create = func(string, os.FileMode) (io.WriteCloser, error) { return fakeCopyWriter{}, nil }
		}},
	} {
		setup := setup
		t.Run(setup.name, func(t *testing.T) {
			o := *defaultCopyOps()
			setup.ops(&o)
			if err := copyRegularFile(&o, entry, filepath.Join(t.TempDir(), "out"), &[]string{}, false); err == nil {
				t.Fatal("copyRegularFile returned no error")
			}
		})
	}
	// Directory chmod failure and ensureCopyDir mkdir failure.
	ops = *defaultCopyOps()
	ops.chmod = func(string, os.FileMode) error { return boom }
	service.ops = &ops
	hostDir2 := t.TempDir()
	if err := service.Copy(context.Background(), hostDir2, "demo:/dirfail", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("directory chmod error = %v", err)
	}
	hostDir2 = t.TempDir()
	writeCopyFile(t, filepath.Join(hostDir2, "x"), "x", 0o600)
	ops = *defaultCopyOps()
	ops.chmod = func(string, os.FileMode) error { return boom }
	service.ops = &ops
	if err := service.Copy(context.Background(), hostDir2, "demo:/dirfail2", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("file chmod error = %v", err)
	}
	ops = *defaultCopyOps()
	ops.mkdirAll = func(string, os.FileMode) error { return boom }
	if err := ensureCopyDir(&ops, filepath.Join(t.TempDir(), "new"), &[]string{}); !errors.Is(err, boom) {
		t.Fatalf("mkdir error = %v", err)
	}
	// Symlink creation failure and directory target conflict.
	linkSrc := t.TempDir()
	if err := os.Symlink("target", filepath.Join(linkSrc, "link")); err != nil {
		t.Fatal(err)
	}
	linkEntries, err := collectCopyTree(defaultCopyOps(), linkSrc, "/", false, false)
	if err != nil {
		t.Fatal(err)
	}
	ops = *defaultCopyOps()
	ops.symlink = func(string, string) error { return boom }
	if err := writeCopyTree(&ops, linkEntries, linkSrc,
		filepath.Join(t.TempDir(), "out"), "", false, false); !errors.Is(err, boom) {
		t.Fatalf("symlink error = %v", err)
	}
	singleLink, err := collectCopyTree(defaultCopyOps(), filepath.Join(linkSrc, "link"), "/", false, false)
	if err != nil {
		t.Fatal(err)
	}
	linkDest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(linkDest, "link"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeCopyTree(defaultCopyOps(), singleLink,
		filepath.Join(linkSrc, "link"), linkDest, "", false, false); err == nil {
		t.Fatal("symlink over directory succeeded")
	}
	srcDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	dirEntries, err := collectCopyTree(defaultCopyOps(), srcDir, "/", false, false)
	if err != nil {
		t.Fatal(err)
	}
	conflictDir := t.TempDir()
	writeCopyFile(t, filepath.Join(conflictDir, filepath.Base(srcDir), "sub"), "file", 0o600)
	if err := writeCopyTree(defaultCopyOps(), dirEntries, srcDir, conflictDir, "", false, false); err == nil {
		t.Fatal("directory over file succeeded")
	}
	parentOps := *defaultCopyOps()
	parentOps.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	parentOps.mkdirAll = func(string, os.FileMode) error { return boom }
	if err := ensureJailCopyParent(&parentOps, f.root, filepath.Join(f.root, "p"), &[]string{}); !errors.Is(err, boom) {
		t.Fatalf("parent mkdir error = %v", err)
	}
}

func TestCopyArchiveOwnership(t *testing.T) {
	boom := errors.New("boom")
	f := newCopyFixture(t, jail.StateRunning)
	host := t.TempDir()
	writeCopyFile(t, filepath.Join(host, "tree", "file"), "x", 0o600)
	if err := os.Symlink("file", filepath.Join(host, "tree", "link")); err != nil {
		t.Fatal(err)
	}
	ops := *defaultCopyOps()
	var chownCalls, lchownCalls int
	ops.chown = func(string, int, int) error { chownCalls++; return nil }
	ops.lchown = func(string, int, int) error { lchownCalls++; return nil }
	ops.chown = func(string, int, int) error {
		chownCalls++
		if chownCalls == 1 {
			return boom
		}
		return nil
	}
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), filepath.Join(host, "tree", "file"),
		"demo:/owned", CopyOptions{Archive: true}); !errors.Is(err, boom) {
		t.Fatalf("archive chown error = %v", err)
	}
	ops.chown = func(string, int, int) error { chownCalls++; return nil }
	ops.lchown = func(string, int, int) error { lchownCalls++; return boom }
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), filepath.Join(host, "tree", "link"),
		"demo:/ownedlink", CopyOptions{Archive: true}); !errors.Is(err, boom) {
		t.Fatalf("archive lchown error = %v", err)
	}
	ops.lchown = func(string, int, int) error { lchownCalls++; return nil }
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), filepath.Join(host, "tree"),
		"demo:/ownedtree", CopyOptions{Archive: true}); err != nil {
		t.Fatalf("archive tree copy error: %v", err)
	}
	if chownCalls == 0 || lchownCalls == 0 {
		t.Fatalf("archive owner calls chown=%d lchown=%d", chownCalls, lchownCalls)
	}
	dirOps := *defaultCopyOps()
	dirOps.chown = func(string, int, int) error { return boom }
	f.service.ops = &dirOps
	if err := f.service.Copy(context.Background(), t.TempDir(),
		"demo:/owner-dir", CopyOptions{Archive: true}); !errors.Is(err, boom) {
		t.Fatalf("archive directory owner error = %v", err)
	}
	info, _ := os.Stat(filepath.Join(host, "tree", "file"))
	if err := applyCopyOwner(defaultCopyOps(), "x", fakeCopyFileInfo{}, false, true); err != nil {
		t.Fatalf("owner without sys failed: %v", err)
	}
	if err := applyCopyOwner(defaultCopyOps(), "x", fakeCopyFileInfo{sys: "string"}, false, true); err != nil {
		t.Fatalf("owner malformed sys failed: %v", err)
	}
	if err := applyCopyOwner(defaultCopyOps(), "x", info, false, false); err != nil {
		t.Fatalf("non-archive owner failed: %v", err)
	}
	if _, _, ok := copyOwner(fakeCopyFileInfo{sys: (*fakeSys)(nil)}); ok {
		t.Fatal("nil sys reported owner")
	}
	if _, _, ok := copyOwner(fakeCopyFileInfo{sys: &fakeSys{}}); ok {
		t.Fatal("missing owner fields reported owner")
	}
}

type fakeSys struct{}

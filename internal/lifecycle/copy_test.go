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

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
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
		Dataset: "zroot/azkaban/jails/a1b2c3d4e5",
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

func TestCopyHostAndJailFiles(t *testing.T) {
	for _, current := range []jail.State{jail.StateRunning, jail.StatePaused, jail.StateStopped} {
		t.Run(string(current), func(t *testing.T) {
			f := newCopyFixture(t, current)
			hostDir := t.TempDir()
			hostFile := filepath.Join(hostDir, "app.conf")
			writeCopyFile(t, hostFile, "hello", 0o640)
			if err := f.service.Copy(context.Background(), hostFile, "demo:/etc/app.conf", CopyOptions{Quiet: true}); err != nil {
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
			if err := os.MkdirAll(f.path(t, "existing"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := f.service.Copy(context.Background(), hostFile, "demo:/existing", CopyOptions{}); err != nil {
				t.Fatalf("host file into existing jail dir error: %v", err)
			}
			if _, err := os.Stat(f.path(t, "existing/app.conf")); err != nil {
				t.Fatalf("host file missing in existing dir: %v", err)
			}
			if err := f.service.Copy(context.Background(), "demo:/etc/app.conf", filepath.Join(hostDir, "copy.conf"), CopyOptions{}); err != nil {
				t.Fatalf("jail file to new host file error: %v", err)
			}
			writeCopyFile(t, filepath.Join(hostDir, "app.conf"), "old", 0o600)
			if err := f.service.Copy(context.Background(), "demo:/etc/app.conf", hostDir, CopyOptions{}); err != nil {
				t.Fatalf("replace host file error: %v", err)
			}
			if len(f.store.events) == 0 || f.store.events[len(f.store.events)-1].Action != "jail.copy" ||
				f.store.events[len(f.store.events)-1].Outcome != state.OutcomeSuccess {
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
		{"/x", "-", ErrInvalidOptions},
		{"-", "demo:/x", ErrInvalidOptions},
	}
	for _, testCase := range bad {
		if err := f.service.Copy(context.Background(), testCase.src, testCase.dst, CopyOptions{}); !errors.Is(err, testCase.want) {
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
	if err := f.service.Copy(context.Background(), "/x", "demo:/x", CopyOptions{}); err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("unmounted error = %v", err)
	}
	f.zfs.mounted = "yes"
	f.zfs.mountpoint = "relative"
	if err := f.service.Copy(context.Background(), "/x", "demo:/x", CopyOptions{}); err == nil || !strings.Contains(err.Error(), "unusable mountpoint") {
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
	f.service.ops = defaultCopyOps()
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

func TestCopyFileCollectionAndWriteErrors(t *testing.T) {
	boom := errors.New("boom")
	f := newCopyFixture(t, jail.StateRunning)
	writeCopyFile(t, f.path(t, "file"), "x", 0o600)
	writeCopyFile(t, f.path(t, "existing-dir/sub/app.conf"), "x", 0o600)
	if err := os.Symlink("file", f.path(t, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.path(t, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, pathValue := range []string{"missing", "link", "dir"} {
		if _, err := collectCopyTree(f.service.ops, f.path(t, pathValue), f.root, true, false); err == nil {
			t.Errorf("collect %s accepted", pathValue)
		}
	}
	ops := *f.service.ops
	ops.lstat = func(string) (os.FileInfo, error) { return fakeCopyFileInfo{mode: os.ModeNamedPipe}, nil }
	if _, err := collectCopyTree(&ops, f.path(t, "file"), f.root, true, false); err == nil || !strings.Contains(err.Error(), "special") {
		t.Fatalf("special file error = %v", err)
	}
	ops = *f.service.ops
	ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
	if _, err := collectCopyTree(&ops, f.path(t, "file"), f.root, true, false); !errors.Is(err, boom) {
		t.Fatalf("collect lstat error = %v", err)
	}
	// Destination errors.
	entries, err := collectCopyTree(f.service.ops, filepath.Join(f.root, "file"), f.root, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceCopyTarget(defaultCopyOps(), f.path(t, "existing-dir")); err == nil {
		t.Fatal("replace target directory succeeded")
	}
	if err := os.MkdirAll(f.path(t, "existing-dir/sub/file"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeCopyTree(f.service.ops, entries, f.path(t, "file"), f.path(t, "existing-dir/sub"), f.root, true, false); err == nil || !strings.Contains(err.Error(), "target") {
		t.Fatalf("file over existing directory error = %v", err)
	}
	if err := os.Symlink(t.TempDir(), f.path(t, "linkparent")); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Copy(context.Background(), f.path(t, "file"), "demo:/linkparent/x", CopyOptions{}); err == nil {
		t.Fatal("copy through symlink parent succeeded")
	}
	ops = *f.service.ops
	destLstat := filepath.Join(f.root, "out-new")
	ops.lstat = func(name string) (os.FileInfo, error) {
		if name == destLstat {
			return nil, boom
		}
		return os.Lstat(name)
	}
	if err := writeCopyTree(&ops, entries, f.path(t, "file"), destLstat, "", false, false); !errors.Is(err, boom) {
		t.Fatalf("dest lstat error = %v", err)
	}
	ops = *f.service.ops
	ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
	if err := ensureJailCopyParent(&ops, f.root, f.path(t, "a/b"), &[]string{}); !errors.Is(err, boom) {
		t.Fatalf("parent lstat error = %v", err)
	}
	if err := ensureJailCopyParent(f.service.ops, f.root, "/outside", &[]string{}); err == nil {
		t.Fatal("parent outside root accepted")
	}
	if err := ensureJailCopyParent(f.service.ops, f.root, f.root, &[]string{}); err != nil {
		t.Fatalf("root parent error = %v", err)
	}
	parentOps := *f.service.ops
	parentOps.lstat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	parentOps.mkdirAll = func(string, os.FileMode) error { return boom }
	if err := ensureJailCopyParent(&parentOps, f.root, f.path(t, "p"), &[]string{}); !errors.Is(err, boom) {
		t.Fatalf("parent mkdir error = %v", err)
	}
	if err := ensureJailCopyParent(f.service.ops, f.root, f.path(t, "file"), &[]string{}); err == nil {
		t.Fatal("parent file accepted")
	}
	// mkdirAll error for host destination.
	ops = *f.service.ops
	ops.mkdirAll = func(string, os.FileMode) error { return boom }
	if err := writeCopyTree(&ops, entries, f.path(t, "file"), filepath.Join(f.root, "newdir", "x"), "", false, false); !errors.Is(err, boom) {
		t.Fatalf("host mkdir error = %v", err)
	}
	// replace target lstat and remove errors.
	ops = *f.service.ops
	ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
	if err := replaceCopyTarget(&ops, "target"); !errors.Is(err, boom) {
		t.Fatalf("replace lstat error = %v", err)
	}
	ops = *f.service.ops
	ops.remove = func(string) error { return boom }
	if err := replaceCopyTarget(&ops, f.path(t, "file")); !errors.Is(err, boom) {
		t.Fatalf("replace remove error = %v", err)
	}
	// chmod error after writing.
	ops = *f.service.ops
	ops.chmod = func(string, os.FileMode) error { return boom }
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), f.path(t, "file"), "demo:/chmod-fail", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("chmod error = %v", err)
	}
	// copyRegularFile failures.
	info, _ := os.Stat(f.path(t, "file"))
	entry := copyTreeEntry{source: f.path(t, "file"), info: info}
	cases := []struct {
		name string
		set  func(*copyOps)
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
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			o := *defaultCopyOps()
			testCase.set(&o)
			remove := []string{}
			if err := copyRegularFile(&o, entry, filepath.Join(t.TempDir(), "out"), &remove, false); err == nil {
				t.Fatal("copyRegularFile returned no error")
			}
		})
	}
}

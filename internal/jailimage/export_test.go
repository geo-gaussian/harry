package jailimage

import (
	"archive/tar"
	"bytes"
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

type exportFailWriter struct{}

func (exportFailWriter) Write([]byte) (int, error) { return 0, errBoom }

type exportZeroWriter struct{}

func (exportZeroWriter) Write(data []byte) (int, error) {
	if len(data) > 0 {
		allZero := true
		for _, value := range data {
			if value != 0 {
				allZero = false
				break
			}
		}
		if allZero {
			return 0, errBoom
		}
	}
	return len(data), nil
}

type ownerStat struct {
	Uid uint32
	Gid uint32
}

type ownerText struct {
	Uid string
	Gid string
}

type ownerInfo struct {
	os.FileInfo
	sys  any
	mode os.FileMode
	name string
}

func (f ownerInfo) Sys() any          { return f.sys }
func (f ownerInfo) Mode() os.FileMode { return f.mode }
func (f ownerInfo) Name() string      { return f.name }
func (f ownerInfo) Size() int64       { return 0 }
func (f ownerInfo) ModTime() time.Time {
	return time.Time{}
}

func newExportFixture(t *testing.T, configure func(*commitFixture)) *commitFixture {
	t.Helper()
	return newCommitFixture(t, func(f *commitFixture) {
		f.datasets.cloneHook = func(_, target string) {
			f.datasets.mountpoints[target] = f.root
		}
		if configure != nil {
			configure(f)
		}
	})
}

func TestExportWritesFilteredNormalizedTar(t *testing.T) {
	fixture := newExportFixture(t, func(f *commitFixture) {
		f.record.Mounts = []jail.Mount{
			{Destination: "/data", Type: jail.MountTypeVolume, VolumeName: "data", Origin: jail.MountOriginExplicit},
		}
		if err := f.store.SaveJails(context.Background(), state.JailsFile{
			SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
		}); err != nil {
			t.Fatal(err)
		}
		writeFixtureFile(t, f.root, "etc/passwd", "root:x:0:0::/root:/bin/sh\n", 0o640)
		writeFixtureFile(t, f.root, "lib/exec", "binary", 0o755)
		writeFixtureFile(t, f.root, "var/lib/data", "payload", 0o600)
		writeFixtureFile(t, f.root, "data/ignored", "volume", 0o600)
		writeFixtureFile(t, f.root, "dev/null", "virtual", 0o600)
		writeFixtureFile(t, f.root, "proc/cpuinfo", "virtual", 0o600)
		if err := os.MkdirAll(filepath.Join(f.root, "var", "lib"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(f.root, "var", "lib"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(f.root, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../lib/exec", filepath.Join(f.root, "bin", "sh")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/usr/bin/uname", filepath.Join(f.root, "bin", "uname")); err != nil {
			t.Fatal(err)
		}
	})
	out := &bytes.Buffer{}
	if err := fixture.ops.Export(context.Background(), "demo", out); err != nil {
		t.Fatalf("Export error: %v", err)
	}
	reader := tar.NewReader(bytes.NewReader(out.Bytes()))
	names := make([]string, 0)
	headers := make(map[string]*tar.Header)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("reading exported tar: %v", err)
		}
		names = append(names, header.Name)
		headers[header.Name] = header
		if header.Typeflag == tar.TypeReg {
			if _, err := io.Copy(io.Discard, reader); err != nil {
				t.Fatalf("reading exported body %s: %v", header.Name, err)
			}
		}
	}
	want := []string{
		"bin", "bin/sh", "bin/uname", "data", "dev", "etc", "etc/passwd",
		"lib", "lib/exec", "proc", "var", "var/lib", "var/lib/data",
	}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("exported names = %v, want %v", names, want)
	}
	for _, excluded := range []string{"data/ignored", "dev/null", "proc/cpuinfo"} {
		if _, ok := headers[excluded]; ok {
			t.Errorf("exported excluded path %s", excluded)
		}
	}
	if headers["etc/passwd"].Mode != 0o640 || headers["var/lib"].Mode != 0o750 ||
		headers["bin/sh"].Typeflag != tar.TypeSymlink || headers["bin/sh"].Linkname != "../lib/exec" ||
		headers["bin/uname"].Typeflag != tar.TypeSymlink || headers["bin/uname"].Linkname != "../usr/bin/uname" {
		t.Fatalf("exported headers = %+v", headers)
	}
	expectedOwner := func(relative string) (int, int) {
		info, err := os.Lstat(filepath.Join(fixture.root, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatal(err)
		}
		return exportOwner(info)
	}
	uid, gid := expectedOwner("etc/passwd")
	if headers["etc/passwd"].Uid != uid || headers["etc/passwd"].Gid != gid {
		t.Errorf("owner = %d:%d, want %d:%d", headers["etc/passwd"].Uid, headers["etc/passwd"].Gid, uid, gid)
	}
	// A second export to an existing output remains independent and repeatable.
	second := &bytes.Buffer{}
	if err := fixture.ops.Export(context.Background(), fixture.record.ID, second); err != nil {
		t.Fatalf("second Export error: %v", err)
	}
	if len(fixture.store.events) != 2 || fixture.store.events[0].Action != "image.export" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess || fixture.store.events[0].Subject != fixture.record.ID {
		t.Errorf("export events = %+v", fixture.store.events)
	}
	if len(fixture.datasets.datasets) != 1 || len(fixture.datasets.snapshots) != 1 {
		t.Errorf("export cleanup left state: datasets=%+v snapshots=%+v",
			fixture.datasets.datasets, fixture.datasets.snapshots)
	}
}

func TestExportValidationsAndResourceErrors(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	fixture := newExportFixture(t, nil)
	if err := fixture.ops.Export(cancelled, "demo", io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v", err)
	}
	if err := fixture.ops.Export(context.Background(), "demo", nil); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("nil writer error = %v", err)
	}
	if err := fixture.ops.Export(context.Background(), " ", io.Discard); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("blank jail error = %v", err)
	}
	if err := fixture.ops.Export(context.Background(), "missing", io.Discard); !errors.Is(err, ErrJailNotFound) {
		t.Errorf("missing jail error = %v", err)
	}
	cases := []struct {
		name      string
		configure func(*commitFixture)
		writer    io.Writer
		wantErr   error
		contains  string
	}{
		{name: "no dataset", configure: func(f *commitFixture) {
			f.record.Dataset = ""
			if err := f.store.SaveJails(context.Background(), state.JailsFile{
				SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
			}); err != nil {
				t.Fatal(err)
			}
		}, wantErr: ErrSourceUnavailable},
		{name: "exists error", configure: func(f *commitFixture) { f.datasets.existsErr = errBoom }, wantErr: errBoom},
		{name: "missing dataset", configure: func(f *commitFixture) {
			delete(f.datasets.datasets, f.record.Dataset)
		}, wantErr: ErrSourceUnavailable},
		{name: "unmounted source", configure: func(f *commitFixture) {
			f.datasets.mounted[f.record.Dataset] = "no"
		}, wantErr: ErrSourceUnavailable},
		{name: "snapshot error", configure: func(f *commitFixture) { f.datasets.snapshotErr = errBoom }, wantErr: errBoom},
		{name: "clone error", configure: func(f *commitFixture) { f.datasets.cloneErr = errBoom }, wantErr: errBoom},
		{name: "clone mounted get error", configure: func(f *commitFixture) {
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if strings.Contains(dataset, "-export-") && key == "mounted" {
					return "", errBoom
				}
				return "", nil
			}
		}, wantErr: errBoom},
		{name: "clone mount error", configure: func(f *commitFixture) {
			f.datasets.cloneHook = func(_, target string) {
				f.datasets.mountpoints[target] = f.root
				f.datasets.mounted[target] = "no"
			}
			f.datasets.mountErr = errBoom
		}, wantErr: errBoom},
		{name: "clone mount verification error", configure: func(f *commitFixture) {
			f.datasets.cloneHook = func(_, target string) {
				f.datasets.mountpoints[target] = f.root
				f.datasets.mounted[target] = "no"
			}
			calls := 0
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if strings.Contains(dataset, "-export-") && key == "mounted" {
					calls++
					if calls == 1 {
						return "no", nil
					}
					return "", errBoom
				}
				return "", nil
			}
		}, wantErr: errBoom},
		{name: "clone stays unmounted", configure: func(f *commitFixture) {
			f.datasets.cloneHook = func(_, target string) {
				f.datasets.mountpoints[target] = f.root
				f.datasets.mounted[target] = "no"
			}
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if strings.Contains(dataset, "-export-") && key == "mounted" {
					return "no", nil
				}
				return "", nil
			}
		}, wantErr: ErrSourceUnavailable},
		{name: "clone mountpoint error", configure: func(f *commitFixture) {
			f.datasets.getHook = func(dataset, key string) (string, error) {
				if strings.Contains(dataset, "-export-") && key == "mountpoint" {
					return "", errBoom
				}
				return "", nil
			}
		}, wantErr: errBoom},
		{name: "clone bad mountpoint", configure: func(f *commitFixture) {
			f.datasets.cloneHook = func(_, target string) { f.datasets.mountpoints[target] = "none" }
		}, wantErr: ErrSourceUnavailable},
		{name: "readDir error", configure: func(f *commitFixture) {
			f.ops.readDir = func(string) ([]os.DirEntry, error) { return nil, errBoom }
		}, wantErr: errBoom},
		{name: "lstat error", configure: func(f *commitFixture) {
			writeFixtureFile(t, f.root, "file", "x", 0o644)
			f.ops.lstat = func(string) (os.FileInfo, error) { return nil, errBoom }
		}, wantErr: errBoom},
		{name: "open error", configure: func(f *commitFixture) {
			writeFixtureFile(t, f.root, "file", "x", 0o644)
			f.ops.open = func(string) (io.ReadCloser, error) { return nil, errBoom }
		}, wantErr: errBoom},
		{name: "copy error", configure: func(f *commitFixture) {
			writeFixtureFile(t, f.root, "file", "x", 0o644)
			f.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failRead: true}, nil }
		}, wantErr: errBoom},
		{name: "file close error", configure: func(f *commitFixture) {
			writeFixtureFile(t, f.root, "file", "x", 0o644)
			f.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failClose: true}, nil }
		}, wantErr: errBoom},
		{name: "header write error", configure: func(f *commitFixture) {
			writeFixtureFile(t, f.root, "file", "x", 0o644)
		}, writer: exportFailWriter{}, contains: "writing export header"},
		{name: "archive close error", configure: func(f *commitFixture) {
			writeFixtureFile(t, f.root, "file", "x", 0o644)
		}, writer: exportZeroWriter{}, contains: "closing export archive"},
		{name: "cleanup errors", configure: func(f *commitFixture) {
			f.datasets.unmountErr = errors.New("unmount failed")
			f.datasets.destroyErr = errors.New("destroy failed")
			f.datasets.destroySnapshotErr = errors.New("snapshot cleanup failed")
		}, contains: "unmount failed"},
		{name: "success event error", configure: func(f *commitFixture) { f.store.appendErr = errBoom }, wantErr: errBoom},
		{name: "failure event error", configure: func(f *commitFixture) {
			f.ops.readDir = func(string) ([]os.DirEntry, error) { return nil, errors.New("read failed") }
			f.store.appendErr = errBoom
		}, wantErr: errBoom},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newExportFixture(t, testCase.configure)
			writer := testCase.writer
			if writer == nil {
				writer = io.Discard
			}
			err := fixture.ops.Export(context.Background(), "demo", writer)
			if err == nil {
				t.Fatal("Export returned no error")
			}
			if testCase.wantErr != nil && !errors.Is(err, testCase.wantErr) {
				t.Errorf("Export error = %v, want %v", err, testCase.wantErr)
			}
			if testCase.contains != "" && !strings.Contains(err.Error(), testCase.contains) {
				t.Errorf("Export error = %v, want %q", err, testCase.contains)
			}
			if testCase.name == "cleanup errors" {
				for _, want := range []string{"destroy failed", "snapshot cleanup failed"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("cleanup error = %v, missing %q", err, want)
					}
				}
			}
			if testCase.name != "success event error" && testCase.name != "failure event error" &&
				(len(fixture.store.events) == 0 ||
					fixture.store.events[len(fixture.store.events)-1].Outcome != state.OutcomeFailure) {
				t.Errorf("failure event missing: %+v", fixture.store.events)
			}
		})
	}
}

func TestExportPreservesHardlinks(t *testing.T) {
	fixture := newExportFixture(t, nil)
	if err := os.WriteFile(filepath.Join(fixture.root, "a.txt"), []byte("hardlink-data"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(fixture.root, "a.txt"), filepath.Join(fixture.root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	if err := fixture.ops.Export(context.Background(), "demo", out); err != nil {
		t.Fatalf("Export hardlinks error: %v", err)
	}
	reader := tar.NewReader(bytes.NewReader(out.Bytes()))
	entries := make(map[string]*tar.Header)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		entries[header.Name] = header
		if header.Typeflag == tar.TypeReg {
			if _, err := io.Copy(io.Discard, reader); err != nil {
				t.Fatal(err)
			}
		}
	}
	if entries["a.txt"].Typeflag != tar.TypeReg ||
		entries["b.txt"].Typeflag != tar.TypeLink || entries["b.txt"].Linkname != "a.txt" {
		t.Fatalf("hardlink headers = %+v / %+v", entries["a.txt"], entries["b.txt"])
	}
	if _, _, _, ok := exportInode(ownerInfo{sys: "not-a-stat"}); ok {
		t.Error("exportInode accepted a non-stat Sys value")
	}
}

func TestExportCollectValidationAndHelpers(t *testing.T) {
	fixture := newExportFixture(t, nil)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	entries, err := fixture.ops.collectExportEntries(ctx, root, nil)
	if err != nil || len(entries) != 1 || entries[0].rel != "file" {
		t.Fatalf("collectExportEntries = %+v, %v", entries, err)
	}
	linkCases := []struct {
		name   string
		target string
		create bool
		want   error
	}{
		{name: "empty", target: "", want: ErrInvalidOptions},
		{name: "control", target: "a\nb", want: ErrInvalidOptions},
		{name: "escape", target: "../outside", want: ErrInvalidOptions},
		{name: "read link error", target: "file", create: true, want: errBoom},
	}
	for _, testCase := range linkCases {
		t.Run(testCase.name, func(t *testing.T) {
			local := newExportFixture(t, nil)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "file"), []byte("data"), 0o644); err != nil {
				t.Fatal(err)
			}
			if testCase.create {
				if err := os.Symlink("file", filepath.Join(dir, "link")); err != nil {
					t.Fatal(err)
				}
				local.ops.readLink = func(string) (string, error) { return "", errBoom }
			} else {
				if err := os.Symlink("file", filepath.Join(dir, "link")); err != nil {
					t.Fatal(err)
				}
				local.ops.readLink = func(string) (string, error) { return testCase.target, nil }
			}
			if _, err := local.ops.collectExportEntries(ctx, dir, nil); !errors.Is(err, testCase.want) {
				t.Errorf("collectExportEntries error = %v, want %v", err, testCase.want)
			}
		})
	}
	for _, testCase := range []struct {
		link   string
		target string
		want   string
		valid  bool
	}{
		{link: "bin/uname", target: "/usr/bin/uname", want: "../usr/bin/uname", valid: true},
		{link: "bin/sh", target: "../lib/exec", want: "../lib/exec", valid: true},
		{link: "a/b/link", target: "../../x", want: "../../x", valid: true},
		{link: "bin/link", target: ".", want: ".", valid: true},
		{link: "link", target: "/", want: ".", valid: true},
		{link: "link", target: "", valid: false},
		{link: "link", target: "a\nb", valid: false},
		{link: "link", target: "../outside", valid: false},
		{link: "bin/link", target: "../../outside", valid: false},
	} {
		got, err := normalizeExportLink(testCase.link, testCase.target)
		if (err == nil) != testCase.valid {
			t.Errorf("normalizeExportLink(%q, %q) error = %v", testCase.link, testCase.target, err)
			continue
		}
		if testCase.valid && got != testCase.want {
			t.Errorf("normalizeExportLink(%q, %q) = %q, want %q", testCase.link, testCase.target, got, testCase.want)
		}
	}
	absolute := newExportFixture(t, nil)
	absoluteDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(absoluteDir, "file"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(absoluteDir, "link")); err != nil {
		t.Fatal(err)
	}
	absolute.ops.readLink = func(string) (string, error) { return "/etc/passwd", nil }
	collected, err := absolute.ops.collectExportEntries(ctx, absoluteDir, nil)
	if err != nil || len(collected) != 2 || collected[1].linkTarget != "etc/passwd" {
		t.Errorf("absolute symlink collected = %+v, %v", collected, err)
	}
	special := newExportFixture(t, nil)
	special.ops.lstat = func(string) (os.FileInfo, error) {
		return fakeInfo{mode: os.ModeNamedPipe | 0o600}, nil
	}
	if _, err := special.ops.collectExportEntries(ctx, root, nil); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("special path error = %v", err)
	}

	// A nested walk error propagates through its parent directory.
	nestedRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(nestedRoot, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedRoot, "sub", "bad"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	nested := newExportFixture(t, nil)
	nested.ops.lstat = func(name string) (os.FileInfo, error) {
		if strings.HasSuffix(name, "bad") {
			return nil, errBoom
		}
		return os.Lstat(name)
	}
	if _, err := nested.ops.collectExportEntries(ctx, nestedRoot, nil); !errors.Is(err, errBoom) {
		t.Errorf("nested collect error = %v", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := fixture.ops.collectExportEntries(cancelled, root, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("collect cancelled error = %v", err)
	}
	if err := fixture.ops.writeExportArchive(cancelled, entries, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("write cancelled error = %v", err)
	}
	mid, stop := context.WithCancel(ctx)
	calls := 0
	fixture.ops.readDir = func(name string) ([]os.DirEntry, error) {
		calls++
		if calls == 1 {
			stop()
		}
		return os.ReadDir(name)
	}
	if _, err := fixture.ops.collectExportEntries(mid, root, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("collect mid-walk cancelled error = %v", err)
	}

	for _, testCase := range []struct {
		name string
		info os.FileInfo
		uid  int
		gid  int
	}{
		{name: "nil sys", info: ownerInfo{}, uid: 0, gid: 0},
		{name: "nil pointer", info: ownerInfo{sys: (*ownerStat)(nil)}, uid: 0, gid: 0},
		{name: "non struct", info: ownerInfo{sys: 42}, uid: 0, gid: 0},
		{name: "missing fields", info: ownerInfo{sys: struct{ Name string }{"x"}}, uid: 0, gid: 0},
		{name: "non uint", info: ownerInfo{sys: ownerText{"u", "g"}}, uid: 0, gid: 0},
		{name: "value struct", info: ownerInfo{sys: ownerStat{7, 8}}, uid: 7, gid: 8},
		{name: "pointer struct", info: ownerInfo{sys: &ownerStat{9, 10}}, uid: 9, gid: 10},
	} {
		t.Run("owner "+testCase.name, func(t *testing.T) {
			uid, gid := exportOwner(testCase.info)
			if uid != testCase.uid || gid != testCase.gid {
				t.Errorf("exportOwner = %d:%d, want %d:%d", uid, gid, testCase.uid, testCase.gid)
			}
		})
	}
}

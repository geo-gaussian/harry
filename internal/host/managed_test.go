package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeAtomicTemp struct {
	name    string
	chmodEr error
	writeEr error
	syncEr  error
	closeEr error
	closed  bool
}

func (f *fakeAtomicTemp) Name() string              { return f.name }
func (f *fakeAtomicTemp) Chmod(os.FileMode) error   { return f.chmodEr }
func (f *fakeAtomicTemp) Write([]byte) (int, error) { return 0, f.writeEr }
func (f *fakeAtomicTemp) Sync() error               { return f.syncEr }
func (f *fakeAtomicTemp) Close() error {
	f.closed = true
	return f.closeEr
}

type fakeFileWriter struct {
	readFn       func(string) ([]byte, bool, error)
	writeFn      func(string, []byte, os.FileMode) error
	writeCalls   []string
	copyFn       func(string, string) error
	copyCalls    int
	restoreFn    func(string, string, bool) error
	restoreCalls int
}

func (f *fakeFileWriter) Read(path string) ([]byte, bool, error) {
	if f.readFn != nil {
		return f.readFn(path)
	}
	return nil, false, nil
}

func (f *fakeFileWriter) WriteAtomic(path string, data []byte, mode os.FileMode) error {
	f.writeCalls = append(f.writeCalls, path)
	if f.writeFn != nil {
		return f.writeFn(path, data, mode)
	}
	return nil
}

func (f *fakeFileWriter) CopyBackup(source, backup string) error {
	f.copyCalls++
	if f.copyFn != nil {
		return f.copyFn(source, backup)
	}
	return nil
}

func (f *fakeFileWriter) RestoreOrRemove(path, backup string, existed bool) error {
	f.restoreCalls++
	if f.restoreFn != nil {
		return f.restoreFn(path, backup, existed)
	}
	return nil
}

type fakePFConfManager struct {
	validateErr error
	reloadErr   error
	validated   []string
	reloaded    []string
}

func (f *fakePFConfManager) Plan(string) (ManagedBlock, string, error) {
	return ManagedBlock{}, ActionUnchanged, nil
}

func (f *fakePFConfManager) Validate(_ context.Context, path string) error {
	f.validated = append(f.validated, path)
	return f.validateErr
}

func (f *fakePFConfManager) Reload(_ context.Context, path string) error {
	f.reloaded = append(f.reloaded, path)
	return f.reloadErr
}

type fakeDevfsManager struct {
	reloadErr error
	calls     int
}

func (f *fakeDevfsManager) Plan(string) (ManagedBlock, int, error) {
	return ManagedBlock{}, 10, nil
}

func (f *fakeDevfsManager) Reload(context.Context) error {
	f.calls++
	return f.reloadErr
}

func TestOSFileWriterReadAndWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "host.conf")
	files := OSFileWriter{}

	if data, existed, err := files.Read(path); err != nil || existed || data != nil {
		t.Errorf("Read missing = %q, %v, %v", data, existed, err)
	}
	if err := files.WriteAtomic(path, []byte("one\n"), 0); err != nil {
		t.Fatalf("WriteAtomic new error: %v", err)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("stat new file: %v", err)
	} else if got, want := info.Mode().Perm(), os.FileMode(0o644); got != want && os.PathSeparator != '\\' {
		t.Errorf("new file mode = %04o, want %04o", got, want)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if err := files.WriteAtomic(path, []byte("two\n"), 0); err != nil {
		t.Fatalf("WriteAtomic existing error: %v", err)
	}
	if data, existed, err := files.Read(path); err != nil || !existed || string(data) != "two\n" {
		t.Errorf("Read existing = %q, %v, %v", data, existed, err)
	}
	if info, err := os.Stat(path); err == nil && info.Mode().Perm() != 0o600 && os.PathSeparator != '\\' {
		t.Errorf("existing mode = %04o, want preserved 0600", info.Mode().Perm())
	}
	if err := files.WriteAtomic(path, []byte("three\n"), 0o640); err != nil {
		t.Fatalf("WriteAtomic explicit mode error: %v", err)
	}
	if info, err := os.Stat(path); err == nil && info.Mode().Perm() != 0o640 && os.PathSeparator != '\\' {
		t.Errorf("explicit mode = %04o, want 0640", info.Mode().Perm())
	}

	broken := OSFileWriter{readFileFn: func(string) ([]byte, error) { return nil, errors.New("read boom") }}
	if _, _, err := broken.Read(path); err == nil {
		t.Fatal("Read returned no error from the injected reader")
	}
}

func TestOSFileWriterErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "host.conf")
	statErr := errors.New("stat boom")

	files := OSFileWriter{statFn: func(string) (os.FileInfo, error) { return nil, statErr }}
	if err := files.WriteAtomic(path, []byte("x"), 0); !errors.Is(err, statErr) {
		t.Errorf("WriteAtomic stat error = %v", err)
	}

	createErr := errors.New("create boom")
	files = OSFileWriter{createTempFn: func(string, string) (atomicTemp, error) { return nil, createErr }}
	if err := files.WriteAtomic(path, []byte("x"), 0o644); !errors.Is(err, createErr) {
		t.Errorf("WriteAtomic create error = %v", err)
	}

	tempFailure := func(temp *fakeAtomicTemp, removeErr error) OSFileWriter {
		return OSFileWriter{
			createTempFn: func(string, string) (atomicTemp, error) { return temp, nil },
			removeFn: func(string) error {
				return removeErr
			},
		}
	}
	cases := []struct {
		name   string
		temp   *fakeAtomicTemp
		target error
	}{
		{name: "chmod", temp: &fakeAtomicTemp{name: path + ".tmp", chmodEr: errors.New("chmod boom")}, target: errors.New("chmod boom")},
		{name: "write", temp: &fakeAtomicTemp{name: path + ".tmp", writeEr: errors.New("write boom")}, target: errors.New("write boom")},
		{name: "sync", temp: &fakeAtomicTemp{name: path + ".tmp", syncEr: errors.New("sync boom")}, target: errors.New("sync boom")},
		{name: "close", temp: &fakeAtomicTemp{name: path + ".tmp", closeEr: errors.New("close boom")}, target: errors.New("close boom")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			files := tempFailure(testCase.temp, nil)
			if err := files.WriteAtomic(path, []byte("x"), 0o644); err == nil || !strings.Contains(err.Error(), testCase.target.Error()) {
				t.Fatalf("WriteAtomic error = %v", err)
			}
			if !testCase.temp.closed {
				t.Error("temporary file was not closed after the failure")
			}
		})
	}

	renameErr := errors.New("rename boom")
	files = OSFileWriter{
		createTempFn: func(string, string) (atomicTemp, error) { return &fakeAtomicTemp{name: path + ".tmp"}, nil },
		renameFn:     func(string, string) error { return renameErr },
		removeFn:     func(string) error { return nil },
	}
	if err := files.WriteAtomic(path, []byte("x"), 0o644); !errors.Is(err, renameErr) {
		t.Errorf("WriteAtomic rename error = %v", err)
	}
	_ = tempFailure(&fakeAtomicTemp{name: path + ".tmp"}, nil)
}

func TestOSFileWriterBackupAndRestore(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	backup := filepath.Join(dir, "source.pre-harry-potter")
	files := OSFileWriter{}

	if err := files.CopyBackup(source, backup); err != nil {
		t.Fatalf("CopyBackup absent source error: %v", err)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("CopyBackup created a backup for an absent source: %v", err)
	}
	if err := os.WriteFile(source, []byte("original\n"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	if err := files.CopyBackup(source, backup); err != nil {
		t.Fatalf("CopyBackup error: %v", err)
	}
	if err := os.WriteFile(source, []byte("changed\n"), 0o600); err != nil {
		t.Fatalf("change source: %v", err)
	}
	if err := files.CopyBackup(source, backup); err != nil {
		t.Fatalf("CopyBackup second error: %v", err)
	}
	if data, err := os.ReadFile(backup); err != nil || string(data) != "original\n" {
		t.Errorf("backup = %q, %v; want the first contents", data, err)
	}

	restored := filepath.Join(dir, "restored")
	if err := files.RestoreOrRemove(restored, backup, false); err != nil {
		t.Fatalf("RestoreOrRemove restore error: %v", err)
	}
	if data, err := os.ReadFile(restored); err != nil || string(data) != "original\n" {
		t.Errorf("restored = %q, %v", data, err)
	}

	created := filepath.Join(dir, "created")
	if err := os.WriteFile(created, []byte("new\n"), 0o644); err != nil {
		t.Fatalf("write created: %v", err)
	}
	if err := files.RestoreOrRemove(created, "", false); err != nil {
		t.Fatalf("RestoreOrRemove remove error: %v", err)
	}
	if _, err := os.Stat(created); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("created file still exists: %v", err)
	}
	if err := files.RestoreOrRemove(filepath.Join(dir, "absent"), "", false); err != nil {
		t.Errorf("RestoreOrRemove absent file error: %v", err)
	}
	if err := files.RestoreOrRemove(created, filepath.Join(dir, "missing-backup"), true); err == nil {
		t.Error("RestoreOrRemove returned no error for a missing backup of an existing file")
	}

	nonEmptyDir := filepath.Join(dir, "nonempty")
	if err := os.Mkdir(nonEmptyDir, 0o755); err != nil {
		t.Fatalf("mkdir nonempty: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nonEmptyDir, "child"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}
	if err := files.RestoreOrRemove(nonEmptyDir, "", false); err == nil {
		t.Error("RestoreOrRemove returned no error when remove failed")
	}

	statBOOM := errors.New("stat boom")
	if err := (OSFileWriter{statFn: func(path string) (os.FileInfo, error) {
		if path == source {
			return os.Stat(source)
		}
		return nil, statBOOM
	}}).CopyBackup(source, backup); !errors.Is(err, statBOOM) {
		t.Errorf("CopyBackup backup stat error = %v", err)
	}
	if err := (OSFileWriter{statFn: func(path string) (os.FileInfo, error) {
		if path == backup {
			return nil, os.ErrNotExist
		}
		return nil, statBOOM
	}}).CopyBackup(source, backup); !errors.Is(err, statBOOM) {
		t.Errorf("CopyBackup source stat error = %v", err)
	}
	if err := files.CopyBackup(dir, filepath.Join(dir, "dir-backup")); err == nil {
		t.Error("CopyBackup returned no error when reading a directory")
	}
	if err := files.CopyBackup(source, filepath.Join(dir, "missing", "backup")); err == nil {
		t.Error("CopyBackup returned no error when the backup could not be written")
	}
	if err := (OSFileWriter{statFn: func(string) (os.FileInfo, error) {
		return nil, statBOOM
	}}).RestoreOrRemove(restored, backup, true); !errors.Is(err, statBOOM) {
		t.Errorf("RestoreOrRemove backup stat error = %v", err)
	}
	if err := files.RestoreOrRemove(restored, dir, false); err == nil {
		t.Error("RestoreOrRemove returned no error when reading a directory as backup")
	}
	if err := files.RestoreOrRemove(filepath.Join(dir, "missing", "path"), backup, false); err == nil {
		t.Error("RestoreOrRemove returned no error when restore write failed")
	}
}

func TestJoinManagedLines(t *testing.T) {
	if got := joinManagedLines(nil); got != "" {
		t.Errorf("joinManagedLines(nil) = %q", got)
	}
	if got := joinManagedLines([]string{"a", "b"}); got != "a\nb\n" {
		t.Errorf("joinManagedLines = %q", got)
	}
}

func TestApplyPFErrorsAndRollback(t *testing.T) {
	ctx := context.Background()
	path := "/etc/pf.conf"
	backup := path + BackupSuffix
	block := ManagedBlock{Path: path, BackupPath: backup, Content: []byte("candidate\n")}

	cases := []struct {
		name        string
		files       *fakeFileWriter
		pf          *fakePFConfManager
		wantErr     string
		wantWrite   []string
		wantRestore int
	}{
		{
			name: "read error",
			files: &fakeFileWriter{readFn: func(string) ([]byte, bool, error) {
				return nil, false, errors.New("read boom")
			}},
			pf:      &fakePFConfManager{},
			wantErr: "read boom",
		},
		{
			name: "candidate write error",
			files: &fakeFileWriter{writeFn: func(p string, _ []byte, _ os.FileMode) error {
				if p == path+TempSuffix {
					return errors.New("temp boom")
				}
				return nil
			}},
			pf:      &fakePFConfManager{},
			wantErr: "temp boom",
		},
		{
			name:        "validate error",
			files:       &fakeFileWriter{},
			pf:          &fakePFConfManager{validateErr: errors.New("invalid")},
			wantErr:     "invalid",
			wantRestore: 1,
		},
		{
			name: "validate cleanup error",
			files: &fakeFileWriter{restoreFn: func(string, string, bool) error {
				return errors.New("cleanup boom")
			}},
			pf:          &fakePFConfManager{validateErr: errors.New("invalid")},
			wantErr:     "cleanup boom",
			wantRestore: 1,
		},
		{
			name: "temporary remove error",
			files: &fakeFileWriter{restoreFn: func(string, string, bool) error {
				return errors.New("remove boom")
			}},
			pf:          &fakePFConfManager{},
			wantErr:     "remove boom",
			wantRestore: 1,
		},
		{
			name: "backup error",
			files: &fakeFileWriter{copyFn: func(string, string) error {
				return errors.New("backup boom")
			}},
			pf:          &fakePFConfManager{},
			wantErr:     "backup boom",
			wantRestore: 1,
		},
		{
			name: "target write error",
			files: &fakeFileWriter{
				restoreFn: func(string, string, bool) error { return nil },
				writeFn: func(p string, _ []byte, _ os.FileMode) error {
					if p == path {
						return errors.New("target boom")
					}
					return nil
				},
			},
			pf:          &fakePFConfManager{},
			wantErr:     "target boom",
			wantRestore: 1,
		},
		{
			name: "reload error rollback",
			files: &fakeFileWriter{
				restoreFn: func(string, string, bool) error { return nil },
			},
			pf:          &fakePFConfManager{reloadErr: errors.New("reload boom")},
			wantErr:     "reload boom",
			wantRestore: 2,
		},
		{
			name: "reload error rollback failure",
			files: &fakeFileWriter{restoreFn: func() func(string, string, bool) error {
				calls := 0
				return func(string, string, bool) error {
					calls++
					if calls == 1 {
						return nil
					}
					return errors.New("rollback boom")
				}
			}()},
			pf:          &fakePFConfManager{reloadErr: errors.New("reload boom")},
			wantErr:     "rollback boom",
			wantRestore: 2,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service := &Setup{files: testCase.files, pfConf: testCase.pf}
			err := service.applyPF(ctx, block)
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Fatalf("applyPF error = %v, want %q", err, testCase.wantErr)
			}
			if testCase.files.restoreCalls != testCase.wantRestore {
				t.Errorf("restore calls = %d, want %d", testCase.files.restoreCalls, testCase.wantRestore)
			}
		})
	}

	files := &fakeFileWriter{}
	pf := &fakePFConfManager{}
	service := &Setup{files: files, pfConf: pf}
	if err := service.applyPF(ctx, block); err != nil {
		t.Fatalf("applyPF success error: %v", err)
	}
	if len(pf.validated) != 1 || strings.Join(pf.validated, ",") != path+TempSuffix {
		t.Errorf("validated = %v, want the candidate temp path", pf.validated)
	}
	if len(pf.reloaded) != 1 || strings.Join(pf.reloaded, ",") != path {
		t.Errorf("reloaded = %v, want the target path", pf.reloaded)
	}
	if len(files.writeCalls) != 2 || files.copyCalls != 1 || files.restoreCalls != 1 {
		t.Errorf("write/copy/restore calls = %v/%d/%d", files.writeCalls, files.copyCalls, files.restoreCalls)
	}
}

func TestApplyDevfsErrorsAndRollback(t *testing.T) {
	ctx := context.Background()
	path := "/etc/devfs.rules"
	backup := path + BackupSuffix
	block := ManagedBlock{Path: path, BackupPath: backup, Content: []byte("candidate\n")}

	cases := []struct {
		name    string
		files   *fakeFileWriter
		devfs   *fakeDevfsManager
		wantErr string
	}{
		{
			name: "read error",
			files: &fakeFileWriter{readFn: func(string) ([]byte, bool, error) {
				return nil, false, errors.New("read boom")
			}},
			devfs:   &fakeDevfsManager{},
			wantErr: "read boom",
		},
		{
			name: "backup error",
			files: &fakeFileWriter{copyFn: func(string, string) error {
				return errors.New("backup boom")
			}},
			devfs:   &fakeDevfsManager{},
			wantErr: "backup boom",
		},
		{
			name: "write error",
			files: &fakeFileWriter{writeFn: func(string, []byte, os.FileMode) error {
				return errors.New("write boom")
			}},
			devfs:   &fakeDevfsManager{},
			wantErr: "write boom",
		},
		{
			name:    "reload error rollback",
			files:   &fakeFileWriter{restoreFn: func(string, string, bool) error { return nil }},
			devfs:   &fakeDevfsManager{reloadErr: errors.New("reload boom")},
			wantErr: "reload boom",
		},
		{
			name: "reload error rollback failure",
			files: &fakeFileWriter{restoreFn: func(string, string, bool) error {
				return errors.New("rollback boom")
			}},
			devfs:   &fakeDevfsManager{reloadErr: errors.New("reload boom")},
			wantErr: "rollback boom",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service := &Setup{files: testCase.files, devfsRules: testCase.devfs}
			err := service.applyDevfs(ctx, block)
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Fatalf("applyDevfs error = %v, want %q", err, testCase.wantErr)
			}
		})
	}

	files := &fakeFileWriter{}
	devfs := &fakeDevfsManager{}
	service := &Setup{files: files, devfsRules: devfs}
	if err := service.applyDevfs(ctx, block); err != nil {
		t.Fatalf("applyDevfs success error: %v", err)
	}
	if files.copyCalls != 1 || len(files.writeCalls) != 1 || devfs.calls != 1 {
		t.Errorf("calls copy/write/devfs = %d/%d/%d", files.copyCalls, len(files.writeCalls), devfs.calls)
	}
}

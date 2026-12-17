package host

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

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

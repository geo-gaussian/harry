package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

func validJail() jail.Jail {
	return jail.Jail{
		ID:            "a1b2c3d4e5",
		Name:          "demo",
		State:         jail.StateStopped,
		RuntimeMode:   jail.RuntimeEntryPoint,
		NetworkMode:   jail.NetworkLoopbackAlias,
		RestartPolicy: jail.RestartNo,
		CreatedAt:     time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC),
	}
}

func TestLockExcludesASecondHolder(t *testing.T) {
	store := New(t.TempDir())
	ctx := context.Background()

	unlock, err := store.Lock(ctx)
	if err != nil {
		t.Fatalf("first Lock error: %v", err)
	}
	if _, err := store.Lock(ctx); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Lock error = %v, want ErrLocked", err)
	}
	if err := unlock(); err != nil {
		t.Fatalf("unlock error: %v", err)
	}

	again, err := store.Lock(ctx)
	if err != nil {
		t.Fatalf("Lock after unlock error: %v", err)
	}
	if err := again(); err != nil {
		t.Fatalf("second unlock error: %v", err)
	}
}

func TestLockRejectsACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := New(t.TempDir()).Lock(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Lock error = %v, want context.Canceled", err)
	}
}

func TestLockReportsAnOpenError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return nil, errors.New("open failed")
	})

	if _, err := store.Lock(context.Background()); err == nil {
		t.Fatal("Lock returned no error")
	}
}

func TestLockReportsAnUnexpectedFlockError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{fd: ^uintptr(0)}, nil
	})

	if _, err := store.Lock(context.Background()); err == nil {
		t.Fatal("Lock returned no error for an invalid file descriptor")
	}
}

func TestUnlockReportsAFlockError(t *testing.T) {
	real, err := os.CreateTemp(t.TempDir(), "lock")
	if err != nil {
		t.Fatalf("create temporary file: %v", err)
	}
	t.Cleanup(func() { _ = real.Close() })

	file := &fakeFile{fd: real.Fd()}
	store, _ := newFakeStore(func(string) (stateFile, error) { return file, nil })

	unlock, err := store.Lock(context.Background())
	if err != nil {
		t.Fatalf("Lock error: %v", err)
	}
	file.fd = ^uintptr(0)
	if err := unlock(); err == nil {
		t.Fatal("unlock returned no error")
	}
}

func TestUnlockReportsACloseError(t *testing.T) {
	real, err := os.CreateTemp(t.TempDir(), "lock")
	if err != nil {
		t.Fatalf("create temporary file: %v", err)
	}
	t.Cleanup(func() { _ = real.Close() })

	file := &fakeFile{fd: real.Fd()}
	store, _ := newFakeStore(func(string) (stateFile, error) { return file, nil })

	unlock, err := store.Lock(context.Background())
	if err != nil {
		t.Fatalf("Lock error: %v", err)
	}
	file.closeErr = errors.New("close failed")
	if err := unlock(); err == nil {
		t.Fatal("unlock returned no error")
	}
}

func TestSaveAndLoadJails(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	want := JailsFile{Jails: []jail.Jail{validJail()}}

	if err := store.SaveJails(ctx, want); err != nil {
		t.Fatalf("SaveJails error: %v", err)
	}
	got, err := store.LoadJails(ctx)
	if err != nil {
		t.Fatalf("LoadJails error: %v", err)
	}
	if got.SchemaVersion != JailsSchemaVersion {
		t.Errorf("SchemaVersion = %d, want %d", got.SchemaVersion, JailsSchemaVersion)
	}
	if len(got.Jails) != 1 || got.Jails[0].ID != validJail().ID {
		t.Errorf("Jails = %+v, want the saved record", got.Jails)
	}

	info, err := os.Stat(filepath.Join(dir, JailsName))
	if err != nil {
		t.Fatalf("stat %s: %v", JailsName, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%s mode = %o, want 600", JailsName, info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, JailsName+".tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary file still exists: %v", err)
	}
}

func TestSaveAndLoadImages(t *testing.T) {
	store := New(t.TempDir())
	ctx := context.Background()
	want := ImagesFile{Images: []jail.Image{{Identity: "freebsd:14.5-RELEASE@sha256:0000"}}}

	if err := store.SaveImages(ctx, want); err != nil {
		t.Fatalf("SaveImages error: %v", err)
	}
	got, err := store.LoadImages(ctx)
	if err != nil {
		t.Fatalf("LoadImages error: %v", err)
	}
	if len(got.Images) != 1 || got.Images[0].Identity != want.Images[0].Identity {
		t.Errorf("Images = %+v, want the saved record", got.Images)
	}
}

func TestSaveAndLoadPorts(t *testing.T) {
	store := New(t.TempDir())
	ctx := context.Background()
	want := PortsFile{
		Addresses: []AddressAllocation{{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}},
		Ports: []PortAllocation{{
			HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80,
			Protocol: "tcp", JailID: "a1b2c3d4e5",
		}},
	}

	if err := store.SavePorts(ctx, want); err != nil {
		t.Fatalf("SavePorts error: %v", err)
	}
	got, err := store.LoadPorts(ctx)
	if err != nil {
		t.Fatalf("LoadPorts error: %v", err)
	}
	if len(got.Addresses) != 1 || got.Addresses[0].Address != "10.0.0.2" {
		t.Errorf("Addresses = %+v, want the saved allocation", got.Addresses)
	}
	if len(got.Ports) != 1 || got.Ports[0].HostPort != 8080 {
		t.Errorf("Ports = %+v, want the saved allocation", got.Ports)
	}
}

func TestLoadReturnsEmptyDocumentsWhenMissing(t *testing.T) {
	store := New(t.TempDir())
	ctx := context.Background()

	jails, err := store.LoadJails(ctx)
	if err != nil {
		t.Fatalf("LoadJails error: %v", err)
	}
	if jails.SchemaVersion != JailsSchemaVersion || len(jails.Jails) != 0 {
		t.Errorf("JailsFile = %+v, want an empty schema-2 document", jails)
	}

	images, err := store.LoadImages(ctx)
	if err != nil {
		t.Fatalf("LoadImages error: %v", err)
	}
	if images.SchemaVersion != ImagesSchemaVersion || len(images.Images) != 0 {
		t.Errorf("ImagesFile = %+v, want an empty schema-3 document", images)
	}

	ports, err := store.LoadPorts(ctx)
	if err != nil {
		t.Fatalf("LoadPorts error: %v", err)
	}
	if ports.SchemaVersion != SchemaVersion || len(ports.Ports) != 0 {
		t.Errorf("PortsFile = %+v, want an empty schema-1 document", ports)
	}
}

func TestLoadRejectsCorruptJSON(t *testing.T) {
	cases := []struct {
		name string
		file string
		load func(*FileStore) error
	}{
		{name: "jails", file: JailsName, load: func(store *FileStore) error {
			_, err := store.LoadJails(context.Background())
			return err
		}},
		{name: "images", file: ImagesName, load: func(store *FileStore) error {
			_, err := store.LoadImages(context.Background())
			return err
		}},
		{name: "ports", file: PortsName, load: func(store *FileStore) error {
			_, err := store.LoadPorts(context.Background())
			return err
		}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, testCase.file), []byte("{"), 0o600); err != nil {
				t.Fatalf("write corrupt file: %v", err)
			}
			if err := testCase.load(New(dir)); !errors.Is(err, ErrStateCorrupt) {
				t.Fatalf("load error = %v, want ErrStateCorrupt", err)
			}
		})
	}
}

func TestLoadRejectsANewerSchema(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ImagesName), []byte(`{"schema_version":4}`), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if _, err := New(dir).LoadImages(context.Background()); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("LoadImages error = %v, want ErrSchemaTooNew", err)
	}
}

func TestLoadRejectsAMissingSchema(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, PortsName), []byte(`{"ports":[]}`), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if _, err := New(dir).LoadPorts(context.Background()); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("LoadPorts error = %v, want ErrStateCorrupt", err)
	}
}

func TestLoadReportsAReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, JailsName), 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}

	if _, err := New(dir).LoadJails(context.Background()); err == nil {
		t.Fatal("LoadJails returned no error")
	}
}

func TestLoadRejectsACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := New(t.TempDir()).LoadJails(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("LoadJails error = %v, want context.Canceled", err)
	}
}

func TestSaveRejectsInvalidRecords(t *testing.T) {
	store := New(t.TempDir())
	ctx := context.Background()
	invalidJail := validJail()
	invalidJail.ID = "nope"

	if err := store.SaveJails(ctx, JailsFile{Jails: []jail.Jail{invalidJail}}); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("SaveJails error = %v, want ErrStateCorrupt", err)
	}
	if err := store.SaveImages(ctx, ImagesFile{Images: []jail.Image{{}}}); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("SaveImages error = %v, want ErrStateCorrupt", err)
	}
	if err := store.SavePorts(ctx, PortsFile{Ports: []PortAllocation{{HostPort: 0}}}); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("SavePorts error = %v, want ErrStateCorrupt", err)
	}
}

func TestLoadRejectsInvalidRecords(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		content string
		load    func(*FileStore) error
	}{
		{
			name:    "jails",
			file:    JailsName,
			content: `{"schema_version":1,"jails":[{"id":"nope"}]}`,
			load: func(store *FileStore) error {
				_, err := store.LoadJails(context.Background())
				return err
			},
		},
		{
			name:    "images",
			file:    ImagesName,
			content: `{"schema_version":1,"images":[{"identity":""}]}`,
			load: func(store *FileStore) error {
				_, err := store.LoadImages(context.Background())
				return err
			},
		},
		{
			name:    "ports",
			file:    PortsName,
			content: `{"schema_version":1,"ports":[{"host_port":0}]}`,
			load: func(store *FileStore) error {
				_, err := store.LoadPorts(context.Background())
				return err
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, testCase.file), []byte(testCase.content), 0o600); err != nil {
				t.Fatalf("write file: %v", err)
			}
			if err := testCase.load(New(dir)); !errors.Is(err, ErrStateCorrupt) {
				t.Fatalf("load error = %v, want ErrStateCorrupt", err)
			}
		})
	}
}

func TestSaveRejectsACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := New(t.TempDir()).SavePorts(ctx, PortsFile{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SavePorts error = %v, want context.Canceled", err)
	}
}

func TestWriteReportsAMarshalError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) { return &fakeFile{}, nil })

	if err := store.write(context.Background(), JailsName, make(chan int)); err == nil {
		t.Fatal("write returned no error for a value that cannot be marshalled")
	}
}

func TestWriteReportsAnOpenError(t *testing.T) {
	store, _ := newFakeStore(func(name string) (stateFile, error) {
		if strings.HasSuffix(name, ".tmp") {
			return nil, errors.New("open failed")
		}
		return &fakeFile{}, nil
	})

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteReportsAWriteError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{writeErr: errors.New("write failed")}, nil
	})

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteReportsASyncError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{syncErr: errors.New("sync failed")}, nil
	})

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteReportsACloseError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{closeErr: errors.New("close failed")}, nil
	})

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteReportsARenameError(t *testing.T) {
	store, fs := newFakeStore(func(string) (stateFile, error) { return &fakeFile{}, nil })
	fs.renameFn = func(string, string) error { return errors.New("rename failed") }

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteReportsADirectoryOpenError(t *testing.T) {
	store, _ := newFakeStore(func(name string) (stateFile, error) {
		if name == "/state" {
			return nil, errors.New("open directory failed")
		}
		return &fakeFile{}, nil
	})

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteReportsADirectorySyncError(t *testing.T) {
	store, _ := newFakeStore(func(name string) (stateFile, error) {
		if name == "/state" {
			return &fakeFile{syncErr: errors.New("sync directory failed")}, nil
		}
		return &fakeFile{}, nil
	})

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteReportsADirectoryCloseError(t *testing.T) {
	store, _ := newFakeStore(func(name string) (stateFile, error) {
		if name == "/state" {
			return &fakeFile{closeErr: errors.New("close directory failed")}, nil
		}
		return &fakeFile{}, nil
	})

	if err := store.write(context.Background(), JailsName, JailsFile{}); err == nil {
		t.Fatal("write returned no error")
	}
}

func TestWriteRejectsACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	store, _ := newFakeStore(func(string) (stateFile, error) { return &fakeFile{}, nil })
	if err := store.write(ctx, JailsName, JailsFile{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("write error = %v, want context.Canceled", err)
	}
}

func TestBuildsStoreRoundtripAndFailures(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	missing, err := store.LoadBuilds(ctx)
	if err != nil || missing.SchemaVersion != BuildsSchemaVersion || len(missing.Builds) != 0 {
		t.Fatalf("missing builds = %+v, %v", missing, err)
	}
	record := validBuildRecord()
	if err := store.SaveBuilds(ctx, BuildsFile{SchemaVersion: 1, Builds: []jail.BuildRecord{record}}); err != nil {
		t.Fatalf("SaveBuilds: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, BuildsName))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("builds mode = %o", info.Mode().Perm())
	}
	loaded, err := store.LoadBuilds(ctx)
	if err != nil || len(loaded.Builds) != 1 || loaded.Builds[0].ID != record.ID {
		t.Fatalf("loaded builds = %+v, %v", loaded, err)
	}
	if err := store.SaveBuilds(ctx, BuildsFile{Builds: []jail.BuildRecord{{ID: "bad"}}}); !errors.Is(
		err,
		ErrStateCorrupt,
	) {
		t.Fatalf("SaveBuilds invalid error = %v", err)
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.LoadBuilds(cancelCtx); !errors.Is(err, context.Canceled) {
		t.Errorf("LoadBuilds cancelled error = %v", err)
	}
	if err := store.SaveBuilds(cancelCtx, BuildsFile{}); !errors.Is(err, context.Canceled) {
		t.Errorf("SaveBuilds cancelled error = %v", err)
	}
	for _, testCase := range []struct {
		name    string
		content string
		want    error
	}{
		{name: "corrupt", content: "{", want: ErrStateCorrupt},
		{name: "newer", content: `{"schema_version":2}`, want: ErrSchemaTooNew},
		{name: "missing schema", content: `{"builds":[]}`, want: ErrStateCorrupt},
		{name: "invalid record", content: `{"schema_version":1,"builds":[{"id":"bad"}]}`, want: ErrStateCorrupt},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, BuildsName), []byte(testCase.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := New(dir).LoadBuilds(context.Background()); !errors.Is(err, testCase.want) {
				t.Fatalf("LoadBuilds error = %v, want %v", err, testCase.want)
			}
		})
	}
	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, BuildsName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir).LoadBuilds(context.Background()); err == nil {
		t.Fatal("LoadBuilds returned no error for a directory")
	}
}

package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/geo-gaussian/harry/internal/jail"
)

var _ Store = (*FileStore)(nil)

// stateFile is the subset of *os.File the store needs. The seam exists so the
// failure paths of a write can be tested deterministically.
type stateFile interface {
	io.Writer
	io.Closer
	io.ReaderAt
	Stat() (os.FileInfo, error)
	Sync() error
	Fd() uintptr
}

// fileSystem isolates the file-system calls that the store makes.
type fileSystem interface {
	openFile(name string, flag int, perm os.FileMode) (stateFile, error)
	rename(oldpath, newpath string) error
}

type osFileSystem struct{}

func (osFileSystem) openFile(name string, flag int, perm os.FileMode) (stateFile, error) {
	return os.OpenFile(name, flag, perm)
}

func (osFileSystem) rename(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

// FileStore stores state as files below one data directory.
type FileStore struct {
	dir string
	fs  fileSystem
}

// New returns a store rooted at dir. The directory itself is created by
// host-setup, not by the store.
func New(dir string) *FileStore {
	return &FileStore{dir: dir, fs: osFileSystem{}}
}

// Lock takes the exclusive, non-blocking flock on state.lock.
func (s *FileStore) Lock(ctx context.Context) (Unlock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.validatePrivatePath(s.path(LockName)); err != nil {
		return nil, err
	}

	path := s.path(LockName)
	file, err := s.fs.openFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	if err := lockFile(file); err != nil {
		_ = file.Close()
		if errors.Is(err, ErrLocked) {
			return nil, fmt.Errorf("%w: %s", ErrLocked, path)
		}
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}

	return func() error {
		if err := unlockFile(file); err != nil {
			_ = file.Close()
			return fmt.Errorf("unlocking %s: %w", path, err)
		}
		if err := file.Close(); err != nil {
			return fmt.Errorf("unlocking %s: %w", path, err)
		}
		return nil
	}, nil
}

// LoadJails reads jails.json, accepting v1 and v2, and returns a validated v2
// view. A v1 file is converted in memory and is not written.
func (s *FileStore) LoadJails(ctx context.Context) (JailsFile, error) {
	file := JailsFile{}
	found, err := s.load(ctx, JailsName, &file)
	if err != nil {
		return JailsFile{}, err
	}
	if !found {
		return JailsFile{SchemaVersion: JailsSchemaVersion}, nil
	}
	if err := file.validate(s.path(JailsName)); err != nil {
		return JailsFile{}, err
	}
	return file.migrateLegacy(), nil
}

// SaveJails replaces jails.json atomically as schema v2. When the previous
// on-disk document was v1, it appends one state.migrate event after the write.
func (s *FileStore) SaveJails(ctx context.Context, file JailsFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if file.SchemaVersion == SchemaVersion {
		file = file.migrateLegacy()
	}
	file.SchemaVersion = JailsSchemaVersion
	file.Jails = append([]jail.Jail(nil), file.Jails...)
	for index := range file.Jails {
		if file.Jails[index].RestartPolicy == "" {
			file.Jails[index].RestartPolicy = jail.RestartNo
		}
	}
	path := s.path(JailsName)
	if err := file.validate(path); err != nil {
		return err
	}
	legacyVersion, legacyJails, err := s.jailsOnDiskVersion(ctx)
	if err != nil {
		return err
	}
	if err := s.write(ctx, JailsName, file); err != nil {
		return err
	}
	if legacyVersion != 0 {
		if err := s.AppendEvent(ctx, Event{
			Action:  ActionStateMigrate,
			Subject: JailsName,
			Outcome: OutcomeSuccess,
			Detail: SafeDetail(map[string]any{
				"from_version": legacyVersion,
				"to_version":   JailsSchemaVersion,
				"jails":        legacyJails,
			}),
		}); err != nil {
			return fmt.Errorf("recording jail state migration: %w", err)
		}
	}
	return nil
}

// LoadImages reads images.json, accepting v1, v2 and v3, and returns a
// validated v3 view. A legacy file is converted in memory and is not written.
func (s *FileStore) LoadImages(ctx context.Context) (ImagesFile, error) {
	file, found, _, err := s.readImagesRaw(ctx)
	if err != nil {
		return ImagesFile{}, err
	}
	if !found {
		return ImagesFile{SchemaVersion: ImagesSchemaVersion}, nil
	}
	if err := file.validate(s.path(ImagesName)); err != nil {
		return ImagesFile{}, err
	}
	return file, nil
}

// SaveImages replaces images.json atomically as schema v3. When the previous
// on-disk document was v1 or v2, it appends one state.migrate event after the
// write.
func (s *FileStore) SaveImages(ctx context.Context, file ImagesFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := s.path(ImagesName)
	file.SchemaVersion = ImagesSchemaVersion
	file.Images = append([]jail.Image(nil), file.Images...)
	file.Layers = append([]jail.Layer(nil), file.Layers...)
	for index := range file.Images {
		file.Images[index].ApplyDefaults()
	}
	if err := file.validate(path); err != nil {
		return err
	}
	legacyVersion, legacyImages, err := s.imagesOnDiskVersion(ctx)
	if err != nil {
		return err
	}
	if err := s.write(ctx, ImagesName, file); err != nil {
		return err
	}
	if legacyVersion != 0 {
		if err := s.AppendEvent(ctx, Event{
			Action:  ActionStateMigrate,
			Subject: ImagesName,
			Outcome: OutcomeSuccess,
			Detail: SafeDetail(map[string]any{
				"from_version": legacyVersion,
				"to_version":   ImagesSchemaVersion,
				"images":       legacyImages,
				"layers":       len(file.Layers),
			}),
		}); err != nil {
			return fmt.Errorf("recording image state migration: %w", err)
		}
	}
	return nil
}

// LoadBuilds reads builds.json and validates its schema and records.
func (s *FileStore) LoadBuilds(ctx context.Context) (BuildsFile, error) {
	file := BuildsFile{}
	found, err := s.load(ctx, BuildsName, &file)
	if err != nil {
		return BuildsFile{}, err
	}
	if !found {
		return BuildsFile{SchemaVersion: BuildsSchemaVersion}, nil
	}
	if err := file.validate(s.path(BuildsName)); err != nil {
		return BuildsFile{}, err
	}
	return file, nil
}

// SaveBuilds replaces builds.json atomically.
func (s *FileStore) SaveBuilds(ctx context.Context, file BuildsFile) error {
	file.SchemaVersion = BuildsSchemaVersion
	path := s.path(BuildsName)
	if err := file.validate(path); err != nil {
		return err
	}
	return s.write(ctx, BuildsName, file)
}

// LoadPorts reads ports.json and validates its schema and records.
func (s *FileStore) LoadPorts(ctx context.Context) (PortsFile, error) {
	file := PortsFile{}
	found, err := s.load(ctx, PortsName, &file)
	if err != nil {
		return PortsFile{}, err
	}
	if !found {
		return PortsFile{SchemaVersion: SchemaVersion}, nil
	}
	if err := file.validate(s.path(PortsName)); err != nil {
		return PortsFile{}, err
	}
	return file, nil
}

// SavePorts replaces ports.json atomically.
func (s *FileStore) SavePorts(ctx context.Context, file PortsFile) error {
	file.SchemaVersion = SchemaVersion
	path := s.path(PortsName)
	if err := file.validate(path); err != nil {
		return err
	}
	return s.write(ctx, PortsName, file)
}

func (s *FileStore) path(name string) string {
	return filepath.Join(s.dir, name)
}

// load reads and parses one document. A missing file is not an error; the
// caller supplies an empty document. A parse failure names the path.
func (s *FileStore) load(ctx context.Context, name string, target any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	path := s.path(name)
	if err := s.validatePrivatePath(path); err != nil {
		return false, err
	}
	data, err := stateReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return true, fmt.Errorf("%w: %s: %v", ErrStateCorrupt, path, err)
	}
	return true, nil
}

// write replaces one document atomically: temporary file, fsync, rename and a
// directory fsync.
func (s *FileStore) write(ctx context.Context, name string, value any) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	path := s.path(name)
	if err := s.validatePrivatePath(path); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}

	temporary := path + ".tmp"
	file, err := s.fs.openFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := syncWrite(file, data); err != nil {
		_ = file.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := s.fs.rename(temporary, path); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	if err := syncDirectory(s.fs, filepath.Dir(path)); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}

func syncWrite(file stateFile, data []byte) error {
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func syncDirectory(fs fileSystem, dir string) error {
	file, err := fs.openFile(dir, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

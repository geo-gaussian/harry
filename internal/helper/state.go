package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/geo-gaussian/harry/internal/state"
)

const HelperStateVersion = 1
const OwnershipFileName, LeasesFileName, JournalsDirName = "ownership.json", "leases.json", "journals"

var (
	ErrStateInvalid      = errors.New("helper state is invalid")
	ErrStateCorrupt      = errors.New("helper state is corrupt")
	ErrStateNotFound     = errors.New("helper state not found")
	ErrStateLocked       = state.ErrLocked
	stateIDPattern       = regexp.MustCompile(`^[0-9a-f]{10}$`)
	stateTokenPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@/-]*$`)
	imageIdentityPattern = regexp.MustCompile(
		`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*` +
			`:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}(?:@sha256:[0-9a-f]{64})?$`,
	)
	journalOperationPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+$`)
	ownershipKinds          = map[string]bool{
		"jail": true, "image": true, "volume": true, "network": true,
		"build": true, "membership": true, "port": true, "address": true,
	}
)

type HelperState struct {
	dir           string
	auditLog      string
	maxAuditBytes int64
	auditMu       sync.Mutex
}

func OpenHelperState(dir, auditLog string, maxAuditBytes int64) (*HelperState, error) {
	if _, err := validatePath("helper state directory", dir); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStateInvalid, err)
	}
	info, err := os.Lstat(dir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%w: helper state path must be a real directory: %v", ErrStateInvalid, err)
	}
	if _, err := validatePath("audit log", auditLog); err != nil || !pathWithin(dir, auditLog) || maxAuditBytes <= 0 {
		return nil, fmt.Errorf("%w: invalid audit log path or size", ErrStateInvalid)
	}
	journalDir := filepath.Join(dir, JournalsDirName)
	if err := os.MkdirAll(journalDir, 0o700); err != nil {
		return nil, fmt.Errorf("creating journal directory: %w", err)
	}
	journalInfo, err := os.Lstat(journalDir)
	if err != nil || journalInfo.Mode()&os.ModeSymlink != 0 || !journalInfo.IsDir() {
		return nil, fmt.Errorf("%w: journals path must be a real directory", ErrStateInvalid)
	}
	return &HelperState{dir: dir, auditLog: auditLog, maxAuditBytes: maxAuditBytes}, nil
}
func (s *HelperState) Lock(ctx context.Context) (func() error, error) {
	return state.New(s.dir).Lock(ctx)
}
func removeStatePath(path, label string) error {
	if err := stateRemove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", label, err)
	}
	return nil
}

type OwnershipRecord struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	OwnerUID  uint32    `json:"owner_uid"`
	ParentID  string    `json:"parent_id,omitempty"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
type OwnershipFile struct {
	SchemaVersion int               `json:"schema_version"`
	Records       []OwnershipRecord `json:"records"`
}

func validTimestamp(value time.Time) bool {
	return !value.IsZero() && value.Location() == time.UTC
}
func validText(value string, max int) bool {
	return value != "" && len(value) <= max && utf8.ValidString(value) && !hasControl(value)
}
func validToken(value string, max int) bool {
	return value != "" && len(value) <= max && stateTokenPattern.MatchString(value)
}
func validOwnershipID(kind, id string) bool {
	if kind == "image" {
		return imageIdentityPattern.MatchString(id)
	}
	return stateIDPattern.MatchString(id)
}
func (record OwnershipRecord) Validate() error {
	if !ownershipKinds[record.Kind] || !validOwnershipID(record.Kind, record.ID) ||
		!validToken(record.Name, 256) || (record.ParentID != "" && !validToken(record.ParentID, 256)) ||
		!validToken(record.State, 64) {
		return fmt.Errorf("%w: invalid ownership identity or state", ErrStateInvalid)
	}
	if !validTimestamp(record.CreatedAt) || !validTimestamp(record.UpdatedAt) ||
		record.UpdatedAt.Before(record.CreatedAt) {
		return fmt.Errorf("%w: invalid ownership timestamps", ErrStateInvalid)
	}
	return nil
}
func (file OwnershipFile) Validate() error {
	if file.SchemaVersion != HelperStateVersion {
		return fmt.Errorf("%w: unsupported ownership schema version %d", ErrStateInvalid, file.SchemaVersion)
	}
	ids := make(map[string]bool, len(file.Records))
	names := make(map[string]bool, len(file.Records))
	for _, record := range file.Records {
		if err := record.Validate(); err != nil {
			return err
		}
		idKey := record.Kind + "\x00" + record.ID
		nameKey := record.Kind + "\x00" + record.Name
		if ids[idKey] || names[nameKey] {
			return fmt.Errorf("%w: duplicate ownership record %q", ErrStateInvalid, record.ID)
		}
		ids[idKey], names[nameKey] = true, true
	}
	return nil
}
func loadStateDocument[T any](s *HelperState, name string, empty T, validate func(T) error) (T, error) {
	found, err := readStateJSON(filepath.Join(s.dir, name), &empty)
	if err != nil || !found {
		return empty, err
	}
	if err := validate(empty); err != nil {
		var zero T
		return zero, err
	}
	return empty, nil
}
func (s *HelperState) LoadOwnership() (OwnershipFile, error) {
	empty := OwnershipFile{SchemaVersion: HelperStateVersion}
	return loadStateDocument(s, OwnershipFileName, empty, OwnershipFile.Validate)
}
func (s *HelperState) SaveOwnership(file OwnershipFile) error {
	file.SchemaVersion = HelperStateVersion
	if err := file.Validate(); err != nil {
		return err
	}
	return writeStateJSON(filepath.Join(s.dir, OwnershipFileName), file)
}

var (
	stateCreateTemp = os.CreateTemp
	stateWriteFile  = os.WriteFile
	stateRename     = os.Rename
	stateRemove     = os.Remove
	stateMarshal    = json.Marshal
)

func writeStateJSON(path string, value any) error {
	data, err := stateMarshal(value)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	return writeStateFile(path, append(data, '\n'))
}
func writeStateFile(path string, data []byte) error {
	temporary, err := stateCreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temporary state file for %s: %w", path, err)
	}
	name := temporary.Name()
	_ = temporary.Close()
	if err := stateWriteFile(name, data, 0o600); err != nil {
		_ = stateRemove(name)
		return fmt.Errorf("writing %s: %w", name, err)
	}
	if err := stateRename(name, path); err != nil {
		_ = stateRemove(name)
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}
func readStateJSON(path string, target any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return true, fmt.Errorf("%w: %s: %v", ErrStateCorrupt, path, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return true, fmt.Errorf("%w: %s: trailing data", ErrStateCorrupt, path)
	}
	return true, nil
}

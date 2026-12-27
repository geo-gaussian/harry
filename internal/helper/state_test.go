package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	stateNow    = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	ownBase     = OwnershipRecord{ID: "0123456789", Kind: "jail", Name: "demo", OwnerUID: 1000, State: "active", CreatedAt: stateNow, UpdatedAt: stateNow}
	imageBase   = OwnershipRecord{ID: "repo:tag", Kind: "image", Name: "repo:tag", OwnerUID: 1000, State: "ready", CreatedAt: stateNow, UpdatedAt: stateNow}
	addressBase = AddressLease{NetworkID: "0123456789", Address: "10.0.0.2", PrefixLen: 24, OwnerUID: 1000, ResourceKind: "jail", ResourceID: "abcdef0123", AllocatedAt: stateNow}
	portBase    = PortLease{HostIP: "0.0.0.0", HostPort: 8080, Protocol: "tcp", JailIP: "10.0.0.2", JailPort: 80, OwnerUID: 1000, JailID: "abcdef0123", AllocatedAt: stateNow}
	journalBase = OperationJournal{ID: "0123456789", Operation: "jail.start", OwnerUID: 1000, ResourceID: "abcdef0123", Phase: JournalPending, Sentinels: JournalSentinels{Datasets: []string{"zroot/harry"}, Snapshots: []string{"zroot/harry@base"}, Paths: []string{"/var/db/potter"}, Interfaces: []string{"epair0a"}, Anchors: []string{"harry"}, Leases: []string{"ip-10.0.0.2"}}, StartedAt: stateNow, UpdatedAt: stateNow}
	auditBase   = AuditRecord{SchemaVersion: HelperStateVersion, Timestamp: stateNow, RequestID: "req-1", PeerUID: 1000, PeerGID: 4500, Operation: "jail.start", Outcome: AuditOutcomeSuccess}
)

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func wantErr(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
}
func wantStateErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("error = %v, want %v", err, target)
	}
}
func mutated[T any](base T, change func(*T)) T {
	change(&base)
	return base
}
func openTestState(t *testing.T, maxAudit int64) (*HelperState, string) {
	t.Helper()
	dir := t.TempDir()
	state, err := OpenHelperState(dir, filepath.Join(dir, "audit.jsonl"), maxAudit)
	noErr(t, err)
	return state, dir
}
func TestOpenHelperStateAndLock(t *testing.T) {
	state, dir := openTestState(t, 4096)
	bad := func(path, audit string, max int64) {
		if _, err := OpenHelperState(path, audit, max); err == nil {
			t.Fatal("OpenHelperState accepted invalid state")
		}
	}
	bad("relative", filepath.Join(dir, "audit.jsonl"), 4096)
	bad(filepath.Join(dir, "missing"), filepath.Join(dir, "missing", "audit.jsonl"), 4096)
	bad(dir, filepath.Join(t.TempDir(), "audit.jsonl"), 4096)
	link := filepath.Join(dir, "link")
	noErr(t, os.Symlink(dir, link))
	bad(link, filepath.Join(link, "audit.jsonl"), 4096)
	badJournals := t.TempDir()
	noErr(t, os.WriteFile(filepath.Join(badJournals, JournalsDirName), nil, 0o600))
	bad(badJournals, filepath.Join(badJournals, "audit.jsonl"), 4096)
	linkJournals := t.TempDir()
	noErr(t, os.Symlink(t.TempDir(), filepath.Join(linkJournals, JournalsDirName)))
	bad(linkJournals, filepath.Join(linkJournals, "audit.jsonl"), 4096)
	unlock, err := state.Lock(context.Background())
	noErr(t, err)
	_, err = state.Lock(context.Background())
	wantStateErr(t, err, ErrStateLocked)
	noErr(t, unlock())
	unlock, err = state.Lock(context.Background())
	noErr(t, err)
	noErr(t, unlock())
}
func TestOwnershipValidationAndStore(t *testing.T) {
	noErr(t, ownBase.Validate())
	noErr(t, imageBase.Validate())
	for _, err := range []error{
		mutated(ownBase, func(r *OwnershipRecord) { r.Kind = "bad" }).Validate(),
		mutated(ownBase, func(r *OwnershipRecord) { r.ID = "bad" }).Validate(),
		mutated(ownBase, func(r *OwnershipRecord) { r.Name, r.State, r.ParentID = "bad name", "", "bad name" }).Validate(),
		mutated(ownBase, func(r *OwnershipRecord) { r.CreatedAt = time.Time{} }).Validate(),
	} {
		wantStateErr(t, err, ErrStateInvalid)
	}
	file := OwnershipFile{SchemaVersion: HelperStateVersion, Records: []OwnershipRecord{ownBase, imageBase}}
	noErr(t, file.Validate())
	dupID := mutated(ownBase, func(r *OwnershipRecord) { r.Name = "other" })
	dupName := mutated(ownBase, func(r *OwnershipRecord) { r.ID = "abcdef0123" })
	for _, err := range []error{
		(OwnershipFile{}).Validate(),
		(OwnershipFile{SchemaVersion: 1, Records: []OwnershipRecord{{}}}).Validate(),
		(OwnershipFile{SchemaVersion: 1, Records: []OwnershipRecord{ownBase, dupID}}).Validate(),
		(OwnershipFile{SchemaVersion: 1, Records: []OwnershipRecord{ownBase, dupName}}).Validate(),
	} {
		wantStateErr(t, err, ErrStateInvalid)
	}
	state, dir := openTestState(t, 4096)
	empty, err := state.LoadOwnership()
	noErr(t, err)
	if empty.SchemaVersion != HelperStateVersion || len(empty.Records) != 0 {
		t.Fatalf("empty ownership = %+v", empty)
	}
	noErr(t, state.SaveOwnership(file))
	loaded, err := state.LoadOwnership()
	noErr(t, err)
	if !reflect.DeepEqual(loaded, file) {
		t.Fatalf("ownership = %+v", loaded)
	}
	wantStateErr(t, state.SaveOwnership(OwnershipFile{SchemaVersion: 1, Records: []OwnershipRecord{{}}}), ErrStateInvalid)
	path := filepath.Join(dir, OwnershipFileName)
	for _, data := range []string{`{`, `{"schema_version":1,"unknown":true}`, `{"schema_version":1,"records":[]} {}`, `{"schema_version":2,"records":[]}`} {
		noErr(t, os.WriteFile(path, []byte(data), 0o600))
		_, err := state.LoadOwnership()
		wantErr(t, err)
	}
	noErr(t, os.Remove(path))
	noErr(t, os.Mkdir(path, 0o700))
	_, err = state.LoadOwnership()
	wantErr(t, err)
}
func TestLeasesValidationAndStore(t *testing.T) {
	noErr(t, addressBase.Validate())
	noErr(t, portBase.Validate())
	for _, err := range []error{
		mutated(addressBase, func(l *AddressLease) { l.NetworkID = "bad" }).Validate(),
		mutated(addressBase, func(l *AddressLease) { l.Address = "::1" }).Validate(),
		mutated(addressBase, func(l *AddressLease) { l.PrefixLen = 0 }).Validate(),
		mutated(addressBase, func(l *AddressLease) { l.ResourceKind, l.ResourceID = "", "bad id" }).Validate(),
		mutated(addressBase, func(l *AddressLease) { l.AllocatedAt = time.Time{} }).Validate(),
		mutated(portBase, func(l *PortLease) { l.HostIP = "::1" }).Validate(),
		mutated(portBase, func(l *PortLease) { l.HostPort = 0 }).Validate(),
		mutated(portBase, func(l *PortLease) { l.Protocol = "icmp" }).Validate(),
		mutated(portBase, func(l *PortLease) { l.JailID = "bad" }).Validate(),
	} {
		wantStateErr(t, err, ErrStateInvalid)
	}
	file := LeasesFile{SchemaVersion: HelperStateVersion, Addresses: []AddressLease{addressBase}, Ports: []PortLease{portBase}}
	noErr(t, file.Validate())
	for _, err := range []error{
		(LeasesFile{}).Validate(),
		(LeasesFile{SchemaVersion: 1, Addresses: []AddressLease{{}}}).Validate(),
		(LeasesFile{SchemaVersion: 1, Ports: []PortLease{{}}}).Validate(),
		(LeasesFile{SchemaVersion: 1, Addresses: []AddressLease{addressBase, addressBase}}).Validate(),
		(LeasesFile{SchemaVersion: 1, Ports: []PortLease{portBase, portBase}}).Validate(),
	} {
		wantStateErr(t, err, ErrStateInvalid)
	}
	state, _ := openTestState(t, 4096)
	empty, err := state.LoadLeases()
	noErr(t, err)
	if empty.SchemaVersion != HelperStateVersion {
		t.Fatalf("empty leases = %+v", empty)
	}
	noErr(t, state.SaveLeases(file))
	loaded, err := state.LoadLeases()
	noErr(t, err)
	if !reflect.DeepEqual(loaded, file) {
		t.Fatalf("leases = %+v", loaded)
	}
	wantStateErr(t, state.SaveLeases(LeasesFile{Addresses: []AddressLease{{}}}), ErrStateInvalid)
}
func TestJournalValidationAndRecovery(t *testing.T) {
	noErr(t, journalBase.Validate())
	for _, err := range []error{
		mutated(journalBase, func(j *OperationJournal) { j.ID = "bad" }).Validate(),
		mutated(journalBase, func(j *OperationJournal) { j.Operation = "Bad" }).Validate(),
		mutated(journalBase, func(j *OperationJournal) { j.ResourceID, j.Phase, j.StartedAt = "", "bad", time.Time{} }).Validate(),
		mutated(journalBase, func(j *OperationJournal) { j.UpdatedAt = j.StartedAt.Add(-time.Second) }).Validate(),
		mutated(journalBase, func(j *OperationJournal) { j.Sentinels.Paths = []string{""} }).Validate(),
	} {
		wantStateErr(t, err, ErrStateInvalid)
	}
	state, dir := openTestState(t, 4096)
	noErr(t, state.SaveJournal(journalBase))
	loaded, err := state.LoadJournal(journalBase.ID)
	noErr(t, err)
	if !reflect.DeepEqual(loaded, journalBase) {
		t.Fatalf("journal = %+v", loaded)
	}
	_, err = state.LoadJournal("bad")
	wantStateErr(t, err, ErrStateInvalid)
	_, err = state.LoadJournal("abcdef0123")
	wantStateErr(t, err, ErrStateNotFound)
	wantStateErr(t, state.SaveJournal(OperationJournal{}), ErrStateInvalid)
	second := mutated(journalBase, func(j *OperationJournal) { j.ID, j.Phase = "abcdef0123", JournalApplying })
	noErr(t, state.SaveJournal(second))
	terminal := mutated(journalBase, func(j *OperationJournal) { j.ID, j.Phase = "1111111111", JournalCommitted })
	noErr(t, state.SaveJournal(terminal))
	rolled := mutated(journalBase, func(j *OperationJournal) { j.ID, j.Phase = "2222222222", JournalRolledBack })
	noErr(t, state.SaveJournal(rolled))
	journalDir := filepath.Join(dir, JournalsDirName)
	noErr(t, os.Mkdir(filepath.Join(journalDir, "dir.json"), 0o700))
	noErr(t, os.WriteFile(filepath.Join(journalDir, "ignore.txt"), nil, 0o600))
	oldRemove := stateRemove
	t.Cleanup(func() { stateRemove = oldRemove })
	stateRemove = func(string) error { return errors.New("remove") }
	_, err = state.RecoverJournals()
	wantErr(t, err)
	stateRemove = oldRemove
	pending, err := state.RecoverJournals()
	noErr(t, err)
	if len(pending) != 2 || pending[0].ID != journalBase.ID || pending[1].ID != second.ID {
		t.Fatalf("pending = %+v", pending)
	}
	_, err = state.LoadJournal(terminal.ID)
	wantStateErr(t, err, ErrStateNotFound)
	noErr(t, state.RemoveJournal(journalBase.ID))
	noErr(t, state.RemoveJournal(journalBase.ID))
	wantStateErr(t, state.RemoveJournal("bad"), ErrStateInvalid)
	corrupt := filepath.Join(journalDir, "3333333333.json")
	noErr(t, os.WriteFile(corrupt, []byte(`{`), 0o600))
	_, err = state.RecoverJournals()
	wantErr(t, err)
	noErr(t, os.WriteFile(corrupt, []byte(`{"schema_version":1,"id":"bad"}`), 0o600))
	_, err = state.RecoverJournals()
	wantErr(t, err)
	noErr(t, os.RemoveAll(journalDir))
	_, err = state.RecoverJournals()
	wantErr(t, err)
}
func TestAuditValidationAndAppend(t *testing.T) {
	noErr(t, auditBase.Validate())
	valid := mutated(auditBase, func(r *AuditRecord) { r.ErrorCode, r.ResourceID, r.Detail = "invalid_argument", "abcdef0123", "ok" })
	noErr(t, valid.Validate())
	for _, err := range []error{
		mutated(auditBase, func(r *AuditRecord) { r.SchemaVersion = 2 }).Validate(),
		mutated(auditBase, func(r *AuditRecord) { r.Timestamp = time.Time{} }).Validate(),
		mutated(auditBase, func(r *AuditRecord) { r.RequestID = "bad\x00" }).Validate(),
		mutated(auditBase, func(r *AuditRecord) { r.Operation = "" }).Validate(),
		mutated(auditBase, func(r *AuditRecord) { r.Outcome = "bad" }).Validate(),
		mutated(auditBase, func(r *AuditRecord) { r.ErrorCode, r.ResourceID = "bad", "bad id" }).Validate(),
		mutated(auditBase, func(r *AuditRecord) { r.Detail = strings.Repeat("a", MaxAuditDetailBytes+1) }).Validate(),
	} {
		wantStateErr(t, err, ErrStateInvalid)
	}
	redacted := RedactAuditDetail("https://user:pass@host token=abc password:secret\nline")
	if strings.Contains(redacted, "user") || strings.Contains(redacted, "abc") || strings.Contains(redacted, "secret") || strings.Contains(redacted, "\n") {
		t.Fatalf("redacted = %q", redacted)
	}
	if got := RedactAuditDetail(strings.Repeat("a", MaxAuditDetailBytes+10)); len(got) > MaxAuditDetailBytes {
		t.Fatalf("truncated = %d", len(got))
	}
	state, dir := openTestState(t, 1)
	first := mutated(auditBase, func(r *AuditRecord) { r.Timestamp = time.Time{}; r.Detail = "token=secret" })
	noErr(t, state.AppendAudit(first))
	auditPath := filepath.Join(dir, "audit.jsonl")
	firstData, err := os.ReadFile(auditPath)
	noErr(t, err)
	if strings.Contains(string(firstData), "secret") || !strings.HasSuffix(string(firstData), "\n") {
		t.Fatalf("audit = %q", firstData)
	}
	var decoded AuditRecord
	noErr(t, json.Unmarshal(firstData[:len(firstData)-1], &decoded))
	if decoded.SchemaVersion != HelperStateVersion || decoded.Timestamp.IsZero() {
		t.Fatalf("decoded = %+v", decoded)
	}
	second := mutated(auditBase, func(r *AuditRecord) { r.RequestID, r.Outcome = "req-2", AuditOutcomeFailure })
	noErr(t, state.AppendAudit(second))
	backup, err := os.ReadFile(auditPath + ".1")
	noErr(t, err)
	if !reflect.DeepEqual(backup, firstData) {
		t.Fatal("backup mismatch")
	}
	wantStateErr(t, state.AppendAudit(mutated(auditBase, func(r *AuditRecord) { r.Outcome = "bad" })), ErrStateInvalid)
	oversize := mutated(auditBase, func(r *AuditRecord) { r.Detail = strings.Repeat("<", MaxAuditDetailBytes) })
	wantStateErr(t, state.AppendAudit(oversize), ErrAuditTooLarge)
	dirState, dir := openTestState(t, 4096)
	auditDir := filepath.Join(dir, "audit.jsonl")
	noErr(t, os.Mkdir(auditDir, 0o700))
	wantErr(t, dirState.AppendAudit(auditBase))
	state, dir = openTestState(t, 1)
	noErr(t, state.AppendAudit(auditBase))
	backupDir := filepath.Join(dir, "audit.jsonl.1")
	noErr(t, os.Mkdir(backupDir, 0o700))
	noErr(t, os.WriteFile(filepath.Join(backupDir, "x"), nil, 0o600))
	wantErr(t, state.AppendAudit(auditBase))
	noErr(t, os.RemoveAll(backupDir))
	oldRename, oldMarshal := stateRename, stateMarshal
	t.Cleanup(func() { stateRename, stateMarshal = oldRename, oldMarshal })
	stateRename = func(string, string) error { return errors.New("rename") }
	wantErr(t, state.AppendAudit(auditBase))
	stateRename = oldRename
	stateMarshal = func(any) ([]byte, error) { return nil, errors.New("marshal") }
	wantErr(t, state.AppendAudit(auditBase))
	wantErr(t, writeStateJSON(filepath.Join(dir, "x.json"), struct{}{}))
}
func TestStateFileErrors(t *testing.T) {
	oldCreate, oldWrite, oldRename := stateCreateTemp, stateWriteFile, stateRename
	t.Cleanup(func() { stateCreateTemp, stateWriteFile, stateRename = oldCreate, oldWrite, oldRename })
	boom := errors.New("boom")
	path := filepath.Join(t.TempDir(), "file.json")
	stateCreateTemp = func(string, string) (*os.File, error) { return nil, boom }
	wantErr(t, writeStateFile(path, []byte("x")))
	stateCreateTemp = oldCreate
	stateWriteFile = func(string, []byte, os.FileMode) error { return boom }
	wantErr(t, writeStateFile(path, []byte("x")))
	stateWriteFile = oldWrite
	stateRename = func(string, string) error { return boom }
	wantErr(t, writeStateFile(path, []byte("x")))
}

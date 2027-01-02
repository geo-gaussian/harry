package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	testNow = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	own     = OwnershipRecord{ID: "0123456789", Kind: "jail", Name: "demo",
		OwnerUID: 1000, State: "active", CreatedAt: testNow, UpdatedAt: testNow}
	image = mutated(own, func(r *OwnershipRecord) {
		r.Kind, r.ID, r.Name = "image", "repo:tag", "repo:tag"
	})
	address = AddressLease{NetworkID: "0123456789", Address: "10.0.0.2", PrefixLen: 24,
		OwnerUID: 1000, ResourceKind: "jail", ResourceID: "abcdef0123", AllocatedAt: testNow}
	port = PortLease{HostIP: "0.0.0.0", HostPort: 8080, Protocol: "tcp", JailIP: "10.0.0.2",
		JailPort: 80, OwnerUID: 1000, JailID: "abcdef0123", AllocatedAt: testNow}
	journal = OperationJournal{ID: "0123456789", Operation: "jail.start", OwnerUID: 1000,
		ResourceID: "abcdef0123", Phase: JournalPending, StartedAt: testNow, UpdatedAt: testNow,
		Sentinels: JournalSentinels{
			Datasets: []string{"zroot/harry"}, Snapshots: []string{"zroot/harry@base"},
			Paths: []string{"/var/db/potter"}, Interfaces: []string{"epair0a"},
			Anchors: []string{"harry"}, Leases: []string{"ip-10.0.0.2"},
		}}
	audit = AuditRecord{SchemaVersion: HelperStateVersion, Timestamp: testNow, RequestID: "req-1",
		PeerUID: 1000, PeerGID: 4500, Operation: "jail.start", Outcome: AuditOutcomeSuccess}
)

func join(parts ...string) string { return filepath.Join(parts...) }
func checkErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("error = %v, want %v", err, target)
	}
}
func expect(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
func mutated[T any](base T, change func(*T)) T {
	change(&base)
	return base
}
func openState(t *testing.T, maxAudit int64) (*HelperState, string) {
	t.Helper()
	dir := t.TempDir()
	state, err := OpenHelperState(dir, join(dir, "audit.jsonl"), maxAudit)
	checkErr(t, err, nil)
	return state, dir
}

func TestHelperStateOpenAndLock(t *testing.T) {
	state, dir := openState(t, 4096)
	bad := func(path, audit string, max int64) {
		_, err := OpenHelperState(path, audit, max)
		expect(t, err != nil, "OpenHelperState accepted invalid state")
	}
	bad("relative", join(dir, "audit.jsonl"), 4096)
	missing := join(dir, "missing")
	bad(missing, join(missing, "audit.jsonl"), 4096)
	bad(dir, join(t.TempDir(), "audit.jsonl"), 4096)
	badState := t.TempDir()
	checkErr(t, os.WriteFile(join(badState, JournalsDirName), nil, 0o600), nil)
	bad(badState, join(badState, "audit.jsonl"), 4096)
	symlinkState := t.TempDir()
	checkErr(t, os.Symlink(t.TempDir(), join(symlinkState, JournalsDirName)), nil)
	bad(symlinkState, join(symlinkState, "audit.jsonl"), 4096)
	unlock, err := state.Lock(context.Background())
	checkErr(t, err, nil)
	_, err = state.Lock(context.Background())
	checkErr(t, err, ErrStateLocked)
	checkErr(t, unlock(), nil)
}

func TestHelperStateValidationAndStore(t *testing.T) {
	for _, record := range []interface{ Validate() error }{own, image, address, port, journal} {
		checkErr(t, record.Validate(), nil)
	}
	for _, err := range []error{
		mutated(own, func(r *OwnershipRecord) { r.Kind = "bad" }).Validate(),
		mutated(own, func(r *OwnershipRecord) { r.CreatedAt = time.Time{} }).Validate(),
		mutated(address, func(l *AddressLease) { l.NetworkID = "bad" }).Validate(),
		mutated(address, func(l *AddressLease) { l.Address, l.PrefixLen = "::1", 0 }).Validate(),
		mutated(port, func(l *PortLease) { l.HostIP, l.HostPort, l.Protocol = "::1", 0, "icmp" }).Validate(),
		mutated(port, func(l *PortLease) { l.JailID = "bad" }).Validate(),
		mutated(journal, func(j *OperationJournal) { j.ID, j.Operation = "bad", "Bad" }).Validate(),
		mutated(journal, func(j *OperationJournal) {
			j.StartedAt, j.UpdatedAt = time.Time{}, time.Time{}
		}).Validate(),
		mutated(journal, func(j *OperationJournal) { j.Sentinels.Paths = []string{""} }).Validate(),
	} {
		checkErr(t, err, ErrStateInvalid)
	}
	ownFile := OwnershipFile{SchemaVersion: HelperStateVersion, Records: []OwnershipRecord{own, image}}
	dupID := mutated(own, func(r *OwnershipRecord) { r.Name = "other" })
	for _, err := range []error{
		(OwnershipFile{}).Validate(),
		(OwnershipFile{SchemaVersion: 1, Records: []OwnershipRecord{{}}}).Validate(),
		(OwnershipFile{SchemaVersion: 1, Records: []OwnershipRecord{own, dupID}}).Validate(),
	} {
		checkErr(t, err, ErrStateInvalid)
	}
	leases := LeasesFile{SchemaVersion: HelperStateVersion,
		Addresses: []AddressLease{address}, Ports: []PortLease{port}}
	for _, err := range []error{
		(LeasesFile{}).Validate(),
		(LeasesFile{SchemaVersion: 1, Addresses: []AddressLease{{}}}).Validate(),
		(LeasesFile{SchemaVersion: 1, Ports: []PortLease{{}}}).Validate(),
		(LeasesFile{SchemaVersion: 1, Addresses: []AddressLease{address, address}}).Validate(),
		(LeasesFile{SchemaVersion: 1, Ports: []PortLease{port, port}}).Validate(),
	} {
		checkErr(t, err, ErrStateInvalid)
	}
	state, dir := openState(t, 4096)
	_, err := state.LoadOwnership()
	checkErr(t, err, nil)
	checkErr(t, state.SaveOwnership(ownFile), nil)
	_, err = state.LoadOwnership()
	checkErr(t, err, nil)
	checkErr(t, state.SaveOwnership(OwnershipFile{SchemaVersion: 1, Records: []OwnershipRecord{{}}}),
		ErrStateInvalid)
	path := join(dir, OwnershipFileName)
	for _, data := range []string{
		`{`, `{"schema_version":1,"unknown":true}`,
		`{"schema_version":1,"records":[]} {}`, `{"schema_version":2,"records":[]}`,
	} {
		checkErr(t, os.WriteFile(path, []byte(data), 0o600), nil)
		_, err := state.LoadOwnership()
		expect(t, err != nil, "LoadOwnership accepted %s", data)
	}
	checkErr(t, os.Remove(path), nil)
	checkErr(t, os.Mkdir(path, 0o700), nil)
	_, err = state.LoadOwnership()
	expect(t, err != nil, "LoadOwnership accepted directory")
	_, err = state.LoadLeases()
	checkErr(t, err, nil)
	checkErr(t, state.SaveLeases(leases), nil)
	_, err = state.LoadLeases()
	checkErr(t, err, nil)
	checkErr(t, state.SaveLeases(LeasesFile{Addresses: []AddressLease{{}}}), ErrStateInvalid)
}

func TestHelperStateJournals(t *testing.T) {
	state, dir := openState(t, 4096)
	checkErr(t, state.SaveJournal(journal), nil)
	_, err := state.LoadJournal(journal.ID)
	checkErr(t, err, nil)
	_, err = state.LoadJournal("bad")
	checkErr(t, err, ErrStateInvalid)
	_, err = state.LoadJournal("abcdef0123")
	checkErr(t, err, ErrStateNotFound)
	checkErr(t, state.SaveJournal(OperationJournal{}), ErrStateInvalid)
	second := mutated(journal, func(j *OperationJournal) { j.ID, j.Phase = "abcdef0123", JournalApplying })
	checkErr(t, state.SaveJournal(second), nil)
	terminal := mutated(journal, func(j *OperationJournal) { j.ID, j.Phase = "1111111111", JournalCommitted })
	checkErr(t, state.SaveJournal(terminal), nil)
	journalDir := join(dir, JournalsDirName)
	checkErr(t, os.Mkdir(join(journalDir, "dir.json"), 0o700), nil)
	checkErr(t, os.WriteFile(join(journalDir, "ignore.txt"), nil, 0o600), nil)
	oldRemove := stateRemove
	t.Cleanup(func() { stateRemove = oldRemove })
	stateRemove = func(string) error { return errors.New("remove") }
	_, err = state.RecoverJournals()
	expect(t, err != nil, "RecoverJournals ignored remove error")
	stateRemove = oldRemove
	pending, err := state.RecoverJournals()
	checkErr(t, err, nil)
	expect(t, len(pending) == 2 && pending[0].ID == journal.ID && pending[1].ID == second.ID,
		"pending = %+v", pending)
	_, err = state.LoadJournal(terminal.ID)
	checkErr(t, err, ErrStateNotFound)
	checkErr(t, state.RemoveJournal(journal.ID), nil)
	checkErr(t, state.RemoveJournal("bad"), ErrStateInvalid)
	corrupt := join(journalDir, "3333333333.json")
	checkErr(t, os.WriteFile(corrupt, []byte(`{`), 0o600), nil)
	_, err = state.RecoverJournals()
	expect(t, err != nil, "malformed journal accepted")
	checkErr(t, os.WriteFile(corrupt, []byte(`{"schema_version":1,"id":"bad"}`), 0o600), nil)
	_, err = state.RecoverJournals()
	expect(t, err != nil, "invalid journal accepted")
	checkErr(t, os.RemoveAll(journalDir), nil)
	_, err = state.RecoverJournals()
	expect(t, err != nil, "missing journal directory accepted")
}

func TestHelperStateAudit(t *testing.T) {
	for _, err := range []error{
		mutated(audit, func(r *AuditRecord) { r.SchemaVersion = 2 }).Validate(),
		mutated(audit, func(r *AuditRecord) { r.Timestamp = time.Time{} }).Validate(),
		mutated(audit, func(r *AuditRecord) { r.ErrorCode, r.ResourceID = "bad", "bad id" }).Validate(),
	} {
		checkErr(t, err, ErrStateInvalid)
	}
	redacted := RedactAuditDetail("https://user:pass@host token=abc password:secret\nline")
	expect(t, !strings.Contains(redacted, "user") && !strings.Contains(redacted, "abc") &&
		!strings.Contains(redacted, "secret") && !strings.Contains(redacted, "\n"),
		"redacted = %q", redacted)
	redacted = RedactAuditDetail(
		"env=SECRET=top Authorization: Bearer abc credential=xyz client_secret=abc")
	expect(t, !strings.Contains(redacted, "SECRET") && !strings.Contains(redacted, "top") &&
		!strings.Contains(redacted, "abc") && !strings.Contains(redacted, "xyz"),
		"credential redacted = %q", redacted)
	state, dir := openState(t, 1)
	first := mutated(audit, func(r *AuditRecord) { r.Timestamp = time.Time{}; r.Detail = "token=secret" })
	checkErr(t, state.AppendAudit(first), nil)
	auditPath := join(dir, "audit.jsonl")
	firstData, err := os.ReadFile(auditPath)
	checkErr(t, err, nil)
	expect(t, !strings.Contains(string(firstData), "secret") &&
		strings.HasSuffix(string(firstData), "\n"), "audit = %q", firstData)
	second := mutated(audit, func(r *AuditRecord) { r.RequestID, r.Outcome = "req-2", AuditOutcomeFailure })
	checkErr(t, state.AppendAudit(second), nil)
	_, err = os.ReadFile(auditPath + ".1")
	checkErr(t, err, nil)
	checkErr(t, state.AppendAudit(mutated(audit, func(r *AuditRecord) { r.Outcome = "bad" })), ErrStateInvalid)
	oversize := mutated(audit, func(r *AuditRecord) { r.Detail = strings.Repeat("<", MaxAuditDetailBytes+1) })
	checkErr(t, state.AppendAudit(oversize), ErrAuditTooLarge)
	dirState, dir := openState(t, 4096)
	auditDir := join(dir, "audit.jsonl")
	checkErr(t, os.Mkdir(auditDir, 0o700), nil)
	expect(t, dirState.AppendAudit(audit) != nil, "AppendAudit accepted directory log")
	state, dir = openState(t, 1)
	checkErr(t, state.AppendAudit(audit), nil)
	backupDir := join(dir, "audit.jsonl.1")
	checkErr(t, os.Mkdir(backupDir, 0o700), nil)
	checkErr(t, os.WriteFile(join(backupDir, "x"), nil, 0o600), nil)
	expect(t, state.AppendAudit(audit) != nil, "AppendAudit ignored backup remove error")
	checkErr(t, os.RemoveAll(backupDir), nil)
	oldRename, oldMarshal := stateRename, stateMarshal
	t.Cleanup(func() { stateRename, stateMarshal = oldRename, oldMarshal })
	stateRename = func(string, string) error { return errors.New("rename") }
	expect(t, state.AppendAudit(audit) != nil, "AppendAudit ignored rotate error")
	stateRename = oldRename
	stateMarshal = func(any) ([]byte, error) { return nil, errors.New("marshal") }
	expect(t, state.AppendAudit(audit) != nil, "AppendAudit ignored marshal error")
	expect(t, writeStateJSON(join(dir, "x.json"), struct{}{}) != nil, "writeStateJSON ignored marshal error")
}

func TestHelperStateFileErrors(t *testing.T) {
	oldCreate, oldWrite, oldRename := stateCreateTemp, stateWriteFile, stateRename
	t.Cleanup(func() { stateCreateTemp, stateWriteFile, stateRename = oldCreate, oldWrite, oldRename })
	boom := errors.New("boom")
	path := join(t.TempDir(), "file.json")
	stateCreateTemp = func(string, string) (*os.File, error) { return nil, boom }
	expect(t, writeStateFile(path, []byte("x")) != nil, "writeStateFile ignored create error")
	stateCreateTemp = oldCreate
	stateWriteFile = func(string, []byte, os.FileMode) error { return boom }
	expect(t, writeStateFile(path, []byte("x")) != nil, "writeStateFile ignored write error")
	stateWriteFile = oldWrite
	stateRename = func(string, string) error { return boom }
	expect(t, writeStateFile(path, []byte("x")) != nil, "writeStateFile ignored rename error")
}

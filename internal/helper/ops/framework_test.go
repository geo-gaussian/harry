package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func testFramework(t *testing.T) (*Framework, *helper.HelperState, string) {
	t.Helper()
	dir := t.TempDir()
	state, err := helper.OpenHelperState(dir, filepath.Join(dir, "audit.jsonl"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	framework, err := NewFramework(state, &helper.Policy{Version: helper.PolicyVersion})
	if err != nil {
		t.Fatal(err)
	}
	return framework, state, dir
}

func validRecord() helper.OwnershipRecord {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	return helper.OwnershipRecord{
		ID: "abcdef0123", Kind: "jail", Name: "demo", OwnerUID: 1000,
		State: "active", CreatedAt: now, UpdatedAt: now,
	}
}

func validAddressLease() helper.AddressLease {
	return helper.AddressLease{
		NetworkID: "abcdef0123", Address: "10.0.0.2", PrefixLen: 24, OwnerUID: 1000,
		ResourceKind: "jail", ResourceID: "jail-1",
		AllocatedAt: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC),
	}
}

func TestFrameworkConstructionAndSeams(t *testing.T) {
	if _, err := NewFramework(nil, &helper.Policy{Version: helper.PolicyVersion}); err == nil {
		t.Fatal("nil state accepted")
	}
	state, err := helper.OpenHelperState(t.TempDir(), filepath.Join(t.TempDir(), "wrong"), 1)
	_ = state
	if err == nil {
		t.Fatal("mismatched state paths accepted")
	}
	dir := t.TempDir()
	state, err = helper.OpenHelperState(dir, filepath.Join(dir, "audit.jsonl"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewFramework(state, nil); err == nil {
		t.Fatal("nil policy accepted")
	}
	if _, err := NewFramework(state, &helper.Policy{Version: helper.PolicyVersion + 1}); err == nil {
		t.Fatal("wrong policy version accepted")
	}
	framework, err := NewFramework(state, &helper.Policy{Version: helper.PolicyVersion})
	if err != nil {
		t.Fatal(err)
	}
	if framework.State() != state || framework.Policy() == nil || framework.Locks() == nil || framework.Now().IsZero() {
		t.Fatal("framework seams are incomplete")
	}
	if id, err := framework.NewID(); err != nil || len(id) != 10 {
		t.Fatalf("NewID() = %q, %v", id, err)
	}
	oldRandom := idRandom
	idRandom = iotest.ErrReader(errors.New("random"))
	if _, err := generateID(); err == nil {
		t.Fatal("generateID accepted random failure")
	}
	idRandom = oldRandom
	var nilFramework *Framework
	if err := nilFramework.WithStateLock(
		context.Background(), func(*helper.HelperState) error { return nil },
	); err == nil {
		t.Fatal("nil framework applied mutation")
	}
	if err := framework.WithStateLock(context.Background(), nil); err == nil {
		t.Fatal("nil state mutation accepted")
	}
	if err := framework.UpdateOwnership(context.Background(), nil); err == nil {
		t.Fatal("nil ownership mutation accepted")
	}
	if err := framework.UpdateLeases(context.Background(), nil); err == nil {
		t.Fatal("nil lease mutation accepted")
	}
	if err := framework.UpdateNetworks(context.Background(), nil); err == nil {
		t.Fatal("nil network mutation accepted")
	}
}

func TestFrameworkStateMutations(t *testing.T) {
	framework, _, dir := testFramework(t)
	called := false
	if err := framework.WithStateLock(context.Background(), func(state *helper.HelperState) error {
		called = state != nil
		return nil
	}); err != nil || !called {
		t.Fatalf("WithStateLock success = %v, called=%v", err, called)
	}
	boom := errors.New("mutation failed")
	if err := framework.WithStateLock(
		context.Background(), func(*helper.HelperState) error { return boom },
	); !errors.Is(err, boom) {
		t.Fatalf("WithStateLock mutation error = %v", err)
	}
	unlock, err := framework.State().Lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := framework.WithStateLock(context.Background(), func(*helper.HelperState) error { return nil }); err == nil {
		t.Fatal("WithStateLock ignored busy state lock")
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := framework.WithStateLock(
		canceled, func(*helper.HelperState) error { return nil },
	); !errors.Is(err, context.Canceled) {
		t.Fatalf("WithStateLock canceled = %v", err)
	}

	if err := framework.UpdateOwnership(context.Background(), func(file *helper.OwnershipFile) error {
		file.Records = append(file.Records, validRecord())
		return nil
	}); err != nil {
		t.Fatalf("UpdateOwnership success = %v", err)
	}
	file, err := framework.State().LoadOwnership()
	if err != nil || len(file.Records) != 1 {
		t.Fatalf("ownership after update = %+v, %v", file, err)
	}
	if err := framework.UpdateOwnership(
		context.Background(), func(*helper.OwnershipFile) error { return boom },
	); !errors.Is(err, boom) {
		t.Fatalf("UpdateOwnership mutation error = %v", err)
	}
	if err := framework.UpdateOwnership(context.Background(), func(file *helper.OwnershipFile) error {
		file.Records = append(file.Records, helper.OwnershipRecord{})
		return nil
	}); err == nil {
		t.Fatal("UpdateOwnership saved invalid records")
	}
	if err := os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := framework.UpdateOwnership(
		context.Background(), func(*helper.OwnershipFile) error { return nil },
	); err == nil {
		t.Fatal("UpdateOwnership ignored corrupt state")
	}

	if err := framework.UpdateLeases(context.Background(), func(file *helper.LeasesFile) error {
		file.Addresses = append(file.Addresses, validAddressLease())
		return nil
	}); err != nil {
		t.Fatalf("UpdateLeases success = %v", err)
	}
	leases, err := framework.State().LoadLeases()
	if err != nil || len(leases.Addresses) != 1 {
		t.Fatalf("leases after update = %+v, %v", leases, err)
	}
	if err := framework.UpdateLeases(
		context.Background(), func(*helper.LeasesFile) error { return boom },
	); !errors.Is(err, boom) {
		t.Fatalf("UpdateLeases mutation error = %v", err)
	}
	if err := framework.UpdateLeases(context.Background(), func(file *helper.LeasesFile) error {
		file.Addresses = append(file.Addresses, helper.AddressLease{})
		return nil
	}); err == nil {
		t.Fatal("UpdateLeases saved invalid leases")
	}
	if err := os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := framework.UpdateLeases(context.Background(), func(*helper.LeasesFile) error { return nil }); err == nil {
		t.Fatal("UpdateLeases ignored corrupt state")
	}
	if err := framework.UpdateNetworks(
		context.Background(), func(*helper.NetworksFile) error { return nil },
	); err != nil {
		t.Fatalf("UpdateNetworks success = %v", err)
	}
	if err := framework.UpdateNetworks(
		context.Background(), func(*helper.NetworksFile) error { return boom },
	); !errors.Is(err, boom) {
		t.Fatalf("UpdateNetworks mutation error = %v", err)
	}
	if err := framework.UpdateNetworks(context.Background(), func(file *helper.NetworksFile) error {
		file.Networks = []vnet.NetworkRecord{{ID: "bad"}}
		return nil
	}); err == nil {
		t.Fatal("UpdateNetworks saved invalid records")
	}
	if err := os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := framework.UpdateNetworks(
		context.Background(), func(*helper.NetworksFile) error { return nil },
	); err == nil {
		t.Fatal("UpdateNetworks ignored corrupt state")
	}
}

func TestFrameworkJournalHelpers(t *testing.T) {
	framework, _, _ := testFramework(t)
	fixed := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	framework.now = func() time.Time { return fixed }
	journal, err := framework.NewJournal(helper.PeerIdentity{UID: 1000}, "jail.start", "jail-1",
		helper.JournalSentinels{Datasets: []string{"zroot/harry/jails/demo"}})
	if err != nil || journal.Phase != helper.JournalPending || journal.OwnerUID != 1000 ||
		journal.UpdatedAt != fixed || journal.StartedAt != fixed || len(journal.ID) != 10 {
		t.Fatalf("NewJournal() = %+v, %v", journal, err)
	}
	framework.newID = func() (string, error) { return "", errors.New("id") }
	if _, err := framework.NewJournal(
		helper.PeerIdentity{}, "jail.start", "jail-1", helper.JournalSentinels{},
	); err == nil {
		t.Fatal("NewJournal ignored ID failure")
	}
	framework.newID = generateID
	if _, err := framework.NewJournal(helper.PeerIdentity{}, "bad", "jail-1", helper.JournalSentinels{}); err == nil {
		t.Fatal("NewJournal accepted invalid operation")
	}
	for _, phase := range []string{helper.JournalApplying, helper.JournalCommitted, helper.JournalRolledBack} {
		advanced, err := framework.AdvanceJournal(journal, phase)
		if err != nil || advanced.Phase != phase || advanced.UpdatedAt != fixed {
			t.Fatalf("AdvanceJournal(%s) = %+v, %v", phase, advanced, err)
		}
	}
	if _, err := framework.AdvanceJournal(journal, "pending"); err == nil {
		t.Fatal("AdvanceJournal accepted pending phase")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeInvalidArgument {
		t.Fatalf("AdvanceJournal phase error = %v", err)
	}
	bad := journal
	bad.ResourceID = ""
	if _, err := framework.AdvanceJournal(bad, helper.JournalApplying); err == nil {
		t.Fatal("AdvanceJournal accepted invalid journal")
	}
}

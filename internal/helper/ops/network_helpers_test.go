package ops

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func helperNetworkFixture(t *testing.T) (*Framework, string) {
	t.Helper()
	framework, _, dir := testFramework(t)
	framework.policy.Managed.NetworkCIDRs = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	return framework, dir
}

func helperNetworkRecord(id, name, subnet, gateway string) vnet.NetworkRecord {
	return vnet.NetworkRecord{
		ID: id, Name: name, Driver: vnet.DriverBridge, Subnet: subnet, Gateway: gateway,
		Bridge: "harry" + id[:8], OwnerUID: 1000, CreatedAt: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC),
	}
}

func TestBuildNetworkRecordValidation(t *testing.T) {
	framework, _ := helperNetworkFixture(t)
	framework.newID = func() (string, error) { return "abcdef0123", nil }
	call := &Call{Framework: framework, Peer: helper.PeerIdentity{UID: 1000}}
	record, ownership, err := buildNetworkRecord(call, helper.NetworkCreateParams{Name: "app"})
	if err != nil || record.ID != "abcdef0123" || record.Bridge != "harryabcdef01" ||
		record.Subnet != "10.0.0.0/24" || record.Gateway != "10.0.0.1" ||
		ownership.OwnerUID != 1000 || ownership.Name != "app" {
		t.Fatalf("buildNetworkRecord = %+v, %+v, %v", record, ownership, err)
	}
	if _, _, err := buildNetworkRecord(call, helper.NetworkCreateParams{Name: "bad", Subnet: "bad"}); err == nil ||
		!errors.Is(err, vnet.ErrInvalidNetwork) {
		t.Fatalf("invalid default subnet error = %v", err)
	}
	record, _, err = buildNetworkRecord(call, helper.NetworkCreateParams{
		Name: "explicit", Subnet: "10.50.0.0/24", Gateway: "10.50.0.2",
	})
	if err != nil || record.Gateway != "10.50.0.2" {
		t.Fatalf("explicit network = %+v, %v", record, err)
	}
	if _, _, err := buildNetworkRecord(call, helper.NetworkCreateParams{
		Name: "bad", Subnet: "10.50.0.0/24", Driver: "host",
	}); err == nil || !errors.Is(err, vnet.ErrUnsupportedOption) {
		t.Fatalf("invalid driver error = %v", err)
	}
	if _, _, err := buildNetworkRecord(call, helper.NetworkCreateParams{
		Name: "outside", Subnet: "192.168.1.0/24",
	}); err == nil || !errors.Is(err, vnet.ErrUnmanagedSubnet) {
		t.Fatalf("unmanaged subnet error = %v", err)
	}
	framework.newID = func() (string, error) { return "", errors.New("id") }
	if _, _, err := buildNetworkRecord(call, helper.NetworkCreateParams{Name: "id"}); err == nil {
		t.Fatal("id failure accepted")
	}
}

func TestVisibleNetworksAndLookupHelpers(t *testing.T) {
	framework, dir := helperNetworkFixture(t)
	first := helperNetworkRecord("abcdef0123", "app", "10.50.0.0/24", "10.50.0.1")
	second := helperNetworkRecord("1234567890", "db", "10.60.0.0/24", "10.60.0.1")
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{second, first},
	}); err != nil {
		t.Fatal(err)
	}
	owned := func(id, name string, owner uint32) helper.OwnershipRecord {
		return helper.OwnershipRecord{
			ID: id, Kind: "network", Name: name, OwnerUID: owner, State: "active",
			CreatedAt: first.CreatedAt, UpdatedAt: first.CreatedAt,
		}
	}
	ownership := helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
		Records: []helper.OwnershipRecord{
			owned(first.ID, first.Name, 1000), owned(second.ID, second.Name, 1000),
			owned("ffffffffff", "missing", 1000), validRecord(),
		},
	}
	if err := framework.State().SaveOwnership(ownership); err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		uid  uint32
		want int
	}{{1000, 2}, {0, 2}, {2000, 0}} {
		visible, err := visibleNetworks(&Call{
			Framework: framework, Peer: helper.PeerIdentity{UID: testCase.uid},
		})
		if err != nil || len(visible) != testCase.want {
			t.Fatalf("visible uid %d = %+v, %v", testCase.uid, visible, err)
		}
		if testCase.want == 2 && (visible[0].Name != "app" || visible[1].Name != "db") {
			t.Fatalf("visible order = %+v", visible)
		}
	}
	if index := findNetworkOwnership(&ownership, "db"); index != 1 {
		t.Fatalf("findNetworkOwnership = %d", index)
	}
	if index := findNetworkOwnership(&ownership, "nope"); index != -1 {
		t.Fatalf("findNetworkOwnership missing = %d", index)
	}
	if index := findNetworkByID([]vnet.NetworkRecord{first, second}, second.ID); index != 1 {
		t.Fatalf("findNetworkByID = %d", index)
	}
	if index := findNetworkByID([]vnet.NetworkRecord{first}, "missing"); index != -1 {
		t.Fatalf("findNetworkByID missing = %d", index)
	}
	if kept := removeNetworkByID([]vnet.NetworkRecord{first, second}, first.ID); len(kept) != 1 ||
		kept[0].ID != second.ID {
		t.Fatalf("removeNetworkByID = %+v", kept)
	}
	sentinels := networkSentinels(helperNetworkRecord("abcdef0123", "app", "10.50.0.0/24", "10.50.0.1"))
	if len(sentinels.Anchors) != 1 || len(sentinels.Interfaces) != 1 {
		t.Fatalf("external sentinels = %+v", sentinels)
	}
	internal := helperNetworkRecord("abcdef0123", "app", "10.50.0.0/24", "10.50.0.1")
	internal.Internal = true
	if got := networkSentinels(internal); len(got.Anchors) != 0 {
		t.Fatalf("internal sentinels = %+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := visibleNetworks(&Call{Framework: framework}); err == nil {
		t.Fatal("visibleNetworks ignored corrupt networks")
	}
	framework2, dir2 := helperNetworkFixture(t)
	if err := os.WriteFile(filepath.Join(dir2, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := visibleNetworks(&Call{Framework: framework2}); err == nil {
		t.Fatal("visibleNetworks ignored corrupt ownership")
	}
}

func TestNetworkJournalAndLockHelpers(t *testing.T) {
	ctx := context.Background()
	framework, dir := helperNetworkFixture(t)
	framework.newID = func() (string, error) { return "abcdef0123", nil }
	call := &Call{Framework: framework, Peer: helper.PeerIdentity{UID: 1000}}
	journal, err := startNetworkJournal(call, "network.create", "1234567890",
		helper.JournalSentinels{Interfaces: []string{"harry12345678"}})
	if err != nil || journal.Phase != helper.JournalApplying {
		t.Fatalf("startNetworkJournal = %+v, %v", journal, err)
	}
	closeNetworkJournal(call, journal, helper.JournalCommitted)
	if _, err := framework.State().LoadJournal(journal.ID); err == nil {
		t.Fatal("closed journal still exists")
	}
	framework.newID = func() (string, error) { return "", errors.New("id") }
	if _, err := startNetworkJournal(call, "network.create", "1234567890", helper.JournalSentinels{}); err == nil {
		t.Fatal("startNetworkJournal ignored id error")
	}
	framework.newID = func() (string, error) { return "abcdef0124", nil }
	if err := os.RemoveAll(filepath.Join(dir, helper.JournalsDirName)); err != nil {
		t.Fatal(err)
	}
	if _, err := startNetworkJournal(call, "network.create", "1234567890", helper.JournalSentinels{}); err == nil {
		t.Fatal("startNetworkJournal ignored save error")
	}
	if _, err := withNetworkLock(ctx, nil, []string{"all"}, nil); err == nil {
		t.Fatal("nil call lock accepted")
	}
	unlock, err := framework.Locks().Acquire(ctx, "network:all")
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := withNetworkLock(canceled, call, []string{"all"}, func() (any, error) {
		return nil, nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lock error = %v", err)
	}
	unlock()
	called := false
	if _, err := withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		called = true
		return "ok", nil
	}); err != nil || !called {
		t.Fatalf("locked callback = %v, called=%v", err, called)
	}
}

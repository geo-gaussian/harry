package helper

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/vnet"
)

func networkStateFixture(t *testing.T) (*HelperState, string) {
	t.Helper()
	dir := t.TempDir()
	state, err := OpenHelperState(dir, filepath.Join(dir, "audit.jsonl"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return state, dir
}

func networkRecordFixture(id, name, subnet, gateway string) vnet.NetworkRecord {
	return vnet.NetworkRecord{
		ID: id, Name: name, Driver: vnet.DriverBridge,
		Subnet: subnet, Gateway: gateway,
		Bridge: "harry" + id[:8], CreatedAt: time.Unix(1, 0).UTC(),
	}
}

func TestNetworksStateLoadSaveAndValidation(t *testing.T) {
	state, dir := networkStateFixture(t)
	empty, err := state.LoadNetworks()
	if err != nil || empty.SchemaVersion != NetworksSchemaVersion || len(empty.Networks) != 0 {
		t.Fatalf("empty networks = %+v, %v", empty, err)
	}
	first := networkRecordFixture("0123456789", "app", "10.50.0.0/24", "10.50.0.1")
	second := networkRecordFixture("abcdef0123", "db", "10.60.0.0/24", "10.60.0.1")
	file := NetworksFile{Networks: []vnet.NetworkRecord{first, second}}
	if err := state.SaveNetworks(file); err != nil {
		t.Fatalf("SaveNetworks error: %v", err)
	}
	loaded, err := state.LoadNetworks()
	if err != nil || len(loaded.Networks) != 2 || loaded.SchemaVersion != NetworksSchemaVersion {
		t.Fatalf("loaded networks = %+v, %v", loaded, err)
	}
	if err := (NetworksFile{SchemaVersion: 2}).Validate(); err == nil ||
		!errors.Is(err, ErrStateInvalid) {
		t.Fatalf("Validate schema error = %v", err)
	}
	cases := []struct {
		name string
		file NetworksFile
	}{
		{"invalid record", NetworksFile{Networks: []vnet.NetworkRecord{{ID: "bad"}}}},
		{"duplicate id", NetworksFile{Networks: []vnet.NetworkRecord{
			first, networkRecordFixture("0123456789", "other", "10.60.0.0/24", "10.60.0.1"),
		}}},
		{"duplicate name", NetworksFile{Networks: []vnet.NetworkRecord{
			first, networkRecordFixture("abcdef0123", "app", "10.60.0.0/24", "10.60.0.1"),
		}}},
		{"overlap", NetworksFile{Networks: []vnet.NetworkRecord{
			first, networkRecordFixture("abcdef0123", "db", "10.50.0.0/25", "10.50.0.1"),
		}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := state.SaveNetworks(testCase.file); err == nil || !errors.Is(err, ErrStateInvalid) {
				t.Fatalf("SaveNetworks error = %v", err)
			}
		})
	}
	if err := os.Remove(filepath.Join(dir, NetworksFileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, NetworksFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveNetworks(NetworksFile{}); err == nil {
		t.Fatal("SaveNetworks ignored write error")
	}
	corrupt, corruptDir := networkStateFixture(t)
	if err := os.WriteFile(filepath.Join(corruptDir, NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := corrupt.LoadNetworks(); err == nil || !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("LoadNetworks corrupt error = %v", err)
	}
}

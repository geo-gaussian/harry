package state

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func validNetwork() vnet.NetworkRecord {
	return vnet.NetworkRecord{
		ID: "a1b2c3d4e5", Name: "backend", Driver: vnet.DriverBridge,
		Subnet: "10.60.0.0/24", Gateway: "10.60.0.1", Bridge: "harry" + "a1b2c3d4",
		CreatedAt: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
	}
}

func validEndpoint() jail.NetworkEndpoint {
	return jail.NetworkEndpoint{
		NetworkID: "a1b2c3d4e5", NetworkName: "backend",
		EpairHost: "hv12345678a", EpairJail: "hv12345678b",
		IPAddress: "10.60.0.2", Aliases: []string{"web", "web.internal"},
	}
}

func validVNETJail() jail.Jail {
	record := validJail()
	record.NetworkMode = jail.NetworkModeVNET
	record.Networks = []jail.NetworkEndpoint{validEndpoint()}
	return record
}

func TestJailsV3ValidationAndNetworks(t *testing.T) {
	valid := validVNETJail()
	secondNetwork := validEndpoint()
	secondNetwork.NetworkID = "b1b2c3d4e5"
	secondNetwork.NetworkName = "frontend"
	secondNetwork.EpairHost = "hv87654321a"
	secondNetwork.EpairJail = "hv87654321b"
	secondNetwork.IPAddress = "10.61.0.2"
	twoNetworks := valid
	twoNetworks.Networks = []jail.NetworkEndpoint{validEndpoint(), secondNetwork}
	if err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{twoNetworks}}).validate(
		"/state/jails.json"); err != nil {
		t.Fatalf("two endpoints validate error = %v", err)
	}
	network := validNetwork()
	network.IPRange = "10.60.0.128/25"
	networkOnlyRange := validEndpoint()
	networkOnlyRange.IPAddress = "10.60.0.130"
	ranged := valid
	ranged.Networks = []jail.NetworkEndpoint{networkOnlyRange}
	file := JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{ranged}}
	if err := file.ValidateNetworks("/state/jails.json", []vnet.NetworkRecord{network}); err != nil {
		t.Fatalf("ranged ValidateNetworks error = %v", err)
	}
	outsideRange := valid
	outsideRange.Networks = []jail.NetworkEndpoint{validEndpoint()}
	if err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{outsideRange}}).ValidateNetworks(
		"/state/jails.json", []vnet.NetworkRecord{network}); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("outside range error = %v", err)
	}
	for _, address := range []string{"10.60.0.1", "10.60.0.0", "10.60.0.255", "10.61.0.2"} {
		endpoint := validEndpoint()
		endpoint.IPAddress = address
		record := valid
		record.Networks = []jail.NetworkEndpoint{endpoint}
		if err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{record}}).ValidateNetworks(
			"/state/jails.json", []vnet.NetworkRecord{validNetwork()}); !errors.Is(err, ErrStateCorrupt) {
			t.Errorf("address %s error = %v", address, err)
		}
	}
	for _, value := range []string{"10.60.0.10", "10.60.0.254"} {
		endpoint := validEndpoint()
		endpoint.IPAddress = value
		record := valid
		record.Networks = []jail.NetworkEndpoint{endpoint}
		if err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{record}}).ValidateNetworks(
			"/state/jails.json", []vnet.NetworkRecord{validNetwork()}); err != nil {
			t.Errorf("address %s error = %v", value, err)
		}
	}
	file = JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{valid}}
	cases := []struct {
		name     string
		networks []vnet.NetworkRecord
		mutate   func(*jail.Jail)
	}{
		{name: "success", networks: []vnet.NetworkRecord{validNetwork()}},
		{name: "invalid file", networks: []vnet.NetworkRecord{validNetwork()},
			mutate: func(j *jail.Jail) { j.ID = "bad" }},
		{name: "unknown network", networks: nil},
		{name: "name mismatch", networks: []vnet.NetworkRecord{validNetwork()},
			mutate: func(j *jail.Jail) { j.Networks[0].NetworkName = "other" }},
		{name: "invalid network", networks: []vnet.NetworkRecord{{ID: "a1b2c3d4e5", Name: "backend"}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			record := validVNETJail()
			if testCase.mutate != nil {
				testCase.mutate(&record)
			}
			err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{record}}).
				ValidateNetworks("/state/jails.json", testCase.networks)
			if testCase.name == "success" {
				if err != nil {
					t.Fatalf("ValidateNetworks error = %v", err)
				}
				return
			}
			if !errors.Is(err, ErrStateCorrupt) {
				t.Fatalf("ValidateNetworks error = %v, want ErrStateCorrupt", err)
			}
		})
	}
}

func TestJailsV3EndpointValidation(t *testing.T) {
	valid := validVNETJail()
	cases := []struct {
		name   string
		mutate func(*jail.Jail)
	}{
		{name: "missing endpoints", mutate: func(j *jail.Jail) { j.Networks = nil }},
		{name: "loopback with endpoints", mutate: func(j *jail.Jail) {
			j.NetworkMode = jail.NetworkLoopbackAlias
		}},
		{name: "invalid network id", mutate: func(j *jail.Jail) { j.Networks[0].NetworkID = "x" }},
		{name: "invalid network name", mutate: func(j *jail.Jail) { j.Networks[0].NetworkName = "-bad" }},
		{name: "unpaired epair", mutate: func(j *jail.Jail) { j.Networks[0].EpairJail = "hv12345678a" }},
		{name: "invalid epair", mutate: func(j *jail.Jail) { j.Networks[0].EpairHost = "hv12345678c" }},
		{name: "invalid address", mutate: func(j *jail.Jail) { j.Networks[0].IPAddress = "127.0.0.1" }},
		{name: "noncanonical address", mutate: func(j *jail.Jail) { j.Networks[0].IPAddress = "10.060.0.2" }},
		{name: "invalid alias", mutate: func(j *jail.Jail) { j.Networks[0].Aliases = []string{"-bad"} }},
		{name: "duplicate alias", mutate: func(j *jail.Jail) {
			j.Networks[0].Aliases = []string{"web", "web"}
		}},
		{name: "duplicate network", mutate: func(j *jail.Jail) {
			second := j.Networks[0]
			second.EpairHost, second.EpairJail = "hv87654321a", "hv87654321b"
			second.IPAddress = "10.60.0.3"
			j.Networks = append(j.Networks, second)
		}},
		{name: "duplicate address", mutate: func(j *jail.Jail) {
			second := j.Networks[0]
			second.NetworkID = "b1b2c3d4e5"
			second.EpairHost, second.EpairJail = "hv87654321a", "hv87654321b"
			j.Networks = append(j.Networks, second)
		}},
		{name: "duplicate epair", mutate: func(j *jail.Jail) {
			second := j.Networks[0]
			second.NetworkID = "b1b2c3d4e5"
			second.IPAddress = "10.60.0.3"
			j.Networks = append(j.Networks, second)
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			record := valid
			record.Networks = append([]jail.NetworkEndpoint(nil), valid.Networks...)
			testCase.mutate(&record)
			err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{record}}).
				validate("/state/jails.json")
			if !errors.Is(err, ErrStateCorrupt) {
				t.Fatalf("validate error = %v, want ErrStateCorrupt", err)
			}
		})
	}
}

func TestJailsSchemaMigrationFromV2(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	ctx := context.Background()
	legacy := `{"schema_version":2,"jails":[{"id":"a1b2c3d4e5","name":"legacy",` +
		`"state":"stopped","runtime_mode":"entry-point","network_mode":"loopback-alias",` +
		`"restart_policy":"no"}]}`
	path := writeStateFile(t, dir, JailsName, legacy)
	loaded, err := store.LoadJails(ctx)
	if err != nil {
		t.Fatalf("LoadJails v2: %v", err)
	}
	if loaded.SchemaVersion != JailsSchemaVersion || len(loaded.Jails) != 1 ||
		loaded.Jails[0].NetworkMode != jail.NetworkLoopbackAlias {
		t.Fatalf("v2 view = %+v", loaded)
	}
	if after, _ := os.ReadFile(path); string(after) != legacy {
		t.Fatal("LoadJails rewrote v2 file")
	}
	if err := MigrateJailsSchema(ctx, store); err != nil {
		t.Fatalf("MigrateJailsSchema: %v", err)
	}
	events := readMigrationEvents(t, dir)
	if len(events) != 1 || events[0].Detail["from_version"] != float64(2) ||
		events[0].Detail["to_version"] != float64(3) {
		t.Fatalf("v2 migration events = %+v", events)
	}
	if err := store.MigrateJailsSchema(ctx); err != nil {
		t.Fatalf("second MigrateJailsSchema: %v", err)
	}
	if events := readMigrationEvents(t, dir); len(events) != 1 {
		t.Fatalf("second migration events = %+v", events)
	}
}

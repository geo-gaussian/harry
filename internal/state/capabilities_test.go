package state

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestJailCapabilitiesSchemaValidationAndPersistence(t *testing.T) {
	ctx := context.Background()
	valid := validJail()
	valid.Capabilities = []jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVSem, jail.CapabilitySysVShm}
	if err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{valid}}).validate(
		"/state/jails.json"); err != nil {
		t.Fatalf("valid capabilities error = %v", err)
	}
	store := New(t.TempDir())
	if err := store.SaveJails(ctx, JailsFile{Jails: []jail.Jail{valid}}); err != nil {
		t.Fatalf("SaveJails capabilities = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(store.dir, JailsName))
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Jails []struct {
			Capabilities []string `json:"capabilities"`
		} `json:"jails"`
	}
	if err := json.Unmarshal(data, &raw); err != nil || len(raw.Jails) != 1 ||
		strings.Join(raw.Jails[0].Capabilities, ",") != "sysvmsg,sysvsem,sysvshm" {
		t.Fatalf("saved jails = %s, %v", data, err)
	}
	loaded, err := store.LoadJails(ctx)
	if err != nil || len(loaded.Jails) != 1 ||
		len(loaded.Jails[0].Capabilities) != 3 ||
		loaded.Jails[0].Capabilities[2] != jail.CapabilitySysVShm {
		t.Fatalf("loaded capabilities = %+v, %v", loaded, err)
	}
	without := validJail()
	without.Capabilities = nil
	emptyStore := New(t.TempDir())
	if err := emptyStore.SaveJails(ctx, JailsFile{Jails: []jail.Jail{without}}); err != nil {
		t.Fatal(err)
	}
	emptyData, err := os.ReadFile(filepath.Join(emptyStore.dir, JailsName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(emptyData), "capabilities") {
		t.Fatalf("empty capabilities were saved: %s", emptyData)
	}
	cases := [][]jail.Capability{
		{"sysvipc"},
		{jail.CapabilitySysVShm, jail.CapabilitySysVSem},
		{jail.CapabilitySysVShm, jail.CapabilitySysVShm},
		{"inherit"},
		{"allow.sysvipc"},
		{"sysvshm\x00"},
	}
	for _, capabilities := range cases {
		record := validJail()
		record.Capabilities = capabilities
		err := (JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{record}}).validate(
			"/state/jails.json")
		if !errors.Is(err, ErrStateCorrupt) || !strings.Contains(err.Error(), "capabilities are invalid") {
			t.Errorf("capabilities %v error = %v, want capability corruption", capabilities, err)
		}
	}
	dir := t.TempDir()
	before := `{"schema_version":3,"jails":[{"id":"a1b2c3d4e5","name":"demo","state":"stopped",` +
		`"runtime_mode":"entry-point","network_mode":"loopback-alias","restart_policy":"no",` +
		`"capabilities":["sysvshm"]}]}`
	if err := os.WriteFile(filepath.Join(dir, JailsName), []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	invalid := validJail()
	invalid.Capabilities = []jail.Capability{"sysvipc"}
	if err := New(dir).SaveJails(ctx, JailsFile{Jails: []jail.Jail{invalid}}); err == nil {
		t.Fatal("SaveJails accepted invalid capabilities")
	}
	if after, err := os.ReadFile(filepath.Join(dir, JailsName)); err != nil || string(after) != before {
		t.Fatalf("invalid file changed: %s, %v", after, err)
	}
	absentDir := t.TempDir()
	absent := `{"schema_version":3,"jails":[{"id":"a1b2c3d4e5","name":"demo","state":"stopped",` +
		`"runtime_mode":"entry-point","network_mode":"loopback-alias","restart_policy":"no"}]}`
	writeStateFile(t, absentDir, JailsName, absent)
	loaded, err = New(absentDir).LoadJails(ctx)
	if err != nil || len(loaded.Jails) != 1 || len(loaded.Jails[0].Capabilities) != 0 {
		t.Fatalf("v3 absent capabilities loaded = %+v, %v", loaded.Jails, err)
	}
}

func TestJailCapabilitiesV2MigrationDefaultsEmpty(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacy := `{"schema_version":2,"jails":[{"id":"a1b2c3d4e5","name":"legacy","state":"stopped",` +
		`"runtime_mode":"entry-point","network_mode":"loopback-alias","restart_policy":"no",` +
		`"capabilities":["sysvshm"]}]}`
	writeStateFile(t, dir, JailsName, legacy)
	store := New(dir)
	loaded, err := store.LoadJails(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Jails) != 1 || len(loaded.Jails[0].Capabilities) != 0 {
		t.Fatalf("v2 loaded capabilities = %+v", loaded.Jails)
	}
	if err := MigrateJailsSchema(ctx, store); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, JailsName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "capabilities") {
		t.Fatalf("migrated v2 capabilities persisted: %s", data)
	}
}

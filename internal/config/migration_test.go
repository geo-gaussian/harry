package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestLegacyConfigEnvironmentAndPathErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for key, replacement := range legacyConfigSettings {
		v := viper.New()
		v.Set(key, "legacy")
		_, err := Load(v)
		if err == nil || !strings.Contains(err.Error(), `legacy key "`+key+`"`) ||
			!strings.Contains(err.Error(), replacement) || !strings.Contains(err.Error(), MigrationGuide) {
			t.Errorf("Load(legacy %s) = %v", key, err)
		}
	}
	if err := validateLegacyEnvironment([]string{"PATH=/bin"}); err != nil {
		t.Fatalf("non-legacy environment = %v", err)
	}
	if err := validateLegacyEnvironment([]string{"HARRY_ZFS_POOL=p", "HARRY_DATA_DIR=/tmp"}); err == nil ||
		!strings.Contains(err.Error(), `legacy environment variable "HARRY_DATA_DIR"`) {
		t.Fatalf("legacy environment = %v", err)
	}
	v := viper.New()
	readConfigFile(t, v, "zfs:\n  enabled: true\n")
	if _, err := Load(v); err == nil || !strings.Contains(err.Error(), `legacy key "zfs.enabled"`) {
		t.Fatalf("legacy nested YAML = %v", err)
	}
	for _, legacy := range []string{"/var/db/harry", "/var/log/harry/state"} {
		if !isLegacyStatePath(legacy) {
			t.Errorf("isLegacyStatePath(%q) = false", legacy)
		}
	}
	if isLegacyStatePath(filepath.Join(home, "state")) {
		t.Fatal("current user path treated as legacy")
	}
	for key, value := range map[string]string{
		"paths.state": "/var/db/harry", "paths.log": "/var/log/harry/logs",
	} {
		if _, err := validateUserPath(key, value); err == nil || !strings.Contains(err.Error(), MigrationGuide) ||
			!strings.Contains(err.Error(), "legacy v0.2.0 path") {
			t.Errorf("validateUserPath(%s, %s) = %v", key, value, err)
		}
	}
	dir := filepath.Join(home, "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldOwner := pathOwnedByUser
	t.Cleanup(func() { pathOwnedByUser = oldOwner })
	pathOwnedByUser = func(os.FileInfo) bool { return false }
	if _, err := validateUserPath("paths.state", dir); err == nil ||
		!strings.Contains(err.Error(), "owned by the current user") {
		t.Fatalf("foreign owned path = %v", err)
	}
}

func TestInspectMigrationFindingsAndErrors(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "jails.json"), []byte(`{
  "schema_version": 2,
  "jails": [
    {"id": "a1b2c3d4e5", "name": "web", "network_mode": "loopback-alias"},
    {"id": "b1b2c3d4e5", "name": "db", "network_mode": "vnet"},
    {"id": "c1c2c3d4e5", "name": "", "network_mode": "loopback-alias"}
  ]
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "config.yaml")
	content := "data_dir: /tmp/legacy\npaths:\n  state: " + stateDir +
		"\n  log: /var/log/harry/logs\nnetwork:\n  jail:\n    interface: lo2\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	oldOwner := pathOwnedByUser
	t.Cleanup(func() { pathOwnedByUser = oldOwner })
	pathOwnedByUser = func(os.FileInfo) bool { return false }
	status, err := InspectMigration(configPath, stateDir, []string{
		"HARRY_ZFS_POOL=zroot", "PATH=/bin", "HARRY_DATA_DIR=/tmp",
	})
	if err != nil {
		t.Fatalf("InspectMigration = %v", err)
	}
	if strings.Join(status.LegacyKeys, ",") != "data_dir" ||
		strings.Join(status.LegacyEnvironment, ",") != "HARRY_DATA_DIR,HARRY_ZFS_POOL" ||
		strings.Join(status.LegacyLogPaths, ",") != "/var/log/harry/logs" ||
		strings.Join(status.LegacyInterfaces, ",") != "lo2" ||
		strings.Join(status.LoopbackJails, ",") != "c1c2c3d4e5,web" ||
		len(status.ManualSteps) != 5 || len(status.RootOwnedPaths) != 2 {
		t.Fatalf("status = %+v", status)
	}
	if status, err := InspectMigration("", filepath.Join(root, "empty-state"), nil); err != nil ||
		len(status.LoopbackJails) != 0 {
		t.Fatalf("missing state directory = %+v, %v", status, err)
	}
	legacyConfig := filepath.Join(root, "legacy-paths.yaml")
	if err := os.WriteFile(legacyConfig, []byte("paths:\n  state: /var/db/harry/state\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := InspectMigration(legacyConfig, "", nil); err != nil ||
		strings.Join(status.LegacyStatePaths, ",") != "/var/db/harry/state" {
		t.Fatalf("legacy state path = %+v, %v", status, err)
	}
	for _, path := range status.RootOwnedPaths {
		if path != configPath && path != stateDir {
			t.Fatalf("unexpected root-owned path %q", path)
		}
	}
	pathOwnedByUser = oldOwner
	if owners := inspectRootOwned(configPath); len(owners) != 0 {
		t.Fatalf("current owned path reported %v", owners)
	}
	if owners := inspectRootOwned(filepath.Join(root, "missing")); len(owners) != 0 {
		t.Fatalf("missing path reported %v", owners)
	}
	empty, err := InspectMigration("", "", nil)
	if err != nil || len(empty.LegacyKeys) != 0 || len(empty.RootOwnedPaths) != 0 ||
		len(empty.ManualSteps) != 5 {
		t.Fatalf("empty inspection = %+v, %v", empty, err)
	}
	missing, err := InspectMigration(filepath.Join(root, "missing.yaml"), "", nil)
	if err != nil || len(missing.LegacyKeys) != 0 {
		t.Fatalf("missing config = %+v, %v", missing, err)
	}
	if _, err := InspectMigration(root, "", nil); err == nil ||
		!strings.Contains(err.Error(), "reading configuration") {
		t.Fatalf("directory config = %v", err)
	}
	badConfig := filepath.Join(root, "bad.yaml")
	if err := os.WriteFile(badConfig, []byte("bad: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectMigration(badConfig, "", nil); err == nil ||
		!strings.Contains(err.Error(), "decoding configuration") {
		t.Fatalf("bad config = %v", err)
	}
	if err := os.WriteFile(badConfig, []byte("- item\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectMigration(badConfig, "", nil); err == nil ||
		!strings.Contains(err.Error(), "top-level mapping") {
		t.Fatalf("non-mapping config = %v", err)
	}
	emptyConfig := filepath.Join(root, "empty.yaml")
	if err := os.WriteFile(emptyConfig, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectMigration(emptyConfig, "", nil); err != nil {
		t.Fatalf("empty config = %v", err)
	}
	complexConfig := filepath.Join(root, "complex.yaml")
	if err := os.WriteFile(complexConfig, []byte("? [a, b]\n: value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectMigration(complexConfig, "", nil); err != nil {
		t.Fatalf("complex key config = %v", err)
	}
	brokenJails := filepath.Join(root, "broken-state")
	if err := os.Mkdir(brokenJails, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brokenJails, "jails.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := InspectMigration("", brokenJails, nil); err != nil || len(status.LoopbackJails) != 0 {
		t.Fatalf("broken jails status = %+v, %v", status, err)
	}
	if got := deduplicateValues(nil); len(got) != 0 {
		t.Fatalf("deduplicateValues(nil) = %v", got)
	}
	if got := deduplicateValues([]string{"a", "a", "b"}); strings.Join(got, ",") != "a,b" {
		t.Fatalf("deduplicateValues = %v", got)
	}
}

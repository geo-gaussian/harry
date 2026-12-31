package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MigrationGuide is the documented v0.2.0 to v0.3.0 migration guide.
const MigrationGuide = "docs/migration-v0.2-to-v0.3.md"

var legacyConfigSettings = map[string]string{
	"data_dir":                   "use paths.state for domain state and paths.log for logs",
	"log_dir":                    "use paths.log",
	"zfs.enabled":                "removed; ZFS is always required",
	"zfs.pool":                   "encode the pool in zfs.dataset",
	"stop.signal":                "removed; SIGTERM is fixed",
	"stop.timeout_seconds":       "use stop.timeout with a Go duration string",
	"templates.dir":              "removed",
	"templates.mirror":           "use images.mirror",
	"network.loopback_interface": "use network.jail.interface",
	"network.loopback_subnet":    "use network.jail.cidr",
	"network.external_interface": "use network.published-interface",
}

func legacyEnvironmentSettings() map[string]string {
	settings := make(map[string]string, len(legacyConfigSettings))
	for key, replacement := range legacyConfigSettings {
		name := "HARRY_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
		settings[name] = replacement
	}
	return settings
}

func legacyKeyError(key, replacement string) error {
	return fmt.Errorf("decoding configuration: legacy key %q is not supported: %s; see %s",
		key, replacement, MigrationGuide)
}

func legacyEnvironmentError(name, replacement string) error {
	return fmt.Errorf("decoding configuration: legacy environment variable %q is not supported: %s; see %s",
		name, replacement, MigrationGuide)
}

func validateLegacyEnvironment(environ []string) error {
	settings := legacyEnvironmentSettings()
	found := make([]string, 0)
	for _, entry := range environ {
		name, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, legacy := settings[name]; legacy {
				found = append(found, name)
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	sort.Strings(found)
	return legacyEnvironmentError(found[0], settings[found[0]])
}

func legacyPathError(key, value string) error {
	replacement := DefaultStatePath
	if key == "paths.log" {
		replacement = DefaultLogPath
	}
	return fmt.Errorf(
		"invalid configuration %s: legacy v0.2.0 path %q is not supported; "+
			"use a user-private path such as %s; see %s",
		key, value, replacement, MigrationGuide,
	)
}

func isLegacyStatePath(path string) bool {
	clean := filepath.Clean(path)
	for _, legacy := range []string{"/var/db/harry", "/var/log/harry"} {
		if clean == legacy || strings.HasPrefix(clean, legacy+"/") {
			return true
		}
	}
	return false
}

// MigrationStatus reports legacy v0.2.0 findings that require manual steps
// before Phase 4 helper setup or normal operation.
type MigrationStatus struct {
	LegacyKeys        []string `json:"legacy_keys,omitempty"`
	LegacyEnvironment []string `json:"legacy_environment,omitempty"`
	LegacyStatePaths  []string `json:"legacy_state_paths,omitempty"`
	LegacyLogPaths    []string `json:"legacy_log_paths,omitempty"`
	LoopbackJails     []string `json:"loopback_jails,omitempty"`
	RootOwnedPaths    []string `json:"root_owned_paths,omitempty"`
	LegacyAnchors     []string `json:"legacy_anchors,omitempty"`
	LegacyInterfaces  []string `json:"legacy_interfaces,omitempty"`
	ManualSteps       []string `json:"manual_steps,omitempty"`
}

// InspectMigration reports legacy configuration, environment, paths, root-owned
// files and loopback jail records without mutating state. Host anchors and
// interfaces cannot be probed here and are listed in ManualSteps.
func InspectMigration(
	configPath, stateDir string, environ []string,
) (MigrationStatus, error) {
	status := MigrationStatus{}
	settings := legacyEnvironmentSettings()
	environmentSeen := map[string]bool{}
	for _, entry := range environ {
		name, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, legacy := settings[name]; legacy {
				environmentSeen[name] = true
			}
		}
	}
	status.LegacyEnvironment = sortedKeys(environmentSeen)

	values := map[string]string{}
	if configPath != "" {
		data, err := os.ReadFile(configPath)
		if err != nil && !os.IsNotExist(err) {
			return status, fmt.Errorf("reading configuration %s: %w", configPath, err)
		}
		if err == nil {
			keys, err := inspectConfigYAML(data, values)
			if err != nil {
				return status, fmt.Errorf("configuration %s: %w", configPath, err)
			}
			status.LegacyKeys = keys
		}
		status.RootOwnedPaths = append(status.RootOwnedPaths,
			inspectRootOwned(configPath)...)
	}
	if value := values["paths.state"]; value != "" {
		if isLegacyStatePath(value) {
			status.LegacyStatePaths = append(status.LegacyStatePaths, value)
		}
		status.RootOwnedPaths = append(status.RootOwnedPaths, inspectRootOwned(value)...)
	}
	if value := values["paths.log"]; value != "" {
		if isLegacyStatePath(value) {
			status.LegacyLogPaths = append(status.LegacyLogPaths, value)
		}
		status.RootOwnedPaths = append(status.RootOwnedPaths, inspectRootOwned(value)...)
	}
	if value := values["network.jail.interface"]; value != "" {
		status.LegacyInterfaces = append(status.LegacyInterfaces, value)
	}
	if stateDir != "" {
		status.LoopbackJails = append(status.LoopbackJails, inspectLoopbackJails(stateDir)...)
		status.RootOwnedPaths = append(status.RootOwnedPaths, inspectRootOwned(stateDir)...)
	}
	sort.Strings(status.LegacyKeys)
	sort.Strings(status.RootOwnedPaths)
	status.RootOwnedPaths = deduplicateValues(status.RootOwnedPaths)
	status.ManualSteps = []string{
		"map v0.2.0 configuration keys and HARRY_* variables to the nested schema in " + MigrationGuide,
		"move state and log directories to user-private 0700 paths under ~/.harry",
		"export and recreate loopback-alias jails as VNET jails; legacy records are not converted",
		"back up and remove root-owned v0.2.0 state and log files",
		"inspect legacy pf anchors and loopback interfaces with pfctl -sA and ifconfig before helper setup",
	}
	return status, nil
}

func inspectConfigYAML(data []byte, values map[string]string) ([]string, error) {
	if strings.TrimSpace(string(data)) == "" {
		return nil, nil
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decoding configuration: %w", err)
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("decoding configuration: expected a top-level mapping")
	}
	legacy := map[string]bool{}
	collectConfigValues(document.Content[0], "", legacy, values)
	return sortedKeys(legacy), nil
}

func collectConfigValues(
	node *yaml.Node, prefix string, legacy map[string]bool, values map[string]string,
) {
	for index := 0; index+1 < len(node.Content); index += 2 {
		keyNode, valueNode := node.Content[index], node.Content[index+1]
		if keyNode.Kind != yaml.ScalarNode {
			continue
		}
		path := keyNode.Value
		if prefix != "" {
			path = prefix + "." + keyNode.Value
		}
		if _, ok := legacyConfigSettings[path]; ok {
			legacy[path] = true
		}
		if valueNode.Kind == yaml.MappingNode {
			collectConfigValues(valueNode, path, legacy, values)
			continue
		}
		if valueNode.Kind == yaml.ScalarNode {
			values[path] = valueNode.Value
		}
	}
}

func inspectLoopbackJails(stateDir string) []string {
	data, err := os.ReadFile(filepath.Join(stateDir, "jails.json"))
	if err != nil {
		return nil
	}
	var file struct {
		Jails []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			NetworkMode string `json:"network_mode"`
		} `json:"jails"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	jails := make([]string, 0)
	for _, record := range file.Jails {
		if record.NetworkMode == "loopback-alias" {
			name := record.Name
			if name == "" {
				name = record.ID
			}
			jails = append(jails, name)
		}
	}
	sort.Strings(jails)
	return jails
}

func inspectRootOwned(path string) []string {
	info, err := os.Lstat(path)
	if err != nil || pathOwnedByUser(info) {
		return nil
	}
	return []string{filepath.Clean(path)}
}

func sortedKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func deduplicateValues(values []string) []string {
	if len(values) == 0 {
		return values
	}
	result := values[:1]
	for _, value := range values[1:] {
		if value != result[len(result)-1] {
			result = append(result, value)
		}
	}
	return result
}

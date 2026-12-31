package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

var (
	datasetPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]*$`)
	interfacePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
)

var (
	loopbackPrefix    = netip.MustParsePrefix("127.0.0.0/8")
	linkLocalPrefix   = netip.MustParsePrefix("169.254.0.0/16")
	multicastPrefix   = netip.MustParsePrefix("224.0.0.0/4")
	unspecifiedPrefix = netip.MustParsePrefix("0.0.0.0/8")
)

type configField struct {
	children map[string]configField
}

var userConfigSchema = map[string]configField{
	"paths": {children: map[string]configField{
		"state": {},
		"log":   {},
	}},
	"zfs": {children: map[string]configField{
		"dataset": {},
	}},
	"network": {children: map[string]configField{
		"jail": {children: map[string]configField{
			"interface": {},
			"cidr":      {},
		}},
		"published-interface": {},
	}},
	"stop": {children: map[string]configField{
		"timeout": {},
	}},
	"images": {children: map[string]configField{
		"mirror": {},
	}},
}

var pathOwnedByUser = ownedByCurrentUser

func validateLegacyKeys(v *viper.Viper) error {
	keys := make([]string, 0, len(legacyConfigSettings))
	for key := range legacyConfigSettings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if v.IsSet(key) {
			return legacyKeyError(key, legacyConfigSettings[key])
		}
	}
	return nil
}

func validateConfigFile(path string) error {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading configuration %s: %w", path, err)
	}
	if err := validateConfigYAML(data); err != nil {
		return fmt.Errorf("configuration %s: %w", path, err)
	}
	return nil
}

func validateConfigYAML(data []byte) error {
	if strings.TrimSpace(string(data)) == "" {
		return nil
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("decoding configuration: %w", err)
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("decoding configuration: expected a top-level mapping")
	}
	return validateMapping(document.Content[0], userConfigSchema, "")
}

func validateMapping(node *yaml.Node, schema map[string]configField, prefix string) error {
	seen := make(map[string]bool)
	for index := 0; index+1 < len(node.Content); index += 2 {
		keyNode := node.Content[index]
		valueNode := node.Content[index+1]
		if keyNode.Kind != yaml.ScalarNode || keyNode.Tag != "!!str" {
			return fmt.Errorf("decoding configuration: mapping keys must be strings")
		}
		key := keyNode.Value
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if seen[key] {
			return fmt.Errorf("decoding configuration: duplicate key %q", path)
		}
		seen[key] = true
		if replacement, legacy := legacyConfigSettings[path]; legacy {
			return legacyKeyError(path, replacement)
		}
		field, ok := schema[key]
		if !ok {
			return fmt.Errorf("decoding configuration: unknown key %q; see %s",
				path, MigrationGuide)
		}
		if field.children == nil {
			if valueNode.Kind != yaml.ScalarNode || valueNode.Tag != "!!str" {
				return fmt.Errorf("decoding configuration: key %q must be a string", path)
			}
			continue
		}
		if valueNode.Kind != yaml.MappingNode {
			return fmt.Errorf("decoding configuration: key %q must be a mapping", path)
		}
		if err := validateMapping(valueNode, field.children, path); err != nil {
			return err
		}
	}
	return nil
}

func validateUserPath(key, value string) (string, error) {
	if value == "" || strings.TrimSpace(value) != value || hasControl(value) {
		return "", fmt.Errorf("invalid configuration %s: must be a non-empty path without control characters", key)
	}
	if hasParentSegment(value) {
		return "", fmt.Errorf("invalid configuration %s: must not contain parent directory components", key)
	}
	expanded, err := expandUserPath(value)
	if err != nil {
		return "", fmt.Errorf("invalid configuration %s: %w", key, err)
	}
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("invalid configuration %s: must be an absolute path", key)
	}
	if isLegacyStatePath(expanded) {
		return "", legacyPathError(key, expanded)
	}
	info, err := os.Lstat(expanded)
	if err != nil {
		if os.IsNotExist(err) {
			return expanded, nil
		}
		return "", fmt.Errorf("invalid configuration %s: %w", key, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("invalid configuration %s: must not be a symbolic link", key)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("invalid configuration %s: must be a directory", key)
	}
	if !pathOwnedByUser(info) {
		return "", fmt.Errorf("invalid configuration %s: path %s must be owned by the current user; see %s",
			key, expanded, MigrationGuide)
	}
	if info.Mode().Perm() != 0o700 {
		return "", fmt.Errorf("invalid configuration %s: permissions %04o are not private (expected 0700)",
			key, info.Mode().Perm())
	}
	return expanded, nil
}

func expandUserPath(value string) (string, error) {
	if value != "~" && !strings.HasPrefix(value, "~/") {
		return value, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding home directory: %w", err)
	}
	return expandWithHome(value, home), nil
}

func expandWithHome(value, home string) string {
	if value == "~" {
		return home
	}
	if strings.HasPrefix(value, "~/") {
		return filepath.Join(home, value[2:])
	}
	return value
}

func hasControl(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}
	return false
}

func hasParentSegment(value string) bool {
	for _, part := range strings.Split(filepath.ToSlash(value), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func validateDataset(value string) error {
	if value == "" || !datasetPattern.MatchString(value) {
		return fmt.Errorf("invalid configuration zfs.dataset: %q is not a valid dataset name", value)
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("invalid configuration zfs.dataset: %q is not a valid dataset name", value)
		}
	}
	return nil
}

func validateInterface(key, value string) error {
	if value == "" || len(value) > 15 || !interfacePattern.MatchString(value) {
		return fmt.Errorf("invalid configuration %s: %q is not a valid interface name", key, value)
	}
	return nil
}

func validateCIDR(value string) error {
	prefix, err := netip.ParsePrefix(value)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 8 || prefix.Bits() > 30 {
		return fmt.Errorf("invalid configuration network.jail.cidr: %q is not an IPv4 CIDR between /8 and /30", value)
	}
	if prefix.Overlaps(loopbackPrefix) || prefix.Overlaps(linkLocalPrefix) ||
		prefix.Overlaps(multicastPrefix) || prefix.Overlaps(unspecifiedPrefix) {
		return fmt.Errorf("invalid configuration network.jail.cidr: %q is a reserved address range", value)
	}
	return nil
}

func validateTimeout(value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("invalid configuration stop.timeout: %q must be a positive duration", value)
	}
	return duration, nil
}

func validateMirror(value string) error {
	if value == "" || strings.TrimSpace(value) != value || hasControl(value) {
		return fmt.Errorf("invalid configuration images.mirror: must be a non-empty HTTPS URL")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return fmt.Errorf("invalid configuration images.mirror: must be an absolute HTTPS URL without userinfo")
	}
	return nil
}

func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, DefaultConfigDir), nil
}

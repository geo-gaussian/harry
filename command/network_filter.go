package command

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type networkFilter struct {
	name, id, driver, labelKey, labelValue string
	hasLabel, hasLabelValue                bool
}

func parseNetworkFilter(value string) (networkFilter, error) {
	if value == "" {
		return networkFilter{}, nil
	}
	if strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
		return networkFilter{}, fmt.Errorf("network ls: invalid filter %q", value)
	}
	key, raw, ok := strings.Cut(value, "=")
	if !ok || key == "" || raw == "" {
		return networkFilter{}, fmt.Errorf("network ls: filter %q must be key=value", value)
	}
	filter := networkFilter{}
	switch key {
	case "name":
		filter.name = raw
	case "id":
		filter.id = raw
	case "driver":
		filter.driver = raw
	case "label":
		labelKey, labelValue, hasValue := strings.Cut(raw, "=")
		if labelKey == "" {
			return networkFilter{}, fmt.Errorf("network ls: label filter needs a key")
		}
		filter.hasLabel = true
		filter.labelKey = labelKey
		filter.labelValue = labelValue
		filter.hasLabelValue = hasValue
	default:
		return networkFilter{}, fmt.Errorf("network ls: unsupported filter %q", key)
	}
	return filter, nil
}
func (f networkFilter) matches(record networkOutputRecord) bool {
	if f.name != "" && record.Name != f.name {
		return false
	}
	if f.id != "" && record.ID != f.id {
		return false
	}
	if f.driver != "" && record.Driver != f.driver {
		return false
	}
	if f.hasLabel {
		value, ok := record.Labels[f.labelKey]
		if !ok || (f.hasLabelValue && value != f.labelValue) {
			return false
		}
	}
	return true
}
func filterNetworkOutputs(records []networkOutputRecord, filter networkFilter) []networkOutputRecord {
	filtered := make([]networkOutputRecord, 0, len(records))
	for _, record := range records {
		if filter.matches(record) {
			filtered = append(filtered, record)
		}
	}
	return filtered
}
func parseNetworkPruneFilter(value string) ([]helper.NetworkLabelFilter, error) {
	if value == "" {
		return nil, nil
	}
	key, raw, ok := strings.Cut(value, "=")
	if !ok || key != "label" || raw == "" || strings.TrimSpace(value) != value ||
		strings.ContainsFunc(value, unicode.IsControl) {
		return nil, fmt.Errorf("network prune: invalid filter %q", value)
	}
	labelKey, labelValue, hasValue := strings.Cut(raw, "=")
	if labelKey == "" || strings.TrimSpace(labelKey) != labelKey || len(labelKey) > 64 || len(labelValue) > 256 {
		return nil, fmt.Errorf("network prune: label filter needs a valid key")
	}
	return []helper.NetworkLabelFilter{{Key: labelKey, Value: labelValue, HasValue: hasValue}}, nil
}
func networkPruneTargets(records []vnet.NetworkRecord, filters []helper.NetworkLabelFilter) []vnet.NetworkRecord {
	targets := make([]vnet.NetworkRecord, 0, len(records))
	for _, record := range records {
		if record.Name == "harry" || len(record.Memberships) > 0 {
			continue
		}
		matched := true
		for _, filter := range filters {
			value, ok := record.Labels[filter.Key]
			if !ok || (filter.HasValue && value != filter.Value) {
				matched = false
				break
			}
		}
		if matched {
			targets = append(targets, record)
		}
	}
	return targets
}

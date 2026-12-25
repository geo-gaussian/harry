package command

import (
	"fmt"
	"strings"
	"unicode"
)

type volumeFilter struct {
	dangling      string
	name          string
	driver        string
	labelKey      string
	labelValue    string
	hasLabel      bool
	hasLabelValue bool
}

func parseVolumeFilter(value string) (volumeFilter, error) {
	if value == "" {
		return volumeFilter{}, nil
	}
	if strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
		return volumeFilter{}, fmt.Errorf("volume ls: invalid filter %q", value)
	}
	key, raw, ok := strings.Cut(value, "=")
	if !ok || key == "" || raw == "" {
		return volumeFilter{}, fmt.Errorf("volume ls: filter %q must be key=value", value)
	}
	filter := volumeFilter{}
	switch key {
	case "dangling":
		if raw != "true" && raw != "false" {
			return volumeFilter{}, fmt.Errorf("volume ls: invalid dangling filter %q", raw)
		}
		filter.dangling = raw
	case "name":
		filter.name = raw
	case "driver":
		filter.driver = raw
	case "label":
		labelKey, labelValue, hasValue := strings.Cut(raw, "=")
		if labelKey == "" {
			return volumeFilter{}, fmt.Errorf("volume ls: label filter needs a key")
		}
		filter.hasLabel = true
		filter.labelKey = labelKey
		filter.labelValue = labelValue
		filter.hasLabelValue = hasValue
	default:
		return volumeFilter{}, fmt.Errorf("volume ls: unsupported filter %q", key)
	}
	return filter, nil
}

func (f volumeFilter) matches(record volumeOutputRecord) bool {
	if f.dangling == "true" && record.InUse {
		return false
	}
	if f.dangling == "false" && !record.InUse {
		return false
	}
	if f.name != "" && record.Name != f.name {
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

func filterVolumeOutputs(records []volumeOutputRecord, filter volumeFilter) []volumeOutputRecord {
	filtered := make([]volumeOutputRecord, 0, len(records))
	for _, record := range records {
		if filter.matches(record) {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

package command

import (
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/format"
)

func imageListColumns(now time.Time) []format.Column {
	return []format.Column{
		{Header: "IDENTITY", Field: "", Format: imageIdentityCell},
		{Header: "DIGEST", Field: "digest", Format: shortDigestCell},
		{Header: "SIZE", Field: "size_bytes", Format: humanSizeCell},
		{Header: "AGE", Field: "created_at", Format: ageCell(now)},
	}
}

func historyColumns() []format.Column {
	return []format.Column{
		{Header: "LAYER", Field: "layer"},
		{Header: "INSTRUCTION", Field: "instruction"},
	}
}

func identityColumns() []format.Column {
	return []format.Column{{Header: "IDENTITY", Field: "identity"}}
}

func layerColumns() []format.Column {
	return []format.Column{{Header: "LAYER", Field: "layer"}}
}

func imageIdentityCell(row any) string {
	if identity := cellString(cellValue(row, "identity")); identity != "" {
		return identity
	}
	repository := cellString(cellValue(row, "repository"))
	tag := cellString(cellValue(row, "tag"))
	switch {
	case repository != "" && tag != "":
		return repository + ":" + tag
	case repository != "":
		return repository
	case tag != "":
		return tag
	default:
		return "-"
	}
}

func shortDigestCell(value any) string {
	digest := strings.TrimPrefix(cellString(value), "sha256:")
	if digest == "" {
		return "-"
	}
	if len(digest) > 12 {
		digest = digest[:12]
	}
	return "sha256:" + digest
}

func humanSizeCell(value any) string {
	size, ok := cellInteger(value)
	if !ok {
		return "-"
	}
	return humanSizeBytes(size)
}

func humanSizeBytes(size int64) string {
	if size < 1024 {
		return strconv.FormatInt(size, 10) + "B"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(size)
	unit := units[0]
	for _, candidate := range units {
		value /= 1024
		unit = candidate
		if value < 1024 {
			break
		}
	}
	return strconv.FormatFloat(value, 'f', 1, 64) + unit
}

func ageCell(now time.Time) func(any) string {
	return func(value any) string {
		created, err := time.Parse(time.RFC3339Nano, cellString(value))
		if err != nil || created.IsZero() {
			return "-"
		}
		return humanAge(now, created)
	}
}

func humanAge(now, created time.Time) string {
	age := now.Sub(created)
	if age < 0 {
		age = 0
	}
	switch {
	case age < time.Minute:
		return strconv.Itoa(int(age.Seconds())) + "s"
	case age < time.Hour:
		return strconv.Itoa(int(age.Minutes())) + "m"
	case age < 24*time.Hour:
		return strconv.Itoa(int(age.Hours())) + "h"
	case age < 365*24*time.Hour:
		return strconv.Itoa(int(age.Hours()/24)) + "d"
	default:
		return strconv.Itoa(int(age.Hours()/(24*365))) + "y"
	}
}

func imageHealthcheckCell(row any) string {
	config := cellValue(row, "config")
	if healthcheck := cellValue(config, "healthcheck"); healthcheck != nil {
		return healthcheckCell(healthcheck)
	}
	if cleared, ok := cellValue(config, "healthcheck_cleared").(bool); ok && cleared {
		return "NONE (cleared)"
	}
	return "-"
}

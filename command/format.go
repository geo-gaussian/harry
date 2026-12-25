package command

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry/internal/format"
)

func validateFormatValue(name, value string) error {
	if _, _, err := format.ParseFormat(value); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func renderStructured(w io.Writer, name, value string, columns []format.Column, records any) error {
	if err := format.New(columns).RenderSpec(w, value, records); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func renderQuiet(w io.Writer, name, value string, values []string, columns []format.Column, records any) error {
	mode, _, err := format.ParseFormat(value)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if mode == format.ModeTable {
		for _, field := range values {
			if _, err := fmt.Fprintln(w, field); err != nil {
				return fmt.Errorf("%s: writing formatted output: %w", name, err)
			}
		}
		return nil
	}
	return renderStructured(w, name, value, columns, records)
}

func jailListColumns() []format.Column {
	return []format.Column{
		{Header: "ID", Field: "id"},
		{Header: "NAME", Field: "name"},
		{Header: "IMAGE", Field: "image", Format: dashCell},
		{Header: "IP", Field: "address", Format: dashCell},
		{Header: "PORTS", Field: "ports", Format: portsCell},
		{Header: "STATUS", Field: "", Format: jailStatusCell},
		{Header: "RESOURCES", Field: "resources", Format: resourceCell},
		{Header: "APPLIED", Field: "applied_resources", Format: resourceCell},
	}
}

func idColumns() []format.Column {
	return []format.Column{{Header: "ID", Field: "id"}}
}

func cellValue(row any, key string) any {
	values, ok := row.(map[string]any)
	if !ok {
		return nil
	}
	return values[key]
}

func cellString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		return strconv.FormatBool(typed)
	default:
		return fmt.Sprint(typed)
	}
}

func dashCell(value any) string {
	text := cellString(value)
	if text == "" {
		return "-"
	}
	return text
}

func portsCell(value any) string {
	items, ok := value.([]any)
	if !ok || len(items) == 0 {
		return "-"
	}
	formatted := make([]string, 0, len(items))
	for _, item := range items {
		hostIP := cellString(cellValue(item, "host_ip"))
		hostPort := cellString(cellValue(item, "host_port"))
		jailPort := cellString(cellValue(item, "jail_port"))
		protocol := cellString(cellValue(item, "protocol"))
		if protocol == "" {
			protocol = "tcp"
		}
		host := hostPort
		if hostIP != "" && hostIP != "0.0.0.0" {
			host = hostIP + ":" + hostPort
		}
		formatted = append(formatted, host+"->"+jailPort+"/"+protocol)
	}
	return strings.Join(formatted, ",")
}

func jailStatusCell(row any) string {
	state := cellString(cellValue(row, "state"))
	if state == "" {
		return ""
	}
	if state == "exited" {
		if code, ok := cellInteger(cellValue(row, "exit_code")); ok {
			return fmt.Sprintf("exited (%d)", code)
		}
	}
	return state
}

func cellInteger(value any) (int64, bool) {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Int64()
		return parsed, err == nil
	case float64:
		return int64(typed), true
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	default:
		return 0, false
	}
}

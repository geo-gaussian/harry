package command

import (
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/format"
)

func nameColumns() []format.Column {
	return []format.Column{{Header: "NAME", Field: "name"}}
}

func volumeListColumns() []format.Column {
	return []format.Column{
		{Header: "NAME", Field: "name"},
		{Header: "DRIVER", Field: "driver", Format: dashCell},
		{Header: "MOUNTPOINT", Field: "mountpoint", Format: dashCell},
		{Header: "SIZE", Field: "size_bytes", Format: humanSizeCell},
		{Header: "IN USE", Field: "in_use", Format: yesNoCell},
	}
}

func volumeInspectColumns() []format.Column {
	return []format.Column{
		{Header: "NAME", Field: "name"},
		{Header: "ID", Field: "id", Format: dashCell},
		{Header: "DRIVER", Field: "driver", Format: dashCell},
		{Header: "DATASET", Field: "dataset", Format: dashCell},
		{Header: "MOUNTPOINT", Field: "mountpoint", Format: dashCell},
		{Header: "SIZE", Field: "size_bytes", Format: humanSizeCell},
		{Header: "ANONYMOUS", Field: "anonymous", Format: yesNoCell},
		{Header: "SCOPE", Field: "scope", Format: dashCell},
		{Header: "REFERENCES", Field: "references", Format: listCell},
		{Header: "CREATED", Field: "created_at", Format: dashCell},
	}
}

func yesNoCell(value any) string {
	if flag, ok := value.(bool); ok && flag {
		return "yes"
	}
	return "no"
}

func listCell(value any) string {
	items, ok := value.([]any)
	if !ok || len(items) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, cellString(item))
	}
	return strings.Join(parts, ",")
}

func mapCell(value any) string {
	entries, ok := value.(map[string]any)
	if !ok || len(entries) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+cellString(entries[key]))
	}
	return strings.Join(parts, ",")
}

func resourceCell(value any) string {
	entries, ok := value.(map[string]any)
	if !ok {
		return "-"
	}
	order := []string{"cpus", "cpuset_cpus", "memory", "memory_swap", "pids_limit"}
	parts := make([]string, 0, len(order))
	for _, key := range order {
		raw, present := entries[key]
		if !present || cellString(raw) == "" {
			continue
		}
		if key == "pids_limit" && cellString(raw) == "0" {
			continue
		}
		parts = append(parts, key+"="+cellString(raw))
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}

func commandCell(value any) string {
	entries, ok := value.(map[string]any)
	if !ok || len(entries) == 0 {
		return "-"
	}
	form := cellString(entries["form"])
	if args, ok := entries["args"].([]any); ok && len(args) > 0 {
		parts := make([]string, 0, len(args))
		for _, arg := range args {
			parts = append(parts, cellString(arg))
		}
		return strings.TrimSpace(form + " " + strings.Join(parts, " "))
	}
	if command := cellString(entries["command"]); command != "" {
		return strings.TrimSpace(form + " " + command)
	}
	return dashCell(form)
}

func healthcheckCell(value any) string {
	entries, ok := value.(map[string]any)
	if !ok || len(entries) == 0 {
		return "-"
	}
	command := commandCell(
		map[string]any{"form": entries["form"], "args": entries["args"], "command": entries["command"]},
	)
	parts := []string{command}
	for _, key := range []string{"interval", "timeout", "start_period", "retries"} {
		raw, present := entries[key]
		if !present {
			continue
		}
		text := cellString(raw)
		if text == "" {
			continue
		}
		parts = append(parts, key+"="+text)
	}
	return strings.Join(parts, " ")
}

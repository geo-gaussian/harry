package zfs

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// DiffEntry is one typed path change reported by zfs diff.
type DiffEntry struct {
	Path string
	Kind string
}

// DiffEntries returns typed changes between snapshot and clone dataset.
func (a *Adapter) DiffEntries(ctx context.Context, snapshot, dataset string) ([]DiffEntry, error) {
	output, err := a.run(ctx, "diff", "-H", snapshot, dataset)
	if err != nil {
		return nil, err
	}
	return parseDiffEntries(output)
}

// Diff returns raw paths changed between snapshot and clone dataset.
func (a *Adapter) Diff(ctx context.Context, snapshot, dataset string) ([]string, error) {
	entries, err := a.DiffEntries(ctx, snapshot, dataset)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	return paths, nil
}

func parseDiff(output []byte) ([]string, error) {
	entries, err := parseDiffEntries(output)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	return paths, nil
}

func parseDiffEntries(output []byte) ([]DiffEntry, error) {
	entries := make([]DiffEntry, 0)
	appendEntry := func(path, kind string) {
		entries = append(entries, DiffEntry{Path: path, Kind: kind})
	}
	for index, line := range strings.Split(string(output), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 || len(fields[0]) != 1 || !strings.ContainsRune("+-MR", rune(fields[0][0])) {
			return nil, fmt.Errorf("unexpected zfs diff line %d", index+1)
		}
		path, err := decodeDiffPath(fields[1])
		if err != nil {
			return nil, fmt.Errorf("zfs diff line %d: %w", index+1, err)
		}
		switch fields[0] {
		case "+":
			appendEntry(path, "added")
		case "-":
			appendEntry(path, "deleted")
		case "M":
			appendEntry(path, "changed")
		case "R":
			if len(fields) < 3 {
				return nil, fmt.Errorf("zfs diff line %d: rename is missing its destination", index+1)
			}
			destination, err := decodeDiffPath(fields[2])
			if err != nil {
				return nil, fmt.Errorf("zfs diff line %d: %w", index+1, err)
			}
			appendEntry(path, "deleted")
			appendEntry(destination, "added")
		}
	}
	return entries, nil
}

func decodeDiffPath(value string) (string, error) {
	if !strings.ContainsRune(value, '\\') {
		return value, nil
	}
	decoded := make([]byte, 0, len(value))
	for index := 0; index < len(value); index++ {
		if value[index] != '\\' {
			decoded = append(decoded, value[index])
			continue
		}
		if index+4 >= len(value) {
			return "", fmt.Errorf("truncated path escape in %q", value)
		}
		octal, err := strconv.ParseUint(value[index+1:index+5], 8, 8)
		if err != nil {
			return "", fmt.Errorf("invalid path escape in %q", value)
		}
		decoded = append(decoded, byte(octal))
		index += 4
	}
	return string(decoded), nil
}

package jailimage

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// Diff reports added, changed and deleted paths relative to the jail's image
// snapshot without mutating the jail.
func (o *Operations) Diff(ctx context.Context, jailID string) ([]DiffEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	record, err := o.loadJail(ctx, jailID)
	if err != nil {
		return nil, err
	}
	base, err := o.resolveBase(ctx, record)
	if err != nil {
		return nil, err
	}
	mountpoint, err := o.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return nil, fmt.Errorf("reading mountpoint of %s: %w", record.Dataset, err)
	}
	if !usableMountpoint(mountpoint) {
		return nil, fmt.Errorf("%w: jail dataset %s has unusable mountpoint %q",
			ErrSourceUnavailable, record.Dataset, mountpoint)
	}
	return o.diffAgainstBase(ctx, record, base, mountpoint)
}

func (o *Operations) diffAgainstBase(ctx context.Context, record jail.Jail,
	base jail.Image, mountpoint string) ([]DiffEntry, error) {
	raw, err := o.datasets.DiffEntries(ctx, base.Dataset+"@"+base.Snapshot, record.Dataset)
	if err != nil {
		if errors.Is(err, zfs.ErrNotFound) {
			return nil, fmt.Errorf("%w: parent snapshot %s@%s is unavailable: %v",
				ErrSourceUnavailable, base.Dataset, base.Snapshot, err)
		}
		return nil, fmt.Errorf("diffing %s against %s@%s: %w", record.Dataset, base.Dataset, base.Snapshot, err)
	}
	entries := make([]DiffEntry, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, change := range raw {
		relative, err := relativeJailPath(mountpoint, change.Path)
		if err != nil {
			return nil, err
		}
		if relative == "" || excludedJailPath(relative, record.Mounts) {
			continue
		}
		kind, err := normalizeDiffKind(change.Kind)
		if err != nil {
			return nil, err
		}
		key := relative + "\x00" + kind
		if seen[key] {
			continue
		}
		seen[key] = true
		entries = append(entries, DiffEntry{Path: relative, Kind: kind})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Path != entries[j].Path {
			return entries[i].Path < entries[j].Path
		}
		return entries[i].Kind < entries[j].Kind
	})
	return entries, nil
}

func normalizeDiffKind(kind string) (string, error) {
	switch kind {
	case DiffAdded, DiffChanged, DiffDeleted:
		return kind, nil
	default:
		return "", fmt.Errorf("%w: unknown diff kind %q", ErrSourceUnavailable, kind)
	}
}

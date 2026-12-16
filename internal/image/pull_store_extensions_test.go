package image

import (
	"context"

	"github.com/geo-gaussian/harry-potter/internal/state"
)

func (f *fakePullStore) LoadBuilds(context.Context) (state.BuildsFile, error) {
	return state.BuildsFile{SchemaVersion: state.BuildsSchemaVersion}, nil
}

func (f *fakePullStore) SaveBuilds(context.Context, state.BuildsFile) error { return nil }

func (f *fakePullZFS) SnapshotExists(context.Context, string, string) (bool, error) {
	return false, nil
}

func (f *fakePullZFS) ListSnapshots(context.Context, string) ([]string, error) { return nil, nil }

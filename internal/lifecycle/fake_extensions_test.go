package lifecycle

import (
	"context"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func (f *fakeRunStore) LoadBuilds(context.Context) (state.BuildsFile, error) {
	if f.loadBuildsErr != nil {
		return state.BuildsFile{}, f.loadBuildsErr
	}
	return state.BuildsFile{
		SchemaVersion: state.BuildsSchemaVersion,
		Builds:        append([]jail.BuildRecord(nil), f.builds.Builds...),
	}, nil
}

func (f *fakeRunStore) SaveBuilds(_ context.Context, file state.BuildsFile) error {
	f.buildsSaves++
	if f.saveBuildsErr != nil {
		return f.saveBuildsErr
	}
	file.SchemaVersion = state.BuildsSchemaVersion
	f.savedBuilds = file
	f.builds = file
	return nil
}

func (f *fakeRunZFS) SnapshotExists(ctx context.Context, dataset, snapshot string) (bool, error) {
	if f.snapshotExists != nil {
		return f.snapshotExists(ctx, dataset, snapshot)
	}
	return false, nil
}

func (f *fakeRunZFS) ListSnapshots(ctx context.Context, dataset string) ([]string, error) {
	if f.listSnapshots != nil {
		return f.listSnapshots(ctx, dataset)
	}
	return nil, nil
}

type fakeRunRedirects struct {
	applyErr  error
	removeErr error
	applied   []network.Redirect
	jailIDs   []string
	applies   int
	removes   int
}

func (f *fakeRunRedirects) ApplyRedirects(_ context.Context, jailID string, redirects []network.Redirect) (network.Report, error) {
	f.applies++
	f.jailIDs = append(f.jailIDs, jailID)
	f.applied = append([]network.Redirect(nil), redirects...)
	return network.Report{Interface: "em0"}, f.applyErr
}

func (f *fakeRunRedirects) RemoveRedirects(_ context.Context, jailID string) error {
	f.removes++
	f.jailIDs = append(f.jailIDs, jailID)
	return f.removeErr
}

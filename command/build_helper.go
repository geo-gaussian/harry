package command

import (
	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/state"
)

var (
	newBuildWorkspaceClient = helper.NewBuildClient
	newBuildJailClient      = helper.NewBuildJailClient
)

func newHelperBuildEngine(cfg *config.Config) (*build.Engine, error) {
	client, err := newHelperClient()
	if err != nil {
		return nil, err
	}
	datasets, err := newLifecycleZFSClient(client)
	if err != nil {
		return nil, err
	}
	workspace, err := newBuildWorkspaceClient(client)
	if err != nil {
		return nil, err
	}
	session, err := newBuildJailClient(client)
	if err != nil {
		return nil, err
	}
	store := state.New(cfg.DataDir)
	return build.NewEngine(store, datasets, nil, session).
		WithWorkspace(workspace).
		WithApply(workspace), nil
}

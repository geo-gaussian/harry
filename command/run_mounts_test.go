package command

import (
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
)

func TestRunAndCreatePassVolumeFlags(t *testing.T) {
	resetRun(t)
	runStub := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return runStub, lifecycle.RunOptions{}, nil }
	_ = runCommand.Flags().Set("detach", "true")
	_ = runCommand.Flags().Set("volume", "data:/data")
	_ = runCommand.Flags().Set("volumes-from", "source")
	err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"})
	if err != nil || strings.Join(runStub.options.Volumes, ",") != "data:/data" ||
		strings.Join(runStub.options.VolumesFrom, ",") != "source" {
		t.Fatalf("runJail err=%v options=%+v", err, runStub.options)
	}

	resetLifecycle(t)
	createStub := &stubCreateService{record: jail.Jail{ID: "a1b2c3d4e5", Name: "demo"}}
	createFactory = func() (createService, lifecycle.RunOptions, error) {
		return createStub, lifecycle.RunOptions{DatasetRoot: "zroot/harry"}, nil
	}
	_ = createCommand.Flags().Set("volume", "data:/data")
	_ = createCommand.Flags().Set("volumes-from", "source")
	err = runCreate(createCommand, []string{"freebsd:14.5-RELEASE"})
	if err != nil || strings.Join(createStub.options.Volumes, ",") != "data:/data" ||
		strings.Join(createStub.options.VolumesFrom, ",") != "source" {
		t.Fatalf("runCreate err=%v options=%+v", err, createStub.options)
	}
}

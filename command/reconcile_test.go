package command

import (
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/viper"
)

func TestWithBuildReconcileConfiguresCleanup(t *testing.T) {
	hostRunner := runner.NewFake()
	reconciler := lifecycle.NewReconciler(
		jail.New(hostRunner),
		zfs.New(hostRunner),
		state.New(t.TempDir()),
	)
	if got := withBuildReconcile(reconciler, hostRunner, config.Default()); got != reconciler {
		t.Fatal("withBuildReconcile returned a different reconciler")
	}
}

func TestReconcileFactoryBuildsAService(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	service, err := reconcileFactory()
	if err != nil {
		t.Fatalf("reconcileFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("reconcileFactory returned a nil service")
	}
}

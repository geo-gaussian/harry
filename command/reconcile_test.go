package command

import (
	"context"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/image"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
)

type stubReconciler struct {
	records []jail.Jail
	err     error
	calls   int
}

func (s *stubReconciler) Reconcile(context.Context) ([]jail.Jail, error) {
	s.calls++
	return append([]jail.Jail(nil), s.records...), s.err
}

func TestRunReconcilesBeforeAndAfterRunning(t *testing.T) {
	resetRun(t)
	reconciler := &stubReconciler{}
	reconcileFactory = func() (reconcileService, error) { return reconciler, nil }
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	if reconciler.calls != 2 || service.calls != 1 {
		t.Errorf("reconcile calls=%d run calls=%d, want 2 and 1", reconciler.calls, service.calls)
	}
}

func TestRunReportsReconcileFailure(t *testing.T) {
	resetRun(t)
	boom := errors.New("reconcile")
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{err: boom}, nil }
	service := &stubRunService{}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runJail error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("run calls = %d, want 0", service.calls)
	}
}

func TestRunReportsPostRunReconcileFailure(t *testing.T) {
	resetRun(t)
	boom := errors.New("post-run reconcile")
	reconciler := &sequenceReconciler{failAt: 2, err: boom}
	reconcileFactory = func() (reconcileService, error) { return reconciler, nil }
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runJail error = %v, want boom", err)
	}
	if reconciler.calls != 2 || service.calls != 1 {
		t.Errorf("reconcile calls=%d run calls=%d, want 2 and 1", reconciler.calls, service.calls)
	}
}

type sequenceReconciler struct {
	calls  int
	failAt int
	err    error
}

func (s *sequenceReconciler) Reconcile(context.Context) ([]jail.Jail, error) {
	s.calls++
	if s.calls == s.failAt {
		return nil, s.err
	}
	return nil, nil
}

func TestRunReportsReconcileFactoryFailure(t *testing.T) {
	resetRun(t)
	boom := errors.New("factory")
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	service := &stubRunService{}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runJail error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("run calls = %d, want 0", service.calls)
	}
}

func TestPullReconcilesBeforePulling(t *testing.T) {
	resetPull(t)
	reconciler := &stubReconciler{}
	reconcileFactory = func() (reconcileService, error) { return reconciler, nil }
	service := &stubPullService{record: jail.Image{Identity: "freebsd:14.5-RELEASE", Dataset: "zroot/azkaban/potions/freebsd"}}
	pullFactory = func() (pullService, image.PullOptions, error) { return service, image.PullOptions{}, nil }

	if err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runPull error: %v", err)
	}
	if reconciler.calls != 1 || service.calls != 1 {
		t.Errorf("reconcile calls=%d pull calls=%d", reconciler.calls, service.calls)
	}
}

func TestPullReportsReconcileFailure(t *testing.T) {
	resetPull(t)
	boom := errors.New("reconcile")
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{err: boom}, nil }
	service := &stubPullService{}
	pullFactory = func() (pullService, image.PullOptions, error) { return service, image.PullOptions{}, nil }

	if err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runPull error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("pull calls = %d, want 0", service.calls)
	}
}

func TestPullReportsReconcileFactoryFailure(t *testing.T) {
	resetPull(t)
	boom := errors.New("factory")
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	service := &stubPullService{}
	pullFactory = func() (pullService, image.PullOptions, error) { return service, image.PullOptions{}, nil }

	if err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runPull error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("pull calls = %d, want 0", service.calls)
	}
}

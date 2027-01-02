package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
)

type helperSeamJail struct {
	*scriptedJail
	owns         bool
	ownsScript   bool
	removeErr    error
	removeCalls  []string
	attachCode   int
	attachErr    error
	attachCalls  int
	topResult    runner.Result
	topErr       error
	topCall      int
	pauseErr     error
	unpauseErr   error
	pauseCalls   int
	unpauseCalls int
}

func newHelperSeamJail() *helperSeamJail {
	return &helperSeamJail{scriptedJail: newScriptedJail(), owns: true}
}

func (h *helperSeamJail) OwnsJailConfig() bool { return h.owns }
func (h *helperSeamJail) OwnsJailStartScript(mode jail.NetworkMode) bool {
	return h.ownsScript && mode == jail.NetworkModeVNET
}

func (h *helperSeamJail) Remove(_ context.Context, ref string) error {
	h.removeCalls = append(h.removeCalls, ref)
	return h.removeErr
}

func (h *helperSeamJail) AttachShell(
	_ context.Context, _ string, _ bool, _ io.Reader, _, _ io.Writer,
) (int, error) {
	h.attachCalls++
	return h.attachCode, h.attachErr
}

func (h *helperSeamJail) Top(
	_ context.Context, _ string, _ []string, _ io.Writer,
) (runner.Result, error) {
	h.topCall++
	return h.topResult, h.topErr
}

func (h *helperSeamJail) Pause(context.Context, string) error {
	h.pauseCalls++
	return h.pauseErr
}

func (h *helperSeamJail) Unpause(context.Context, string) error {
	h.unpauseCalls++
	return h.unpauseErr
}

func TestHelperOwnedJailFilesAndRemove(t *testing.T) {
	seam := newHelperSeamJail()
	writes := 0
	runnerService := &Runner{
		jails: seam,
		writeFile: func(string, []byte, os.FileMode) error {
			writes++
			return nil
		},
	}
	if err := runnerService.writeJailFiles(context.Background(), runPlan{
		record: jail.Jail{Name: "demo"},
	}); err != nil || writes != 0 {
		t.Fatalf("helper-owned writeJailFiles = %v writes=%d", err, writes)
	}
	if err := runnerService.removeConfig(jail.Jail{ConfigPath: "/unused"}); err != nil {
		t.Fatalf("helper-owned removeConfig = %v", err)
	}
	remove := &RemoveService{jails: seam}
	if err := remove.removeJail(context.Background(), jail.Jail{Name: "demo"}); err != nil ||
		len(seam.removeCalls) != 1 {
		t.Fatalf("helper-owned removeJail = %v calls=%v", err, seam.removeCalls)
	}
	seam.removeErr = jail.ErrNotFound
	if err := remove.removeJail(context.Background(), jail.Jail{Name: "demo"}); err != nil {
		t.Fatalf("helper-owned missing removeJail = %v", err)
	}
	boom := errors.New("boom")
	seam.removeErr = boom
	if err := remove.removeJail(context.Background(), jail.Jail{Name: "demo"}); !errors.Is(err, boom) {
		t.Fatalf("helper-owned removeJail error = %v", err)
	}
}

func TestHelperStartScriptOwnership(t *testing.T) {
	seam := &helperSeamJail{scriptedJail: newScriptedJail()}
	service := &Runner{jails: seam}
	if service.ownsStartScript(jail.NetworkModeVNET) {
		t.Fatal("helper seam unexpectedly owns start scripts")
	}
	seam.ownsScript = true
	if !service.ownsStartScript(jail.NetworkModeVNET) ||
		service.ownsStartScript(jail.NetworkLoopbackAlias) {
		t.Fatal("helper seam start-script ownership is not VNET-scoped")
	}
	service.jails = newScriptedJail()
	if service.ownsStartScript(jail.NetworkModeVNET) {
		t.Fatal("legacy jail manager owns helper start scripts")
	}
}

func TestHelperAttachTopAndPauseSeams(t *testing.T) {
	record := opsRecord("a1b2c3d4e5", "demo", jail.StateRunning)
	seam := newHelperSeamJail()
	store := &fakeRunStore{jails: state.JailsFile{
		SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{record},
	}}
	service := NewLifecycle(&opsReconciler{records: []jail.Jail{record}}, seam, store)
	var out bytes.Buffer
	if err := service.Attach(context.Background(), "demo", AttachOptions{}); err != nil ||
		seam.attachCalls != 1 {
		t.Fatalf("attach seam = %v calls=%d", err, seam.attachCalls)
	}
	if err := service.Top(context.Background(), "demo", nil, &out); err != nil ||
		seam.topCall != 1 {
		t.Fatalf("top seam = %v calls=%d", err, seam.topCall)
	}
	if err := service.Pause(context.Background(), []string{"demo"}); err != nil ||
		seam.pauseCalls != 1 || store.jails.Jails[0].State != jail.StatePaused {
		t.Fatalf("pause seam = %v calls=%d state=%s", err, seam.pauseCalls, store.jails.Jails[0].State)
	}
	service.reconciler = &opsReconciler{records: []jail.Jail{store.jails.Jails[0]}}
	if err := service.Unpause(context.Background(), []string{"demo"}); err != nil ||
		seam.unpauseCalls != 1 || store.jails.Jails[0].State != jail.StateRunning {
		t.Fatalf("unpause seam = %v calls=%d state=%s", err, seam.unpauseCalls, store.jails.Jails[0].State)
	}
	service.reconciler = &opsReconciler{records: []jail.Jail{record}}
	seam.pauseErr = errors.New("pause")
	if err := service.Pause(context.Background(), []string{"demo"}); err == nil ||
		!strings.Contains(err.Error(), "pause") {
		t.Fatalf("pause seam error = %v", err)
	}
	store.jails.Jails[0].State = jail.StatePaused
	service.reconciler = &opsReconciler{records: []jail.Jail{store.jails.Jails[0]}}
	seam.unpauseErr = errors.New("unpause")
	if err := service.Unpause(context.Background(), []string{"demo"}); err == nil ||
		!strings.Contains(err.Error(), "unpause") {
		t.Fatalf("unpause seam error = %v", err)
	}
}

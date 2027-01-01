//go:build freebsd

package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
)

const (
	helperRuntimeDir = "/var/run/harry"
	helperSocketPath = helperRuntimeDir + "/potter.sock"
	helperPolicyPath = helperRuntimeDir + "/e2e-policy.yaml"
	helperStateDir   = helperRuntimeDir + "/e2e-state"
)

func (h *harness) startHelper() error {
	policy, err := os.ReadFile(filepath.Join(h.root, "e2e", "testdata", "helper-policy.yaml"))
	if err != nil {
		return fmt.Errorf("reading the helper policy fixture: %w", err)
	}
	policy = []byte(strings.ReplaceAll(string(policy), "zroot/harry", h.pool))
	if _, err := os.Stat(helperRuntimeDir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(helperRuntimeDir, 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", helperRuntimeDir, err)
		}
		h.helperDirMade = true
	} else if err != nil {
		return fmt.Errorf("inspecting %s: %w", helperRuntimeDir, err)
	}
	if err := os.MkdirAll(helperStateDir, 0o700); err != nil {
		return errors.Join(fmt.Errorf("creating %s: %w", helperStateDir, err), h.stopHelper())
	}
	if err := os.WriteFile(helperPolicyPath, policy, 0o600); err != nil {
		return errors.Join(fmt.Errorf("writing %s: %w", helperPolicyPath, err), h.stopHelper())
	}
	cli, err := e2eCLIPath()
	if err != nil {
		return errors.Join(err, h.stopHelper())
	}
	command := exec.Command(cli, "helper", "serve", "--config", helperPolicyPath)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		return errors.Join(fmt.Errorf("starting the helper service: %w", err), h.stopHelper())
	}
	h.helperCmd = command
	done := make(chan struct{})
	h.helperDone = done
	go func() {
		h.helperErr = command.Wait()
		close(done)
	}()
	if err := h.waitForHelper(); err != nil {
		return errors.Join(err, h.stopHelper())
	}
	return nil
}

func (h *harness) waitForHelper() error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case <-h.helperDone:
			if h.helperErr != nil {
				return fmt.Errorf("helper exited before listening: %w", h.helperErr)
			}
			return errors.New("helper exited before listening")
		default:
		}
		info, err := os.Stat(helperSocketPath)
		if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o660 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for the helper socket")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (h *harness) stopHelper() error {
	var failures []error
	if h.helperCmd != nil {
		command, done := h.helperCmd, h.helperDone
		h.helperCmd, h.helperDone = nil, nil
		if err := command.Process.Signal(syscall.SIGTERM); err != nil &&
			!errors.Is(err, os.ErrProcessDone) {
			failures = append(failures, fmt.Errorf("signalling the helper service: %w", err))
		}
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			_ = command.Process.Kill()
			<-done
			failures = append(failures, errors.New("helper service did not stop after SIGTERM"))
		}
		if h.helperErr != nil && !errors.Is(h.helperErr, os.ErrProcessDone) {
			failures = append(failures, fmt.Errorf("helper service: %w", h.helperErr))
		}
		h.helperErr = nil
	}
	if err := os.Remove(helperSocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing %s: %w", helperSocketPath, err))
	}
	if err := h.cleanupHelperNetworks(); err != nil {
		failures = append(failures, err)
	}
	if err := os.RemoveAll(helperStateDir); err != nil {
		failures = append(failures, fmt.Errorf("removing %s: %w", helperStateDir, err))
	}
	if err := os.Remove(helperPolicyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing %s: %w", helperPolicyPath, err))
	}
	if h.helperDirMade {
		h.helperDirMade = false
		if err := os.Remove(helperRuntimeDir); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, fmt.Errorf("removing %s: %w", helperRuntimeDir, err))
		}
	}
	return errors.Join(failures...)
}

func (h *harness) cleanupHelperNetworks() error {
	if _, err := os.Stat(helperStateDir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("inspecting %s: %w", helperStateDir, err)
	}
	state, err := helper.OpenHelperState(
		helperStateDir, filepath.Join(helperStateDir, "audit.jsonl"), 1,
	)
	if err != nil {
		return fmt.Errorf("opening helper state for network cleanup: %w", err)
	}
	networks, err := state.LoadNetworks()
	if err != nil {
		return fmt.Errorf("loading helper networks for cleanup: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, record := range networks.Networks {
		_, _ = h.host.Run(ctx, "/sbin/ifconfig", record.Bridge, "destroy")
		_, _ = h.host.Run(ctx, "/sbin/pfctl", "-a", "harry/net-"+record.ID, "-F", "all")
	}
	return nil
}

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
)

type startScriptOwner interface {
	OwnsJailStartScript(jail.NetworkMode) bool
}

func (r *Runner) writeJailFiles(ctx context.Context, plan runPlan) error {
	if jail.OwnsConfig(r.jails) {
		return nil
	}
	config, err := jail.RenderConfig(plan.jailParams(plan.mountpoint))
	if err != nil {
		return fmt.Errorf("rendering the jail config for %s: %w", plan.record.Name, err)
	}
	if len(plan.startScript) > 0 && !r.ownsStartScript(plan.record.NetworkMode) {
		path := filepath.Join(plan.mountpoint, strings.TrimPrefix(jail.DefaultStartScript, "/"))
		if err := r.writeFile(path, plan.startScript, 0o700); err != nil {
			return fmt.Errorf("writing the start script: %w", err)
		}
	}
	if err := r.mkdirAll(filepath.Dir(plan.record.ConfigPath), 0o700); err != nil {
		return fmt.Errorf("creating config directory for %s: %w", plan.record.Name, err)
	}
	if err := r.writeFile(plan.record.ConfigPath, config, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", plan.record.ConfigPath, err)
	}
	return nil
}

func (r *Runner) ownsStartScript(mode jail.NetworkMode) bool {
	owner, ok := r.jails.(startScriptOwner)
	return ok && owner.OwnsJailStartScript(mode)
}

func (r *Runner) removeConfig(record jail.Jail) error {
	if jail.OwnsConfig(r.jails) {
		return nil
	}
	err := r.remove(record.ConfigPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

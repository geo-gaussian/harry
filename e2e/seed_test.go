//go:build freebsd

package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

// imageSeed is the base image pulled once per E2E run. Failure and
// crash-recovery subtests clone its @base snapshot instead of downloading and
// extracting base.txz again.
type imageSeed struct {
	image         jail.Image
	dir           string
	interfaceName string
}

func (h *harness) prepareImageSeed(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "harry-potter-e2e-seed-")
	if err != nil {
		return fmt.Errorf("creating the seed directory: %w", err)
	}
	seed := &imageSeed{dir: dir, interfaceName: loopbackName(1)}
	root := h.pool + "/seed"
	dataDir := filepath.Join(dir, "state")
	config := filepath.Join(dir, "seed.yaml")
	contents := e2eConfigContents(h.pool, root, dataDir, seed.interfaceName, "10.96.0.0/24", defaultE2EMirror)
	if err := os.WriteFile(config, []byte(contents), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("writing the seed config: %w", err)
	}
	cli, err := e2eCLIPath()
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}

	fail := func(err error) error {
		_, _ = h.host.Run(context.Background(), "/sbin/ifconfig", seed.interfaceName, "destroy")
		_ = os.RemoveAll(dir)
		return err
	}
	for _, args := range [][]string{{"host-setup", "-y"}, {"pull", "freebsd:14.5-RELEASE"}} {
		command := exec.CommandContext(ctx, cli, append([]string{"--config", config}, args...)...)
		output, err := command.CombinedOutput()
		if err != nil {
			return fail(fmt.Errorf("%s: %w: %s", args[0], err, output))
		}
	}
	images, err := state.New(dataDir).LoadImages(ctx)
	if err != nil {
		return fail(fmt.Errorf("loading the seed images: %w", err))
	}
	if len(images.Images) != 1 {
		return fail(fmt.Errorf("seed images = %d, want 1", len(images.Images)))
	}
	seed.image = images.Images[0]
	h.seed = seed
	return nil
}

func (h *harness) cleanupImageSeed(ctx context.Context) error {
	if h.seed == nil {
		return nil
	}
	seed := h.seed
	h.seed = nil
	var failures []error
	if _, err := h.host.Run(ctx, "/sbin/ifconfig", seed.interfaceName, "destroy"); err != nil {
		failures = append(failures, fmt.Errorf("destroying %s: %w", seed.interfaceName, err))
	}
	if err := os.RemoveAll(seed.dir); err != nil {
		failures = append(failures, fmt.Errorf("removing %s: %w", seed.dir, err))
	}
	return errors.Join(failures...)
}

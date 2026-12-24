package lifecycle

import (
	"context"
	"path/filepath"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

const maxDevfsUnmounts = 16

// unmountDevfs removes every devfs mount left under a jail mountpoint.
// jail(8) unmounts mount.devfs during jail -r, but an entry-point jail that
// disappears when its workload exits is destroyed by the kernel and leaves the
// mount behind. Stale mounts are cleared before starting or destroying the
// dataset so repeated starts cannot stack or block removal.
func unmountDevfs(ctx context.Context, jails jail.Manager, mountpoint string) {
	if jails == nil || !usableMountpoint(mountpoint) {
		return
	}
	path := filepath.Join(mountpoint, "dev")
	for attempt := 0; attempt < maxDevfsUnmounts; attempt++ {
		if err := jails.Unmount(ctx, path); err != nil {
			return
		}
	}
}

func unmountDatasetDevfs(ctx context.Context, jails jail.Manager, datasets zfs.Manager, dataset string) {
	if jails == nil || datasets == nil || dataset == "" {
		return
	}
	mountpoint, err := datasets.GetProperty(ctx, dataset, "mountpoint")
	if err != nil {
		return
	}
	unmountDevfs(ctx, jails, mountpoint)
}

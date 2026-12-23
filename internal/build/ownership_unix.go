//go:build unix

package build

import (
	"os"
	"syscall"
)

func treeOwnership(info os.FileInfo) (uint32, uint32) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return uint32(stat.Uid), uint32(stat.Gid)
}

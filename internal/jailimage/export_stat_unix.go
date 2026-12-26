//go:build unix

// cspell:ignore Nlink

package jailimage

import (
	"os"
	"syscall"
)

func exportInode(info os.FileInfo) (dev, ino, links uint64, ok bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	return uint64(stat.Dev), uint64(stat.Ino), uint64(stat.Nlink), true
}

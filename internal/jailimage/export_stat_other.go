//go:build !unix

package jailimage

import "os"

func exportInode(os.FileInfo) (dev, ino, links uint64, ok bool) {
	return 0, 0, 0, false
}

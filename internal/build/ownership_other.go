//go:build !unix

package build

import "os"

func treeOwnership(os.FileInfo) (uint32, uint32) {
	return 0, 0
}

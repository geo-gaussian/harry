//go:build !unix

package state

import "os"

func ownedByCurrentUser(os.FileInfo) bool { return true }

//go:build !unix

package config

import "os"

func ownedByCurrentUser(os.FileInfo) bool { return true }

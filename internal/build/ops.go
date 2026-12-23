package build

import (
	"io"
	"os"
	"path/filepath"
)

var absolutePath = filepath.Abs

type fileOps struct {
	lstat     func(string) (os.FileInfo, error)
	readDir   func(string) ([]os.DirEntry, error)
	readLink  func(string) (string, error)
	open      func(string) (io.ReadCloser, error)
	ownership func(os.FileInfo) (uint32, uint32)
	create    func(string, os.FileMode) (io.WriteCloser, error)
	chown     func(string, int, int) error
	lchown    func(string, int, int) error
	chmod     func(string, os.FileMode) error
	mkdirAll  func(string, os.FileMode) error
	remove    func(string) error
	removeAll func(string) error
	symlink   func(string, string) error
	link      func(string, string) error
}

func defaultFileOps() *fileOps {
	return &fileOps{
		lstat:     os.Lstat,
		readDir:   os.ReadDir,
		readLink:  os.Readlink,
		open:      openOSFile,
		ownership: treeOwnership,
		create:    createOSFile,
		chown:     os.Chown,
		lchown:    os.Lchown,
		chmod:     os.Chmod,
		mkdirAll:  os.MkdirAll,
		remove:    os.Remove,
		removeAll: os.RemoveAll,
		symlink:   os.Symlink,
		link:      os.Link,
	}
}

func openOSFile(name string) (io.ReadCloser, error) {
	return os.Open(name)
}

func createOSFile(name string, perm os.FileMode) (io.WriteCloser, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
}

func effectiveFileOps(ops *fileOps) *fileOps {
	if ops != nil {
		return ops
	}
	return defaultFileOps()
}

//go:build !unix && !windows

package filelock

import "os"

// Open only creates path: this platform has no file locking.
func Open(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
}

const Supported = false

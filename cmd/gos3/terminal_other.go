//go:build !windows && !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package main

import "os"

// Keep credentials in a file when terminal detection is unavailable.
func terminalFD(*os.File) bool { return false }

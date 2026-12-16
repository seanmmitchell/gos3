// Package filelock provides nonblocking exclusive locks released on close or exit.
package filelock

import "errors"

// ErrLocked indicates another holder.
var ErrLocked = errors.New("locked by another process")

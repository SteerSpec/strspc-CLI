//go:build !windows

package cmd

import (
	"errors"
	"syscall"
)

// openNoBlock opens a file without blocking: a FIFO with no peer would
// otherwise hold the open forever. It changes nothing for a regular file.
const openNoBlock = syscall.O_NONBLOCK

// isNoReader reports whether err is the refusal to open a FIFO for writing,
// without blocking, when nothing reads it (ENXIO).
func isNoReader(err error) bool { return errors.Is(err, syscall.ENXIO) }

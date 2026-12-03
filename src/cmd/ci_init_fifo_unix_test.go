//go:build !windows

package cmd

import "syscall"

// syscallMkfifo makes a FIFO at path.
func syscallMkfifo(path string) error { return syscall.Mkfifo(path, 0o644) }

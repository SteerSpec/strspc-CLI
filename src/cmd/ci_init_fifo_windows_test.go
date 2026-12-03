//go:build windows

package cmd

import "errors"

// syscallMkfifo: Windows has no FIFOs.
func syscallMkfifo(string) error { return errors.New("no FIFOs on Windows") }

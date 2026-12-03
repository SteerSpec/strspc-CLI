//go:build windows

package cmd

// openNoBlock is 0 on Windows, which has no FIFOs: files open normally and
// are judged by the opened handle.
const openNoBlock = 0

// isNoReader is false on Windows, which has no FIFOs.
func isNoReader(error) bool { return false }

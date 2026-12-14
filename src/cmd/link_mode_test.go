package cmd

import (
	"io/fs"
	"testing"
)

// A symbolic link and an entry Lstat reports as irregular (a Windows
// junction) both count as leading elsewhere; a directory, a regular file
// and other special files don't.
func TestIsLinkMode(t *testing.T) {
	for mode, want := range map[fs.FileMode]bool{
		0:                                 false,
		fs.ModeDir:                        false,
		fs.ModeSymlink:                    true,
		fs.ModeIrregular:                  true,
		fs.ModeDir | fs.ModeIrregular:     true,
		fs.ModeSymlink | 0o777:            true,
		fs.ModeNamedPipe:                  false,
		fs.ModeDevice | fs.ModeCharDevice: false,
	} {
		if got := isLinkMode(mode); got != want {
			t.Errorf("isLinkMode(%v) = %v, want %v", mode, got, want)
		}
	}
}

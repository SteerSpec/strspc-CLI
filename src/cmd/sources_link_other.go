//go:build !windows

package cmd

import "path/filepath"

// linkFinalPath returns the path the system opens through link, every link
// resolved.
func linkFinalPath(link string) (string, error) {
	p, err := filepath.EvalSymlinks(link)
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
}

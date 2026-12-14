//go:build !windows

package cmd

import "errors"

// readReparseTag has no reparse tag to read outside Windows: an irregular
// entry there counts as a link (isLinkEntry).
func readReparseTag(string) (uint32, error) {
	return 0, errors.New("no reparse tags on this system")
}

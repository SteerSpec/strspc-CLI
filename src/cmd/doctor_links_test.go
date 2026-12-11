package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The README anchors the CLI prints resolve (CFG-002): each names a heading
// of README.md, as GitHub slugs it (lower case, spaces to dashes, other
// punctuation dropped).
func TestPrintedREADMEAnchorsResolve(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	slugs := map[string]bool{"readme": true} // GitHub's own anchor for the rendered README
	drop := regexp.MustCompile(`[^a-z0-9 -]`)
	for _, line := range strings.Split(string(data), "\n") {
		if h, ok := strings.CutPrefix(line, "#"); ok {
			title := strings.TrimSpace(strings.TrimLeft(h, "#"))
			slugs[strings.ReplaceAll(drop.ReplaceAllString(strings.ToLower(title), ""), " ", "-")] = true
		}
	}
	for _, link := range []string{doctorInstallRemedy, readmeURL} {
		_, anchor, ok := strings.Cut(link, "strspc-CLI#")
		if !ok {
			t.Fatalf("%q links no README anchor", link)
		}
		anchor = strings.Fields(anchor)[0]
		if !slugs[anchor] {
			t.Errorf("%q: README.md has no heading #%s", link, anchor)
		}
	}
}

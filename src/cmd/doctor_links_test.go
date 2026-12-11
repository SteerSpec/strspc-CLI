package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// atxHeading matches a CommonMark ATX heading: one to six # and a space.
var atxHeading = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)[ \t#]*$`)

// readmeAnchors returns the anchors GitHub makes for the headings of a
// Markdown text: lower case, spaces to dashes, other punctuation dropped,
// plus its own "readme". Lines inside a fenced code block (``` or ~~~) are
// not headings, nor is "#foo" with no space. GitHub's -1 suffix for a
// repeated heading is left out.
func readmeAnchors(text string) map[string]bool {
	anchors := map[string]bool{"readme": true} // GitHub's own anchor for the rendered README
	drop := regexp.MustCompile(`[^a-z0-9 -]`)
	fence := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		if m := atxHeading.FindStringSubmatch(line); m != nil {
			anchors[strings.ReplaceAll(drop.ReplaceAllString(strings.ToLower(m[1]), ""), " ", "-")] = true
		}
	}
	return anchors
}

// The README anchors the CLI prints resolve (CFG-002): each names a heading
// of README.md.
func TestPrintedREADMEAnchorsResolve(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	anchors := readmeAnchors(string(data))
	for _, link := range []string{doctorInstallRemedy, readmeURL} {
		_, anchor, ok := strings.Cut(link, "strspc-CLI#")
		if !ok {
			t.Fatalf("%q links no README anchor", link)
		}
		anchor = strings.Fields(anchor)[0]
		if !anchors[anchor] {
			t.Errorf("%q: README.md has no heading #%s", link, anchor)
		}
	}

	t.Run("fenced code and #foo are no headings", func(t *testing.T) {
		got := readmeAnchors("# Title\n\n```bash\n# Consume the core rules\n```\n\n~~~\n## Also code\n~~~\n#nospace\n## Installation\n")
		for _, want := range []string{"title", "installation", "readme"} {
			if !got[want] {
				t.Errorf("anchor %q missing from %v", want, got)
			}
		}
		for _, not := range []string{"consume-the-core-rules", "also-code", "nospace"} {
			if got[not] {
				t.Errorf("anchor %q made from a line that isn't a heading", not)
			}
		}
	})
}

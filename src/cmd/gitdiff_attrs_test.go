package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newAttrsRepo builds a repository whose working tree changes a Go file, a
// text file and a binary file (a NUL byte and a byte that isn't UTF-8), with
// a .gitattributes that marks
// *.go -diff and gives *.txt a textconv driver that upper-cases it.
func newAttrsRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "a.go", "package a\n")
	writeFile(t, dir, "notes.txt", "first line\n")
	writeFile(t, dir, "b.bin", "x\x00y\xff\n")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	gitRun(t, dir, "config", "diff.upper.textconv", "tr a-z A-Z")
	writeFile(t, dir, ".gitattributes", "*.go -diff\n*.txt diff=upper\n")
	writeFile(t, dir, "a.go", "package a\n\nfunc A() {}\n")
	writeFile(t, dir, "notes.txt", "first line\nsecond line\n")
	writeFile(t, dir, "b.bin", "x\x00z\xff\n")
	return dir
}

// Every text file is diffed as text, whatever .gitattributes says: a Go file
// marked -diff shows its lines, a textconv driver doesn't run, and a binary
// file is still reported as binary, its bytes left out.
func TestCollectDiffIgnoresAttributes(t *testing.T) {
	dir := newAttrsRepo(t)
	diff, err := collectDiff(context.Background(), dir, ".", diffSource{Kind: diffFromHead})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "+func A() {}") {
		t.Errorf("a.go, marked -diff, has no lines:\n%s", diff)
	}
	if !strings.Contains(diff, "+second line") || strings.Contains(diff, "SECOND LINE") {
		t.Errorf("notes.txt went through its textconv driver:\n%s", diff)
	}
	if strings.Contains(diff, "\x00") || !strings.Contains(diff, "b.bin") || !strings.Contains(diff, "Binary files") {
		t.Errorf("b.bin is not reported as binary:\n%q", diff)
	}
}

// The repository's attributes still drive the working tree's conversion: a
// file committed with LF and checked out as CRLF (`* text eol=crlf`), with
// one line appended, diffs as that one added line, not a rewrite.
func TestCollectDiffKeepsEOLConversion(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, ".gitattributes", "* text eol=crlf\n")
	writeFile(t, dir, "a.txt", "line1\nline2\nline3\n")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "checkout", "--", "a.txt")
	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\r\n") {
		t.Fatalf("a.txt was not checked out as CRLF: %q", data)
	}
	writeFile(t, dir, "a.txt", string(data)+"line4\r\n")

	diff, err := collectDiff(context.Background(), dir, ".", diffSource{Kind: diffFromHead})
	if err != nil {
		t.Fatal(err)
	}
	var added, removed []string
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
		case strings.HasPrefix(line, "+"):
			added = append(added, line)
		case strings.HasPrefix(line, "-"):
			removed = append(removed, line)
		}
	}
	if len(added) != 1 || strings.TrimRight(added[0], "\r") != "+line4" || len(removed) != 0 {
		t.Errorf("added %q, removed %q; want the one added line:\n%s", added, removed, diff)
	}
}

// A section of a --text diff whose hunks hold a NUL byte but are valid
// UTF-8 stays text, its bytes as they are for visibleHunks to write, without
// reading either side; a diff with no NUL byte is left as it is.
func TestBinarySectionsAsBinary(t *testing.T) {
	text := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n"
	nul := "diff --git a/b.txt b/b.txt\nindex 1..2 100644\n--- a/b.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-x\x00y\n+x\x00z\n"
	if got := binarySectionsAsBinary(text+nul, diffSides{}); got != text+nul {
		t.Errorf("got %q\nwant %q", got, text+nul)
	}
	got := visibleHunks(binarySectionsAsBinary(text+nul, diffSides{}))
	want := text + strings.ReplaceAll(nul, "\x00", `\0`)
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := binarySectionsAsBinary(text, diffSides{}); got != text {
		t.Errorf("a diff with no NUL byte changed: %q", got)
	}
}

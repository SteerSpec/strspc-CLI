package cmd

import (
	"context"
	"strings"
	"testing"
)

// newAttrsRepo builds a repository whose working tree changes a Go file, a
// text file and a binary file (a NUL byte), with a .gitattributes that marks
// *.go -diff and gives *.txt a textconv driver that upper-cases it.
func newAttrsRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "a.go", "package a\n")
	writeFile(t, dir, "notes.txt", "first line\n")
	writeFile(t, dir, "b.bin", "x\x00y\n")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	gitRun(t, dir, "config", "diff.upper.textconv", "tr a-z A-Z")
	writeFile(t, dir, ".gitattributes", "*.go -diff\n*.txt diff=upper\n")
	writeFile(t, dir, "a.go", "package a\n\nfunc A() {}\n")
	writeFile(t, dir, "notes.txt", "first line\nsecond line\n")
	writeFile(t, dir, "b.bin", "x\x00z\n")
	return dir
}

// Every text file is diffed as text, whatever .gitattributes says: a Go file
// marked -diff shows its lines, a textconv driver doesn't run, and a binary
// file (a NUL byte) is still reported as binary, its bytes left out. Both
// with --attr-source and, for a git older than 2.40, with --text.
func TestCollectDiffIgnoresAttributes(t *testing.T) {
	for name, attrSource := range map[string]bool{"attr-source": true, "text fallback": false} {
		t.Run(name, func(t *testing.T) {
			orig := gitAttrSourceSupported
			t.Cleanup(func() { gitAttrSourceSupported = orig })
			gitAttrSourceSupported = func() bool { return attrSource }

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
		})
	}
}

func TestGitVersionAtLeast(t *testing.T) {
	for out, want := range map[string]bool{
		"git version 2.54.0 (Apple Git-157)\n": true,
		"git version 2.40.0\n":                 true,
		"git version 2.39.5\n":                 false,
		"git version 3.0\n":                    true,
		"git version 1.9.1\n":                  false,
		"git version\n":                        false,
		"git version x.y\n":                    false,
		"git version 2\n":                      false,
	} {
		if got := gitVersionAtLeast(out, 2, 40); got != want {
			t.Errorf("gitVersionAtLeast(%q) = %v, want %v", out, got, want)
		}
	}
}

// A section of a --text diff holding a NUL byte keeps its header and is
// reported as binary; the others are left as they are.
func TestBinarySectionsAsBinary(t *testing.T) {
	text := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n"
	bin := "diff --git a/b.bin b/b.bin\nindex 1..2 100644\n--- a/b.bin\n+++ b/b.bin\n@@ -1 +1 @@\n-x\x00y\n+x\x00z\n"
	got := binarySectionsAsBinary(text + bin)
	want := text + "diff --git a/b.bin b/b.bin\nindex 1..2 100644\nBinary files differ\n"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := binarySectionsAsBinary(text); got != text {
		t.Errorf("a diff with no NUL byte changed: %q", got)
	}
}

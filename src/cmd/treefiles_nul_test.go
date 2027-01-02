package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-manager/src/ruleeval"
)

// rule verify skips a file as binary by the rule check applies to a diff:
// only when it is not valid UTF-8 and holds a NUL byte in its first 8000
// bytes. Every other file is read, each NUL byte written as \0 and each byte
// that isn't UTF-8 as \xNN, with its lines where they were.
func TestCollectTreeFilesBinaryRule(t *testing.T) {
	early := strings.Repeat("a", gitBinaryProbe-1)
	tracked := map[string]string{
		"late.go":      "package a\n" + filler + "func Late() {}\n// \x00\n",
		"late1.go":     "package a\n" + filler + "func Late() {} // caf\xe9\n// \x00\n",
		"early.txt":    "x\x00\nline\n",
		"latin1.txt":   "caf\xe9\nna\xefve\n",
		"img.bin":      "\xff\x00\x01bin\n",
		"at7999.bin":   early + "\x00\xff\n",
		"at8000.bin":   early + "a\x00\xff\n",
		"plain.go":     "package a\n\nfunc A() {}\n",
		"replaced.txt": "a \ufffd stays\n",
	}
	dir := newNULRepo(t, tracked)
	files, skipped, err := collectTreeFiles(context.Background(), dir, ".", []string{"."})
	if err != nil {
		t.Fatal(err)
	}
	var gotSkipped []string
	for _, s := range skipped {
		gotSkipped = append(gotSkipped, s.Path+"="+s.Reason)
	}
	if strings.Join(gotSkipped, " ") != "at7999.bin=binary img.bin=binary" {
		t.Errorf("skipped = %v", gotSkipped)
	}
	content := map[string]string{}
	for _, f := range files {
		content[f.Path] = f.Content
	}
	wants := map[string]string{
		"late.go":      "package a\n" + filler + "func Late() {}\n// \\0\n",
		"late1.go":     "package a\n" + filler + "func Late() {} // caf\\xe9\n// \\0\n",
		"early.txt":    "x\\0\nline\n",
		"latin1.txt":   "caf\\xe9\nna\\xefve\n",
		"at8000.bin":   early + "a\\0\\xff\n",
		"plain.go":     tracked["plain.go"],
		"replaced.txt": tracked["replaced.txt"],
	}
	for p, want := range wants {
		got, ok := content[p]
		if !ok {
			t.Errorf("%s not read", p)
			continue
		}
		if got != want {
			t.Errorf("%s = %q, want %q", p, got, want)
		}
		if n, m := len(contentLines(got)), len(contentLines(tracked[p])); n != m {
			t.Errorf("%s has %d lines, want %d", p, n, m)
		}
	}
}

// A file that is valid UTF-8 with no NUL byte is sent byte for byte, so the
// file set's hash, which keys the cache and the verify record, is what it was.
func TestCollectTreeFilesTextUnchanged(t *testing.T) {
	tracked := map[string]string{"a.go": "package a\n\nfunc A() {}\n", "b.md": "# B\n\ncafé\n"}
	dir := newNULRepo(t, tracked)
	files, _, err := collectTreeFiles(context.Background(), dir, ".", []string{"."})
	if err != nil {
		t.Fatal(err)
	}
	raw := []ruleeval.File{{Path: "a.go", Content: tracked["a.go"]}, {Path: "b.md", Content: tracked["b.md"]}}
	if got, want := ruleeval.FilesHash(files), ruleeval.FilesHash(raw); got != want {
		t.Errorf("files hash = %s, want %s", got, want)
	}
}

// An excerpt quoting a line as the files sent hold it, a byte that isn't
// UTF-8 written as \xNN, is found on its line.
func TestRelocateEvidenceEscapedBytes(t *testing.T) {
	files := []ruleeval.File{{Path: "l.c", Content: auditText([]byte("int a;\nchar *s = \"caf\xe9\";\nint b;\n"))}}
	rules := []verifyRule{{Evidence: []verifyEvidence{
		{Location: ruleeval.Location{File: "l.c", Line: 9, Excerpt: `char *s = "caf\xe9";`}},
	}}}
	relocateEvidence(rules, files)
	if ev := rules[0].Evidence[0]; ev.Line != 2 || !ev.LineConfirmed {
		t.Errorf("evidence = line %d confirmed %v, want line 2 confirmed", ev.Line, ev.LineConfirmed)
	}
}

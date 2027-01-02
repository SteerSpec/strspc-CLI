package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
)

// A diff that is valid UTF-8 with no NUL byte comes out of visibleHunks
// byte for byte, so its hash, which keys the evaluation cache, is the same.
func TestVisibleHunksKeepsTextDiff(t *testing.T) {
	diff := checkDiff + "diff --git a/d\303\251j\303\240.md b/d\303\251j\303\240.md\n--- a/d\303\251j\303\240.md\n+++ b/d\303\251j\303\240.md\n" +
		"@@ -1 +1 @@ caf\303\251\n-d\303\251j\303\240\n+d\303\251j\303\240 vu\n"
	got := visibleHunks(diff)
	if got != diff || ruleeval.DiffHash(got) != ruleeval.DiffHash(diff) {
		t.Errorf("a text diff changed:\n%q", got)
	}
}

// In the hunks, each byte that isn't UTF-8 is written as \xNN and each NUL
// byte as \0, a `@@` heading cut within a character included, and so is the
// text before the first header. The header lines, raw paths included, stay
// as they are, and so do the hunk ranges and the number of lines.
func TestVisibleHunksEscapesHunks(t *testing.T) {
	header := "diff --git a/caf\xe9.c b/caf\xe9.c\nindex 1111111..2222222 100644\n--- a/caf\xe9.c\n+++ b/caf\xe9.c\n"
	diff := "From: Ren\xe9\n" + header +
		"@@ -1,2 +1,3 @@ int caf\xc3\n char *a = \"caf\xe9\";\n-int b;\n+int b = 0;\n+// \x00 end\n"
	want := "From: Ren\\xe9\n" + header +
		"@@ -1,2 +1,3 @@ int caf\\xc3\n char *a = \"caf\\xe9\";\n-int b;\n+int b = 0;\n+// \\0 end\n"
	got := visibleHunks(diff)
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if strings.Count(got, "\n") != strings.Count(diff, "\n") {
		t.Errorf("line count changed")
	}
	if p, ok := diffHeaderPath(got); !ok || p != "caf\xe9.c" {
		t.Errorf("header path = %q, %v", p, ok)
	}
}

// CHK004 names a binary file by the path of its header, which visibleHunks
// leaves as the diff has it.
func TestVisibleHunksKeepsBinaryNoticePath(t *testing.T) {
	diff := "diff --git a/logo\xe9.png b/logo\xe9.png\nindex 1111111..2222222 100644\nBinary files differ\n" +
		"diff --git a/a.c b/a.c\n--- a/a.c\n+++ b/a.c\n@@ -1 +1 @@\n-x\n+caf\xe9\n"
	notices := binaryFileNotices(visibleHunks(diff))
	if len(notices) != 1 || notices[0].Path != "logo\xe9.png" || notices[0].Severity != result.Warning {
		t.Errorf("notices = %+v", notices)
	}
}

// A Latin-1 line of a generated diff reaches the evaluator as \xNN, and the
// diff is valid UTF-8.
func TestCollectDiffShowsLatin1Bytes(t *testing.T) {
	dir := newNULRepo(t, map[string]string{"a.c": "int a;\n"})
	writeFile(t, dir, "a.c", "int a;\nchar *s = \"caf\xe9\";\n")
	diff, err := collectDiff(context.Background(), dir, ".", diffSource{Kind: diffFromHead})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "+char *s = \"caf\\xe9\";\n") || !utf8.ValidString(diff) {
		t.Errorf("diff = %q", diff)
	}
}

// A --diff-file is filtered on its raw paths first, then its hunks are
// escaped: an excluded section is dropped, and a section under the project
// keeps its raw header and gets \xNN and \0 in its lines.
func TestCollectDiffFileShowsBytes(t *testing.T) {
	kept := "diff --git a/svc/caf\xe9.c b/svc/caf\xe9.c\n--- a/svc/caf\xe9.c\n+++ b/svc/caf\xe9.c\n@@ -1 +1,2 @@\n x\n+caf\xe9 \x00\n"
	excluded := "diff --git a/svc/.strspc/cache.db b/svc/.strspc/cache.db\n--- a/svc/.strspc/cache.db\n+++ b/svc/.strspc/cache.db\n@@ -1 +1 @@\n-\xff\n+\xfe\x00\n"
	outside := "diff --git a/other/b.c b/other/b.c\n--- a/other/b.c\n+++ b/other/b.c\n@@ -1 +1 @@\n-a\n+\xe9\n"
	file := filepath.Join(t.TempDir(), "change.diff")
	if err := os.WriteFile(file, []byte(kept+excluded+outside), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, err := collectDiff(context.Background(), "", "svc", diffSource{Kind: diffFromFile, Ref: file})
	if err != nil {
		t.Fatal(err)
	}
	want := "diff --git a/svc/caf\xe9.c b/svc/caf\xe9.c\n--- a/svc/caf\xe9.c\n+++ b/svc/caf\xe9.c\n@@ -1 +1,2 @@\n x\n+caf\\xe9 \\0\n"
	if diff != want {
		t.Errorf("got  %q\nwant %q", diff, want)
	}
}

// check sends a text --diff-file to the provider byte for byte, and one
// with a Latin-1 line as valid UTF-8, the byte written as \xNN.
func TestCheckSendsVisibleBytes(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	if p.lastDiff != checkDiff {
		t.Errorf("text diff changed: %q", p.lastDiff)
	}

	latin1 := strings.Replace(checkDiff, "+func Run() {}", "+func Run() {} // caf\xe9", 1)
	if err := os.WriteFile(diff, []byte(latin1), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	if !strings.Contains(p.lastDiff, "+func Run() {} // caf\\xe9\n") || !utf8.ValidString(p.lastDiff) {
		t.Errorf("sent %q", p.lastDiff)
	}
}

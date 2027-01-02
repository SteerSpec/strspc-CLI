package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
)

// Each section showing a binary file gets one CHK004 warning naming its
// post-image path, in every form git writes one; a text section, the text
// before the first header and a section with a hunk get none.
func TestBinaryFileNotices(t *testing.T) {
	text := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+Binary files x differ\n"
	sections := []string{
		"preamble\n",
		text,
		"diff --git a/gen.bin b/gen.bin\nindex 1111111..2222222 100644\nBinary files differ\n",
		"diff --git a/git.bin b/git.bin\nindex 1111111..2222222 100644\nBinary files a/git.bin and b/git.bin differ\n",
		"diff --git a/new.bin b/new.bin\nnew file mode 100644\nindex 0000000..2222222\nBinary files /dev/null and b/new.bin differ\n",
		"diff --git a/patch.bin b/patch.bin\nindex 1111111..2222222 100644\nGIT binary patch\nliteral 4\nLcmZ?d00001\n\n",
		"diff --git a/old.bin b/moved.bin\nsimilarity index 90%\nrename from old.bin\nrename to moved.bin\nindex 1111111..2222222 100644\nBinary files a/old.bin and b/moved.bin differ\n",
		"diff --git a/src.bin b/dst.bin\ncopy from src.bin\ncopy to \"d\\303\\251.bin\"\nBinary files differ\n",
		"diff --git a/x.bin b/y.bin\nrename to \"bad\nBinary files differ\n",
		"diff --git a/z.bin b/w.bin\nBinary files differ\n",
	}
	got := binaryFileNotices(strings.Join(sections, ""))
	want := []string{"gen.bin", "git.bin", "new.bin", "patch.bin", "moved.bin", "dé.bin", "", ""}
	if len(got) != len(want) {
		t.Fatalf("got %d notices, want %d: %+v", len(got), len(want), got)
	}
	for i, d := range got {
		if d.Path != want[i] || d.Code != "CHK004" || d.Severity != result.Warning || d.Module != "strspc" {
			t.Errorf("notice %d = %+v, want CHK004 warning on %q", i, d, want[i])
		}
	}
	if got := binaryFileNotices(text); got != nil {
		t.Errorf("a text diff got %+v", got)
	}
}

// binaryDiff changes src/main.go and a binary file, as git writes one
// without --text.
const binaryDiff = checkDiff + "diff --git a/assets/logo.png b/assets/logo.png\n" +
	"index 1111111..2222222 100644\nBinary files a/assets/logo.png and b/assets/logo.png differ\n"

// check warns about a binary file of the diff in each format, and the exit
// code is the one the verdicts give.
func TestCheckWarnsAboutBinaryFile(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	if err := os.WriteFile(diff, []byte(binaryDiff), 0o644); err != nil {
		t.Fatal(err)
	}
	stubEvalProvider(t, &stubProvider{}, nil)
	t.Setenv("GITHUB_STEP_SUMMARY", "")

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "assets/logo.png")
	testutil.AssertContains(t, output, "CHK004")
	testutil.AssertContains(t, output, "binary file: its contents were not evaluated")

	output, err = runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--format", "json")
	assertExit(t, err, exitOK)
	var out checkOutput
	if jsonErr := json.Unmarshal([]byte(output), &out); jsonErr != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", jsonErr, output)
	}
	if !out.OK || out.ExitCode != exitOK || len(out.Diagnostics) != 1 ||
		out.Diagnostics[0].Code != "CHK004" || out.Diagnostics[0].Path != "assets/logo.png" || out.Diagnostics[0].Severity != result.Warning {
		t.Errorf("output = %+v", out)
	}

	output, err = runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--format", "github")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "::warning file=assets/logo.png,title=strspc CHK004::binary file: its contents were not evaluated")
}

// A violation still fails the run with the warning beside it.
func TestCheckBinaryWarningKeepsViolationExit(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	if err := os.WriteFile(diff, []byte(binaryDiff), 0o644); err != nil {
		t.Fatal(err)
	}
	stubEvalProvider(t, &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": violatedResponse("Run has no doc comment"),
	}}, nil)
	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitViolations)
	testutil.AssertContains(t, output, "CHK004")
}

// A generated diff warns about the file it reports as binary, and a path
// with a control character is escaped in the text output.
func TestCheckWarnsAboutGeneratedBinary(t *testing.T) {
	t.Setenv("GITHUB_BASE_REF", "") // a CI pull request run sets it: diff against HEAD
	dir := setupVerifyRepo(t, "claude")
	name := "logo\x1b.bin"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("\xff\x00one\n"), 0o644); err != nil {
		t.Skipf("file name not allowed here: %v", err)
	}
	gitRun(t, dir, "add", name)
	gitRun(t, dir, "commit", "-q", "-m", "logo")
	writeFile(t, dir, name, "\xff\x00two\n")
	stubEvalProvider(t, &stubProvider{}, nil)

	output, err := runCheckCmd(t, dir, "--no-cache")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "CHK004")
	testutil.AssertContains(t, output, `logo\x1b.bin`)
	if strings.Contains(output, "\x1b.bin") {
		t.Errorf("the control character went out raw:\n%q", output)
	}
}

// A static-only run reads no diff, so it warns about no binary file.
func TestCheckStaticOnlyNoBinaryWarning(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	if err := os.WriteFile(diff, []byte(binaryDiff), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--static-only")
	assertExit(t, err, exitOK)
	if strings.Contains(output, "CHK004") {
		t.Errorf("static-only run warned:\n%s", output)
	}
}

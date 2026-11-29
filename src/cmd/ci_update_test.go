package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

func runCIUpdateCmd(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	return testutil.ExecuteCommand(NewRootCmd(), append([]string{"ci", "update", dir}, args...)...)
}

func writeWorkflowFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	writeRefsFile(t, dir, rel, content)
}

// oldLint is the strspc-lint.yml an older ci init wrote, before the pull
// request notice (#418), with a pin, a custom path and branch.
func oldLint() string {
	in := ciInputs{Ref: "v1", RealmPath: "specs/", Branch: "develop", CLIVersion: "1.40.0", KeyEnv: ciKeySecret()}
	return strings.Replace(renderCIWorkflow(reusableLint, &in), prHeadNotice+"\n", "", 1)
}

// oldCheck is the strspc-check.yml of the first ci init: no notice, no
// STRSPC_GITHUB_TOKEN, and its key secret.
var oldCheck = `name: strspc check

on:
  push:
    branches: [main]
  pull_request:
    branches: [main]

permissions:
  contents: read

jobs:
  check:
    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1
    permissions:
      contents: read
      pull-requests: read
    secrets:
      # Optional: without it the job runs structural checks only.
      ` + ciKeySecret() + `: ${{ secrets.` + ciKeySecret() + ` }}
`

// A workflow from an older ci init gets only what the template changed: the
// notice. Its pin, ref, path and branch are kept.
func TestCIUpdateOlderTemplate(t *testing.T) {
	dir := t.TempDir()
	writeWorkflowFile(t, dir, lintWF, oldLint())

	out, err := runCIUpdateCmd(t, dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Updated "+lintWF)
	want := renderCIWorkflow(reusableLint, &ciInputs{Ref: "v1", RealmPath: "specs/", Branch: "develop", CLIVersion: "1.40.0"})
	if got := readFile(t, filepath.Join(dir, lintWF)); got != want {
		t.Errorf("updated file:\n%s\nwant:\n%s", got, want)
	}

	// Run again: nothing to do.
	out, err = runCIUpdateCmd(t, dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, lintWF+" is current")
	testutil.AssertContains(t, out, "The workflows are current")
}

// The first check template lacked STRSPC_GITHUB_TOKEN: ci update adds it and
// the notice, and keeps the rest.
func TestCIUpdateOldestCheckTemplate(t *testing.T) {
	dir := t.TempDir()
	writeWorkflowFile(t, dir, checkWF, oldCheck)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./x/\n    scope: local\n")
	before := readFile(t, filepath.Join(dir, ".strspc", "config.yaml"))

	if out, err := runCIUpdateCmd(t, dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := renderCIWorkflow(reusableCheck, &ciInputs{Ref: "v1", Branch: "main", KeyEnv: ciKeySecret()})
	if got := readFile(t, filepath.Join(dir, checkWF)); got != want {
		t.Errorf("updated file:\n%s\nwant:\n%s", got, want)
	}
	if got := readFile(t, filepath.Join(dir, ".strspc", "config.yaml")); got != before {
		t.Error("ci update changed .strspc/config.yaml")
	}
}

// --cli-version, --rules-path and --workflow-ref replace their input; without
// them each is kept.
func TestCIUpdateOverrides(t *testing.T) {
	dir := ciInitRepo(t, true, "--cli-version", "1.40.0")
	if out, err := runCIUpdateCmd(t, dir, "--cli-version", "latest", "--rules-path", "rules/", "--workflow-ref", "v2"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wf, err := parseCIWorkflow(lintWF, []byte(readFile(t, filepath.Join(dir, lintWF))))
	if err != nil || wf == nil || wf.CLIVersion != "latest" || wf.Ref != "v2" || wf.RealmPath != "rules/" {
		t.Errorf("updated: %+v, %v", wf, err)
	}
	for _, args := range [][]string{{"--cli-version", "v1.2.3"}, {"--rules-path", "a b"}, {"--workflow-ref", "-x"}} {
		_, err := runCIUpdateCmd(t, dir, args...)
		assertExit(t, err, exitConfig)
	}
}

// A file shaped like ci init's that holds edits of its own is never
// overwritten: ci update prints the difference and names ci init --force.
func TestCIUpdateRefusesHandEdits(t *testing.T) {
	cases := map[string]func(string) string{
		"an extra input": func(s string) string {
			return strings.Replace(s, "      strict: true\n", "      strict: true\n      refs: true\n", 1)
		},
		"a changed input": func(s string) string { return strings.Replace(s, "strict: true", "strict: false", 1) },
		"an extra key": func(s string) string {
			return strings.Replace(s, "    permissions:\n", "    concurrency: x\n    permissions:\n", 1)
		},
		"a comment":    func(s string) string { return strings.Replace(s, "jobs:\n", "# ours\njobs:\n", 1) },
		"two branches": func(s string) string { return strings.Replace(s, "branches: [main]", "branches: [main, next]", 1) },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			dir := ciInitRepo(t, true)
			path := filepath.Join(dir, lintWF)
			edited := edit(readFile(t, path))
			if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := runCIUpdateCmd(t, dir)
			assertExit(t, err, exitViolations)
			testutil.AssertContains(t, out, lintWF+": not updated")
			testutil.AssertContains(t, out, "strspc ci init --force")
			testutil.AssertContains(t, out, "--- "+lintWF)
			if got := readFile(t, path); got != edited {
				t.Error("the edited file was overwritten")
			}
		})
	}
}

// A file named as ci init's that isn't one, or isn't YAML, or holds a value
// ci init wouldn't write, is refused too.
func TestCIUpdateRefusesUnrecognised(t *testing.T) {
	for name, content := range map[string]string{
		"not ci init's": "name: mine\njobs:\n  a:\n    runs-on: x\n",
		"not YAML":      "jobs: [\n",
		"unsafe ref":    strings.Replace(renderCIWorkflow(reusableLint, &ciInputs{Ref: "v1", RealmPath: "rules/", Branch: "main"}), "@v1", "@'x y'", 1),
		"two key secrets": strings.Replace(renderCIWorkflow(reusableCheck, &ciInputs{Ref: "v1", Branch: "main", KeyEnv: "FIRST"}),
			"      FIRST: "+secretRef("FIRST")+"\n", "      FIRST: "+secretRef("FIRST")+"\n      SECOND: "+secretRef("SECOND")+"\n", 1),
		"bad pin": renderCIWorkflow(reusableLint, &ciInputs{Ref: "v1", RealmPath: "rules/", Branch: "main", CLIVersion: "1.x"}),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := lintWF
			if strings.Contains(content, "strspc-check.yml") {
				file = checkWF
			}
			writeWorkflowFile(t, dir, file, content)
			out, err := runCIUpdateCmd(t, dir)
			assertExit(t, err, exitViolations)
			testutil.AssertContains(t, out, "not updated")
			if got := readFile(t, filepath.Join(dir, file)); got != content {
				t.Error("the file was overwritten")
			}
		})
	}
}

// --dry-run and --check print the change and write nothing; --check exits 1
// while an update is due, and 0 once the workflows are current.
func TestCIUpdateDryRunAndCheck(t *testing.T) {
	for _, flag := range []string{"--dry-run", "--check"} {
		t.Run(flag, func(t *testing.T) {
			dir := t.TempDir()
			writeWorkflowFile(t, dir, lintWF, oldLint())
			before := readFile(t, filepath.Join(dir, lintWF))
			out, err := runCIUpdateCmd(t, dir, flag)
			if flag == "--check" {
				assertExit(t, err, exitViolations)
				testutil.AssertContains(t, err.Error(), "out of date")
			} else if err != nil {
				t.Fatal(err)
			}
			testutil.AssertContains(t, out, lintWF+": out of date")
			testutil.AssertContains(t, out, "+# This check runs on pull_request")
			if got := readFile(t, filepath.Join(dir, lintWF)); got != before {
				t.Errorf("%s wrote the file", flag)
			}
		})
	}
	dir := ciInitRepo(t, true)
	out, err := runCIUpdateCmd(t, dir, "--check")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "The workflows are current")
}

// Without a workflow ci init wrote there is nothing to update; hand-written
// workflows under other names are never read.
func TestCIUpdateNothingToUpdate(t *testing.T) {
	dir := t.TempDir()
	writeWorkflowFile(t, dir, ".github/workflows/ci.yml", "name: strspc lint\njobs:\n  rules:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@main\n")
	out, err := runCIUpdateCmd(t, dir)
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "No workflow strspc ci init wrote")
}

// A write that fails is an error, and leaves the other files.
func TestCIUpdateWriteError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	dir := t.TempDir()
	writeWorkflowFile(t, dir, lintWF, oldLint())
	if err := os.Chmod(filepath.Join(dir, lintWF), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, lintWF), 0o644) })
	_, err := runCIUpdateCmd(t, dir)
	if err == nil || !strings.Contains(err.Error(), "writing "+lintWF) {
		t.Errorf("err = %v, want a write error", err)
	}
}

func TestDiffLines(t *testing.T) {
	var b bytes.Buffer
	writeUnifiedDiff(&b, "f", "a\nb\nc\nd\ne\nf\ng\n", "a\nB\nc\nd\ne\nf\ng\nh\n")
	got := b.String()
	for _, want := range []string{"--- f\n", "+++ f (ci init)\n", " a\n-b\n+B\n c\n d\n", " f\n g\n+h\n"} {
		testutil.AssertContains(t, got, want)
	}
	testutil.AssertNotContains(t, got, " e\n e") // only context near a change
}

// secretRef is the expression a workflow passes a repository secret with.
func secretRef(name string) string { return "${{ " + "secrets." + name + " }}" }

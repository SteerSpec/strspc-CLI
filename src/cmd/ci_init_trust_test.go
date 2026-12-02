package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"gopkg.in/yaml.v3"
)

// writeRealmRepo makes dir a realm repository for ci init.
func writeRealmRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules", "realm.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeWorkflow writes a workflow file under dir/.github/workflows.
func writeWorkflow(t *testing.T, dir, name, content string) {
	t.Helper()
	wfDir := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The generated workflows that gate pull requests, lint for a realm and check
// for a consumer, say that the pull request they gate controls them, and how
// to make them trustworthy. The comment keeps each file a valid workflow.
func TestCIInitWorkflowsSayThePRControlsThem(t *testing.T) {
	for kind, file := range map[string]string{"realm": "strspc-lint.yml", "consumer": "strspc-check.yml"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if kind == "realm" {
				writeRealmRepo(t, dir)
			}
			if _, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			wf := readFile(t, filepath.Join(dir, ".github", "workflows", file))
			for _, want := range []string{
				"# This check runs on pull_request, from the pull request's own head",
				"can change or delete this file",
				"protected-paths in\n# SteerSpec/strspc-pr-review",
				"code-owner review of .github/",
				"require SteerSpec/.github's strspc-required.yml in an\n# organization ruleset",
				"strspc ci gate",
				gateSetupURL,
			} {
				testutil.AssertContains(t, wf, want)
			}
			var doc map[string]any
			if err := yaml.Unmarshal([]byte(wf), &doc); err != nil || doc["jobs"] == nil || doc["on"] == nil {
				t.Fatalf("not a workflow: %v\n%s", err, wf)
			}
		})
	}
}

// The strspc-pr-review hint is given for a consumer repository too.
func TestCIInitHintsForConsumer(t *testing.T) {
	dir := t.TempDir()
	writeWorkflow(t, dir, "auto-approve.yml", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-pr-review@v1\n")
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	testutil.AssertContains(t, out, ".github/workflows/** to its protected-paths")
	testutil.AssertContains(t, out, "strspc-check.yml")
}

// After writing, ci init hints at protecting the workflows when the
// repository already runs strspc-pr-review, and only then.
func TestCIInitHintsWhenPRReviewRuns(t *testing.T) {
	const action = "jobs:\n  approve:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: SteerSpec/strspc-pr-review@v1\n"
	cases := []struct {
		name     string
		workflow string // "" for none
		file     string
		want     bool
	}{
		{"no workflows", "", "", false},
		{"an action step", action, "auto-approve.yml", true},
		{"a reusable workflow, other case, .yaml", "jobs:\n  approve:\n    uses: steerspec/STRSPC-PR-REVIEW/.github/workflows/x.yml@main\n", "review.yaml", true},
		{"named in a comment only", "# uses: SteerSpec/strspc-pr-review@v1\njobs:\n  a:\n    runs-on: x\n    steps:\n      - run: echo\n", "other.yml", false},
		{"another repository", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-pr-review-fork@v1\n", "other.yml", false},
		{"not YAML", "jobs: [\n", "broken.yml", false},
		{"not a workflow file", action, "notes.txt", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeRealmRepo(t, dir)
			if tc.workflow != "" {
				writeWorkflow(t, dir, tc.file, tc.workflow)
			}
			out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", dir)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := strings.Contains(out, ".github/workflows/** to its protected-paths"); got != tc.want {
				t.Errorf("hint printed = %v, want %v:\n%s", got, tc.want, out)
			}
		})
	}
}

// --dry-run writes nothing, so it gives no hint either.
func TestCIInitDryRunGivesNoHint(t *testing.T) {
	dir := t.TempDir()
	writeRealmRepo(t, dir)
	writeWorkflow(t, dir, "auto-approve.yml", "jobs:\n  a:\n    steps:\n      - uses: SteerSpec/strspc-pr-review@v1\n")
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "init", "--dry-run", dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	testutil.AssertNotContains(t, out, "protected-paths, so")
}

func TestHasPRReviewCallerEdgeCases(t *testing.T) {
	if hasPRReviewCaller(filepath.Join(t.TempDir(), "missing")) {
		t.Error("a missing directory has no caller")
	}
	dir := t.TempDir()
	writeWorkflow(t, dir, "big.yml", "jobs:\n  a:\n    uses: SteerSpec/strspc-pr-review/x.yml@v1\n"+strings.Repeat("#", maxWorkflowFile))
	if hasPRReviewCaller(dir) {
		t.Error("a workflow file over the size limit is skipped")
	}
	target := filepath.Join(t.TempDir(), "outside.yml")
	if err := os.WriteFile(target, []byte("jobs:\n  a:\n    uses: SteerSpec/strspc-pr-review/x.yml@v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, ".github", "workflows", "link.yml")); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	if hasPRReviewCaller(dir) {
		t.Error("a linked workflow file is skipped")
	}
}

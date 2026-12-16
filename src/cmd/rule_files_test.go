package cmd

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
)

// editedSpy records the edited rules of every batch it is sent.
type editedSpy struct {
	*batchStubProvider
	mu     sync.Mutex
	edited []ruleeval.EditedRule
	diffs  []string
}

func (s *editedSpy) EvaluateBatch(ctx context.Context, req ruleeval.BatchRequest) (*ruleeval.BatchResponse, error) { //nolint:gocritic // ruleeval.BatchProvider signature
	s.mu.Lock()
	s.edited = append(s.edited, req.Edited...)
	s.diffs = append(s.diffs, req.Diff)
	s.mu.Unlock()
	return s.batchStubProvider.EvaluateBatch(ctx, req)
}

// A diff that edits a rule of the project's rule files reaches the evaluator
// (SPCFGSRC-004), with the rule as the diff leaves it as context: the
// recording wrapper passes Edited through.
func TestCheckSendsEditedRuleAsContext(t *testing.T) {
	// The working tree against HEAD, whatever a CI run's environment says.
	t.Setenv("GITHUB_BASE_REF", "")
	dir, _ := setupCheckProject(t, "claude", []string{"I"})
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "rules/TST.json", strings.Replace(checkEntityJSON,
		"Errors must be wrapped with context.", "Errors must be wrapped with %w and context.", 1))

	spy := &editedSpy{batchStubProvider: &batchStubProvider{}}
	stubEvalProvider(t, spy, nil)
	out, err := runCheckCmd(t, dir, "--no-cache", "--verbose")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "rule files: 1 rule(s) the diff edits go with it as context")

	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.diffs) == 0 || !strings.Contains(spy.diffs[0], "rules/TST.json") {
		t.Fatalf("the rule file is not in the diff: %q", spy.diffs)
	}
	var found bool
	for _, e := range spy.edited {
		if e.Path == "rules/TST.json" && e.Rule.ID == "TST-002" && strings.Contains(e.Rule.Body, "%w") {
			found = true
		}
	}
	if !found {
		t.Errorf("edited = %+v, want TST-002 of rules/TST.json as the diff leaves it", spy.edited)
	}
}

// --staged reads a rule file's head side from the index.
func TestCheckRuleFilesStagedFromIndex(t *testing.T) {
	dir, _ := setupCheckProject(t, "claude", []string{"I"})
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	staged := strings.Replace(checkEntityJSON, "Errors must be wrapped with context.", "Errors must be wrapped.", 1)
	writeFile(t, dir, "rules/TST.json", staged)
	gitRun(t, dir, "add", "rules/TST.json")
	writeFile(t, dir, "rules/TST.json", checkEntityJSON) // the working tree differs

	spy := &editedSpy{batchStubProvider: &batchStubProvider{}}
	stubEvalProvider(t, spy, nil)
	_, err := runCheckCmd(t, dir, "--no-cache", "--staged")
	assertExit(t, err, exitOK)
	spy.mu.Lock()
	defer spy.mu.Unlock()
	var found bool
	for _, e := range spy.edited {
		if e.Rule.ID == "TST-002" && e.Rule.Body == "Errors must be wrapped." {
			found = true
		}
	}
	if !found {
		t.Errorf("edited = %+v, want TST-002 as staged", spy.edited)
	}
}

// A diff file can come from any pair of commits: its edited rules go without
// context, since the head side isn't known.
func TestCheckDiffFileSendsNoRuleContext(t *testing.T) {
	dir, _ := setupCheckProject(t, "claude", []string{"I"})
	diff := filepath.Join(dir, "rules.diff")
	writeText(t, diff, "diff --git a/rules/TST.json b/rules/TST.json\n--- a/rules/TST.json\n+++ b/rules/TST.json\n"+
		"@@ -184 +184 @@\n-      \"body\": \"Errors must be wrapped.\",\n+      \"body\": \"Errors must be wrapped with context.\",\n")

	spy := &editedSpy{batchStubProvider: &batchStubProvider{}}
	stubEvalProvider(t, spy, nil)
	out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--verbose")
	assertExit(t, err, exitOK)
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.edited) != 0 || strings.Contains(out, "go with it as context") {
		t.Errorf("a diff file got rule context: %+v\n%s", spy.edited, out)
	}
	if len(spy.diffs) == 0 || !strings.Contains(spy.diffs[0], "rules/TST.json") {
		t.Errorf("the rule file is not in the diff: %q", spy.diffs)
	}
}

// rule verify leaves out the owner's file of an inherited rule it verifies:
// the input names the owner by its qualified ID, dev.lib:ACCT, and the file
// is found in the dependency the source realm resolves.
func TestRuleVerifyLeavesOutInheritedRuleOwnerFile(t *testing.T) {
	t.Setenv("GITHUB_BASE_REF", "")
	dir, _ := setupInheritProject(t, "claude", "./rules/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
	writeFile(t, dir, "src/main.go", "package main\n")
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	stubEvalProvider(t, nil, errors.New("dry run"))

	out, err := runVerifyCmd(t, "ACCT-002", "--project", dir, "--dry-run", "--verbose")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "lib/ACCT.json left out: it holds a rule being verified")
	if strings.Contains(out, "rules/SAVACCT.json left out") {
		t.Errorf("the inheriting entity's file was left out too:\n%s", out)
	}
}

// An EUID is unique within its realm only: verifying a rule of one source
// leaves out that source's entity file, not another source's file of the
// same EUID. Rule resolution refuses one EUID in two sources (RSV005), so the
// run is built by hand.
func TestRuleVerifyLeavesOutOnlyTheVerifiedSourceFile(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, repo, "rules/TST.json", "{}\n")
	writeFile(t, repo, "specs/TST.json", "{}\n")
	tst := &entity.File{Entity: entity.Entity{ID: "TST"}}
	r := &verifyRun{
		checkRun: &checkRun{repoDir: repo, cwd: repo, resolved: []*ruleresolve.ResolvedFile{
			{File: tst, Origin: ruleresolve.SourceEntry{Source: "./rules/"}, Path: filepath.Join(repo, "rules", "TST.json"), ResolvedSource: filepath.Join(repo, "rules")},
			{File: tst, Origin: ruleresolve.SourceEntry{Source: "./specs/"}, Path: filepath.Join(repo, "specs", "TST.json"), ResolvedSource: filepath.Join(repo, "specs")},
		}},
		files: []ruleeval.File{{Path: "rules/TST.json"}, {Path: "specs/TST.json"}, {Path: "src/main.go"}},
	}
	r.dropVerifiedRuleFiles([]ruleeval.RuleInput{{Rule: entity.Rule{ID: "TST-001"}, EntityID: "TST", Source: "rules/"}})
	if got := strings.Join(pathsOf(r.files), ","); got != "specs/TST.json,src/main.go" {
		t.Errorf("files = %s, want specs/TST.json kept and rules/TST.json left out", got)
	}
}

// rule verify leaves out the file of the rules it verifies, whose text quotes
// what they forbid, and reads the other rule files.
func TestRuleVerifyLeavesOutVerifiedRuleFile(t *testing.T) {
	dir := setupVerifyRepo(t, "claude")
	other := strings.ReplaceAll(strings.ReplaceAll(checkEntityJSON, `"TST`, `"OTH`), `"id": "TST"`, `"id": "OTH"`)
	writeFile(t, dir, "rules/OTH.json", other)
	gitRun(t, dir, "add", "rules/OTH.json")
	stubEvalProvider(t, nil, errors.New("dry run"))

	out, err := runVerifyCmd(t, "TST-001", "--project", dir, "--dry-run", "--format", "json", "--verbose")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "rules/TST.json left out: it holds a rule being verified")
	start := strings.Index(out, "{")
	if start < 0 {
		t.Fatalf("no JSON report:\n%s", out)
	}
	vo := decodeVerify(t, out[start:])
	if vo.Estimate.Files != 4 {
		t.Errorf("files = %d, want 4: rules/OTH.json read, rules/TST.json left out", vo.Estimate.Files)
	}
}

package cmd

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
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

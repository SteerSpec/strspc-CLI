package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/evalcache"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"
)

// reportingProvider is a stub that also names its model and reports usage,
// as the real Claude provider does.
type reportingProvider struct {
	stubProvider
	model string
	usage ruleeval.Usage
}

func (p *reportingProvider) Model() string         { return p.model }
func (p *reportingProvider) PromptVersion() string { return "test" }
func (p *reportingProvider) Usage() ruleeval.Usage { return p.usage }

func TestCheckConfigLoadErrors(t *testing.T) {
	const tail = "evaluator:\n  provider: null\n"
	tests := []struct {
		name, config, want string
		loose              bool // past a schema that allows any mapping
	}{
		{"unparsable YAML", "rules: [\n", "parsing config.yaml", false},
		{"unknown scope", "rules:\n  - source: ./rules/\n    scope: everywhere\n" + tail, "/rules/0/scope", false},
		{"unknown scope past the schema", "rules:\n  - source: ./rules/\n    scope: everywhere\n" + tail, "invalid scope", true},
		{"bad cache ttl", "rules:\n  - source: ./rules/\n    scope: global\n" + tail + "cache:\n  ttl: forever\n", "parsing cache.ttl", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.loose {
				allowAnyConfig(t)
			}
			dir := t.TempDir()
			writeRawCheckConfig(t, dir, tt.config)
			_, err := runCheckCmd(t, dir)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), tt.want)
		})
	}
}

func TestCheckModelWithControlCharactersRefused(t *testing.T) {
	t.Run("provider from the flag", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		stubEvalProvider(t, &stubProvider{}, nil)
		_, err := runCheckCmd(t, dir, "--diff-file", diff, "--provider", "cla\x07ude")
		assertExit(t, err, exitConfig)
		testutil.AssertContains(t, err.Error(), "evaluator.provider")
	})
	t.Run("from the flag", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		stubEvalProvider(t, &stubProvider{}, nil)
		_, err := runCheckCmd(t, dir, "--diff-file", diff, "--model", "m\x1b[2J")
		assertExit(t, err, exitConfig)
		testutil.AssertContains(t, err.Error(), "evaluator.model")
	})
	t.Run("named by the provider", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		stubEvalProvider(t, &reportingProvider{model: "m\x07"}, nil)
		_, err := runCheckCmd(t, dir, "--diff-file", diff)
		assertExit(t, err, exitConfig)
		testutil.AssertContains(t, err.Error(), "evaluator.model")
	})
}

func TestCheckProviderConstructionOutcomes(t *testing.T) {
	t.Run("static provider", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		stubEvalProvider(t, nil, providers.ErrStatic)
		out, err := runCheckCmd(t, dir, "--diff-file", diff)
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "(static-only)")
	})
	t.Run("other error", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		stubEvalProvider(t, nil, errors.New("bad effort"))
		_, err := runCheckCmd(t, dir, "--diff-file", diff)
		assertExit(t, err, exitConfig)
		// The stub wraps the error it is given (CONV-004).
		testutil.AssertContains(t, err.Error(), `configuring evaluator "claude": provider claude: bad effort`)
	})
}

// The JSON report names the provider's model and carries its usage, and the
// verbose lines describe the run.
func TestCheckJSONReportsProviderModelAndUsage(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, &reportingProvider{model: "claude-test", usage: ruleeval.Usage{Requests: 2, InputTokens: 10}}, nil)
	out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--format", "json", "--verbose")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "evaluator: claude model=claude-test")
	testutil.AssertContains(t, out, "usage: 2 request(s)")
	start := strings.Index(out, "{")
	if start < 0 {
		t.Fatalf("no JSON document in output:\n%s", out)
	}
	var doc checkOutput
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if doc.Model != "claude-test" || doc.Usage == nil || doc.Usage.Requests != 2 {
		t.Errorf("model = %q, usage = %+v; want claude-test with 2 requests", doc.Model, doc.Usage)
	}
}

func TestCheckJSONWriteFailure(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)
	root := NewRootCmd()
	root.SetOut(failingWriter{})
	root.SetErr(&strings.Builder{})
	root.SetArgs([]string{"check", dir, "--format", "json"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "writing JSON output") || !strings.Contains(err.Error(), "broken pipe") {
		t.Errorf("error %v, want the JSON write failure", err)
	}
	// 4, not 1: 1 means a rule was violated.
	assertExit(t, err, exitOutput)
}

func TestCheckUnloadableRealmManifest(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)
	if err := os.WriteFile(filepath.Join(dir, "rules", "realm.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runCheckCmd(t, dir)
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, out, "RR008")
	testutil.AssertContains(t, out, "cannot load realm.json")
}

func TestCheckMissingDiffFile(t *testing.T) {
	dir, _ := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, &stubProvider{}, nil)
	_, err := runCheckCmd(t, dir, "--diff-file", filepath.Join(dir, "missing.diff"))
	if err == nil {
		t.Fatal("expected an error for a missing diff file")
	}
	testutil.AssertContains(t, err.Error(), "missing.diff")
}

// A source naming the project directory itself is labelled "./".
func TestCheckSourceIsTheProjectDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "TST.json"), []byte(checkEntityJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCheckConfig(t, dir, "./", "null", nil, nil)
	out, err := runCheckCmd(t, dir)
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "Checked 4 rule(s) from 1 source(s)")
}

func TestCheckCacheStates(t *testing.T) {
	t.Run("unavailable", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		stubEvalProvider(t, &stubProvider{}, nil)
		if err := os.MkdirAll(filepath.Join(dir, ".strspc", "cache.db"), 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := runCheckCmd(t, dir, "--diff-file", diff)
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "evaluation cache unavailable")
	})
	t.Run("locked", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		stubEvalProvider(t, &stubProvider{}, nil)
		holder, err := evalcache.Open(context.Background(), filepath.Join(dir, ".strspc", "cache.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Close() }()
		out, err := runCheckCmd(t, dir, "--diff-file", diff)
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "locked by another process")
	})
	t.Run("expired entries are pruned", func(t *testing.T) {
		dir, diff := setupCheckProject(t, "claude", []string{"I"})
		p := &batchStubProvider{stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
			"TST-001": {Verdict: ruleeval.Compliant, Explanation: "ok"},
		}}}
		stubEvalProvider(t, p, nil)
		cfg := "rules:\n  - source: ./rules/\n    scope: global\nevaluator:\n  provider: claude\ncache:\n  ttl: 1ns\nfail_on: [I]\n"
		writeRawCheckConfig(t, dir, cfg)
		if _, err := runCheckCmd(t, dir, "--diff-file", diff); exitCodeOf(err) != exitOK {
			t.Fatalf("first run: %v", err)
		}
		out, err := runCheckCmd(t, dir, "--diff-file", diff, "--verbose")
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "cache: pruned")
	})
}

// A GITHUB_STEP_SUMMARY that can't be written is a warning; the annotations
// are still printed and the exit code is unchanged.
func TestCheckGitHubStepSummaryUnwritable(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)
	t.Setenv("GITHUB_STEP_SUMMARY", t.TempDir())
	out, err := runCheckCmd(t, dir, "--format", "github")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "writing GITHUB_STEP_SUMMARY")
	testutil.AssertContains(t, out, "Checked 4 rule(s)")
}

// SPCFGFAIL-003: a rule in a fail_on state that is sent to the evaluator and
// gets no result counts as violated; one in another state stays a warning.
func TestCheckUnjudgedFailOnRuleIsViolated(t *testing.T) {
	cases := map[string]struct {
		errFor   string
		wantExit int
		wantSev  string
	}{
		"Implemented rule, in fail_on":   {"TST-001", exitViolations, "[error] RE002"},
		"Published rule, not in fail_on": {"TST-002", exitOK, "[warning] RE002"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			stubEvalProvider(t, &stubProvider{errFor: map[string]error{tc.errFor: errors.New("timeout")}}, nil)
			out, err := runCheckCmd(t, dir, "--diff-file", diff)
			assertExit(t, err, tc.wantExit)
			testutil.AssertContains(t, out, tc.wantSev)
			testutil.AssertContains(t, out, tc.errFor)
		})
	}
}

// droppingBatchProvider answers a batch as a partly evaluated one: no verdict
// for the rules in drop, and a non-fatal error for the entity.
type droppingBatchProvider struct {
	stubProvider
	drop map[string]bool
}

func (b *droppingBatchProvider) EvaluateBatch(ctx context.Context, req ruleeval.BatchRequest) (*ruleeval.BatchResponse, error) { //nolint:gocritic // ruleeval.BatchProvider signature
	out := &ruleeval.BatchResponse{Verdicts: map[string]*ruleeval.EvalResponse{}, Errors: []error{errors.New("hunk over the input budget")}}
	for i := range req.Inputs {
		rule := req.Inputs[i].Rule
		if b.drop[rule.ID] {
			continue
		}
		v, err := b.Evaluate(ctx, ruleeval.EvalRequest{Rule: rule, Diff: req.Diff})
		if err != nil {
			return nil, fmt.Errorf("evaluate %s: %w", rule.ID, err)
		}
		out.Verdicts[rule.ID] = v
	}
	return out, nil
}

// SPCFGFAIL-003 with a partly answered batch: whichever rule a part left
// without a verdict, the batch's verdicts that clear a rule are no result,
// so its rule in a fail_on state fails the check, with its entity's RE002;
// the RE002 of a rule outside fail_on stays a warning.
func TestCheckPartialBatchFailOnRule(t *testing.T) {
	cases := map[string]struct {
		drop    string
		wantSev string // of the dropped rule's own RE002
	}{
		"fail_on rule left without a verdict":  {"TST-001", "[error]"},
		"only a rule outside fail_on left out": {"TST-002", "[warning]"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			stubEvalProvider(t, &droppingBatchProvider{drop: map[string]bool{tc.drop: true}}, nil)
			out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
			assertExit(t, err, exitViolations)
			testutil.AssertContains(t, out, "[error] RE002: evaluation incomplete for entity TST")
			testutil.AssertContains(t, out, tc.wantSev+" RE002: evaluation failed for rule "+tc.drop)
			testutil.AssertContains(t, out, "[error] RE002: evaluation failed for rule TST-001")
		})
	}
}

// The decision is made from what the provider returned, not from the RE002
// messages: an unjudged rule in a fail_on state that no RE002 names gets an
// error of its own; one judged, or served from the cache, gets none.
func TestUnjudgedFailOnFromVerdicts(t *testing.T) {
	inputs := []ruleeval.RuleInput{
		{EntityID: "A", Rule: entity.Rule{ID: "A-001", State: "I"}},
		{EntityID: "B", Rule: entity.Rule{ID: "A-001", State: "I"}}, // same ID, another Realm
		{EntityID: "A", Rule: entity.Rule{ID: "A-002", State: "P"}},
		{EntityID: "C", Rule: entity.Rule{ID: "C-001", State: "I"}},
	}
	rec := newVerdictRecorder()
	rec.record("A", "A-001", &ruleeval.EvalResponse{Verdict: ruleeval.Compliant})
	rec.record("B", "A-001", nil)
	rec.record("A", "A-002", nil)
	// C-001 never reached the provider: a cache hit.
	got := unjudgedFailOn(inputs, []string{"I"}, nil, rec, map[string]int{"C-001": 1})
	if len(got) != 1 || got[0].EntityID != "B" {
		t.Fatalf("unjudged = %+v, want B's A-001 alone", got)
	}
	diags := failUnjudged(nil, got, inputs)
	if len(diags) != 1 || diags[0].Severity != result.Error || !strings.Contains(diags[0].Message, "SPCFGFAIL-003") {
		t.Errorf("diagnostics = %+v, want one SPCFGFAIL-003 error", diags)
	}
	// Without the cache hit, C-001 is unjudged too.
	if got := unjudgedFailOn(inputs, []string{"I"}, nil, rec, nil); len(got) != 2 {
		t.Errorf("unjudged = %+v, want B's A-001 and C-001", got)
	}
}

// partAnsweredBatchProvider answers a batch as one split in parts where a
// part gave no verdict for the rules in missing: they keep the verdict of
// the other parts, and the batch names them in its errors, as the Claude
// provider does.
type partAnsweredBatchProvider struct {
	stubProvider
	missing map[string]bool
}

func (b *partAnsweredBatchProvider) EvaluateBatch(ctx context.Context, req ruleeval.BatchRequest) (*ruleeval.BatchResponse, error) { //nolint:gocritic // ruleeval.BatchProvider signature
	out := &ruleeval.BatchResponse{Verdicts: map[string]*ruleeval.EvalResponse{}}
	for i := range req.Inputs {
		rule := req.Inputs[i].Rule
		v, err := b.Evaluate(ctx, ruleeval.EvalRequest{Rule: rule, Diff: req.Diff})
		if err != nil {
			return nil, fmt.Errorf("evaluate %s: %w", rule.ID, err)
		}
		out.Verdicts[rule.ID] = v
		if b.missing[rule.ID] {
			out.Errors = append(out.Errors, fmt.Errorf("provider returned no verdict for rule %s in chunk 2 of 2", rule.ID))
		}
	}
	return out, nil
}

// SPCFGFAIL-003: a batch that reports a partial failure may have judged its
// rules on part of the diff only, so none of its verdicts that clears a rule
// is a result; a violation found in the parts judged stands, and rules
// outside fail_on stay warnings.
func TestCheckPartlyJudgedFailOnRule(t *testing.T) {
	cases := map[string]struct {
		missing  string
		verdict  ruleeval.Verdict
		wantExit int
		wantText string
	}{
		"compliant in one part, none in the other": {"TST-001", ruleeval.Compliant, exitViolations, "SPCFGFAIL-003"},
		"violated in one part, none in the other":  {"TST-001", ruleeval.Violated, exitViolations, "RE001"},
		"a rule outside fail_on":                   {"TST-002", ruleeval.Compliant, exitViolations, "SPCFGFAIL-003"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			p := &partAnsweredBatchProvider{
				stubProvider: stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
					tc.missing: {Verdict: tc.verdict, Explanation: "judged on part"},
				}},
				missing: map[string]bool{tc.missing: true},
			}
			stubEvalProvider(t, p, nil)
			out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
			assertExit(t, err, tc.wantExit)
			testutil.AssertContains(t, out, tc.wantText)
		})
	}
}

// A verdict dropped from a partly failed batch is not cached: the next run
// sends the rule again, and when that fails too the rule is still unjudged.
func TestCheckPartlyJudgedVerdictNotCached(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, &partAnsweredBatchProvider{missing: map[string]bool{"TST-002": true}}, nil)
	out, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitViolations)
	testutil.AssertContains(t, out, "SPCFGFAIL-003")

	p := &stubProvider{errFor: map[string]error{"TST-001": errors.New("timeout")}}
	stubEvalProvider(t, p, nil)
	out, err = runCheckCmd(t, dir, "--diff-file", diff, "--verbose")
	assertExit(t, err, exitViolations)
	testutil.AssertContains(t, out, "evaluation failed for rule TST-001: timeout")
	if p.callCount() == 0 {
		t.Error("the second run sent nothing: the dropped verdicts were cached")
	}
}

// A cache hit names a rule ID alone, and an ID is unique within its Realm
// only: one hit for two unsent inputs of the same ID can't tell which it
// was for, so neither counts as judged; one hit each judges both.
func TestUnjudgedFailOnSharedIDCacheHit(t *testing.T) {
	inputs := []ruleeval.RuleInput{
		{EntityID: "A", Rule: entity.Rule{ID: "X-001", State: "I"}},
		{EntityID: "B", Rule: entity.Rule{ID: "X-001", State: "I"}},
	}
	rec := newVerdictRecorder() // neither was sent: both served from the cache, or not
	if got := unjudgedFailOn(inputs, []string{"I"}, nil, rec, map[string]int{"X-001": 1}); len(got) != 2 {
		t.Errorf("one hit for two inputs: unjudged = %+v, want both", got)
	}
	if got := unjudgedFailOn(inputs, []string{"I"}, nil, rec, map[string]int{"X-001": 2}); len(got) != 0 {
		t.Errorf("a hit each: unjudged = %+v, want none", got)
	}
	// Both unjudged: each entity gets its own error, and an RE002 naming the
	// shared ID can't stand for either.
	re002 := result.Diagnostic{Module: "rule-eval", Code: ruleeval.CodeProviderError, Severity: result.Warning, Message: "evaluation failed for rule X-001: timeout"}
	diags := failUnjudged([]result.Diagnostic{re002}, inputs, inputs)
	var errs []string
	for _, d := range diags {
		if d.Severity == result.Error {
			errs = append(errs, d.Message)
		}
	}
	if len(errs) != 2 || !strings.Contains(errs[0], "entity A") || !strings.Contains(errs[1], "entity B") {
		t.Errorf("errors = %q, want one for each entity", errs)
	}
}

// entityFailingProvider fails the rule ruleID of entity entityID alone.
type entityFailingProvider struct {
	stubProvider
	entityID, ruleID string
}

func (p *entityFailingProvider) Evaluate(ctx context.Context, req ruleeval.EvalRequest) (*ruleeval.EvalResponse, error) { //nolint:gocritic // ruleeval.Provider signature
	if req.EntityID == p.entityID && req.Rule.ID == p.ruleID {
		return nil, errors.New("timeout")
	}
	return p.stubProvider.Evaluate(ctx, req)
}

// End to end: an inherited rule keeps its ID under the inheriting entity, so
// the same rule ID is sent for two entities of two Realms. Judged under its
// owner and failed under the other, it fails the check, named by the entity
// it failed under: the RE002 naming the shared ID can't stand for it.
func TestCheckSharedIDJudgedInOneRealmOnly(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/")
	// lib/ local: its own copy of ACCT-002, out of the diff, is not
	// applicable by scope, and the inherited copy under SAVACCT is sent.
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: global\n  - source: ./lib/\n    scope: local\n"+
		"evaluator:\n  provider: claude\n  effort: low\ncache:\n  ttl: 24h\nfail_on: [I]\n")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
	stubEvalProvider(t, &entityFailingProvider{entityID: "SAVACCT", ruleID: "ACCT-002"}, nil)

	out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitViolations)
	testutil.AssertContains(t, out, "rule ACCT-002 of entity SAVACCT, in state I, got no result from the provider")
}

// countCodes counts the diagnostics of diags by code.
func countCodes(diags []result.Diagnostic) map[string]int {
	n := map[string]int{}
	for _, d := range diags {
		n[d.Code]++
	}
	return n
}

// strspc-manager's own RE002 or RE008 for a rule in fail_on stands for it:
// failUnjudged adds no second RE002. The diagnostics come from a real
// evaluator, so the messages matched are the manager's.
func TestFailUnjudgedKeepsManagerDiagnostic(t *testing.T) {
	inputs := []ruleeval.RuleInput{{EntityID: "A", Rule: entity.Rule{ID: "A-001", State: "I", Body: "MUST a."}}}
	evaluate := func(t *testing.T, ctx context.Context, failOn []string) []result.Diagnostic {
		t.Helper()
		var opts []ruleeval.Option
		if failOn != nil {
			opts = append(opts, ruleeval.WithFailOn(failOn))
		}
		ev, err := ruleeval.New(&stubProvider{errFor: map[string]error{"A-001": errors.New("timeout")}}, opts...)
		if err != nil {
			t.Fatal(err)
		}
		return ev.Evaluate(ctx, inputs, "diff --git a/x b/x\n+x\n").Diagnostics
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name     string
		ctx      context.Context
		failOn   []string
		code     string
		marked   bool // failUnjudged made the manager's warning an error
		wantRE02 int
	}{
		{"RE002 error", context.Background(), []string{"I"}, ruleeval.CodeProviderError, false, 1},
		{"RE008 error", cancelled, []string{"I"}, ruleeval.CodeRunStopped, false, 0},
		{"RE002 warning", context.Background(), nil, ruleeval.CodeProviderError, true, 1},
		{"RE008 warning", cancelled, nil, ruleeval.CodeRunStopped, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags := evaluate(t, tt.ctx, tt.failOn)
			if n := countCodes(diags); n[tt.code] != 1 {
				t.Fatalf("manager diagnostics = %+v, want one %s", diags, tt.code)
			}
			diags = failUnjudged(diags, inputs, inputs)
			n := countCodes(diags)
			if n[ruleeval.CodeProviderError] != tt.wantRE02 || n[tt.code] != 1 || len(diags) != 1 {
				t.Fatalf("diagnostics = %+v, want the manager's %s alone", diags, tt.code)
			}
			d := diags[0]
			if d.Severity != result.Error || strings.HasSuffix(d.Message, unjudgedMark) != tt.marked {
				t.Errorf("diagnostic = %+v, want an error, marked %v", d, tt.marked)
			}
		})
	}

	// A rule left unjudged that no diagnostic names still gets the CLI's RE002.
	diags := failUnjudged(nil, inputs, inputs)
	if len(diags) != 1 || diags[0].Code != ruleeval.CodeProviderError || diags[0].Severity != result.Error ||
		!strings.Contains(diags[0].Message, "rule A-001 of entity A, in state I, got no result from the provider") {
		t.Errorf("diagnostics = %+v, want the CLI's RE002", diags)
	}
}

// End to end: a provider error on a rule in fail_on gives exactly one RE002,
// the manager's.
func TestCheckProviderErrorOneRE002(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, &stubProvider{errFor: map[string]error{"TST-001": errors.New("timeout")}}, nil)
	out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitViolations)
	if n := strings.Count(out, "] RE002: "); n != 1 {
		t.Errorf("%d RE002 in the output, want 1:\n%s", n, out)
	}
	testutil.AssertContains(t, out, "[error] RE002: evaluation failed for rule TST-001: timeout")
	if strings.Contains(out, "got no result from the provider") {
		t.Errorf("the CLI added its own RE002:\n%s", out)
	}
}

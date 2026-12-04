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
		{"bad cache ttl", "rules:\n  - source: ./rules/\n    scope: local\n" + tail + "cache:\n  ttl: forever\n", "parsing cache.ttl", false},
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
		testutil.AssertContains(t, err.Error(), `configuring evaluator "claude": bad effort`)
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
		cfg := "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: claude\ncache:\n  ttl: 1ns\nfail_on: [I]\n"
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
			return nil, err
		}
		out.Verdicts[rule.ID] = v
	}
	return out, nil
}

// SPCFGFAIL-003 with a partly answered batch: a rule in a fail_on state left
// without a verdict fails the check, and so does its entity's RE002; when
// only rules outside fail_on are left, both stay warnings.
func TestCheckPartialBatchFailOnRule(t *testing.T) {
	cases := map[string]struct {
		drop     string
		wantExit int
		wantSev  string
	}{
		"fail_on rule left without a verdict":  {"TST-001", exitViolations, "[error]"},
		"only a rule outside fail_on left out": {"TST-002", exitOK, "[warning]"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			stubEvalProvider(t, &droppingBatchProvider{drop: map[string]bool{tc.drop: true}}, nil)
			out, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
			assertExit(t, err, tc.wantExit)
			testutil.AssertContains(t, out, tc.wantSev+" RE002: evaluation incomplete for entity TST")
			testutil.AssertContains(t, out, tc.wantSev+" RE002: evaluation failed for rule "+tc.drop)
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
	diags := failUnjudged(nil, got)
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
			return nil, err
		}
		out.Verdicts[rule.ID] = v
		if b.missing[rule.ID] {
			out.Errors = append(out.Errors, fmt.Errorf("provider returned no verdict for rule %s in chunk 2 of 2", rule.ID))
		}
	}
	return out, nil
}

// SPCFGFAIL-003: a verdict that a part of the diff didn't give covers only
// the rest, so for a rule in a fail_on state it is no result; a violation
// found in the parts judged stands, and an error naming no rule leaves the
// verdicts as returned.
func TestCheckPartlyJudgedFailOnRule(t *testing.T) {
	cases := map[string]struct {
		missing  string
		verdict  ruleeval.Verdict
		wantExit int
		wantText string
	}{
		"compliant in one part, none in the other": {"TST-001", ruleeval.Compliant, exitViolations, "SPCFGFAIL-003"},
		"violated in one part, none in the other":  {"TST-001", ruleeval.Violated, exitViolations, "RE001"},
		"a rule outside fail_on":                   {"TST-002", ruleeval.Compliant, exitOK, "RE002"},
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

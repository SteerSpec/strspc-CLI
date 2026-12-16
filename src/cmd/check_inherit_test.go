package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
)

// inheritRule is a rule of a test entity written by writeInheritEntity.
type inheritRule struct {
	id, state, overrides string
}

// writeInheritEntity writes an entity file named after euid.
func writeInheritEntity(t *testing.T, dir, euid, inherits string, rules ...inheritRule) {
	t.Helper()
	writeInheritFile(t, dir, euid, inheritEntityJSON(euid, inherits, "", rules...))
}

func writeInheritFile(t *testing.T, dir, euid, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, euid+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func inheritEntityJSON(euid, inherits, subEntities string, rules ...inheritRule) string {
	inheritsField := ""
	if inherits != "" {
		inheritsField = fmt.Sprintf(`, "inherits": %q`, inherits)
	}
	entries := make([]string, 0, len(rules))
	for _, r := range rules {
		overrides := ""
		if r.overrides != "" {
			overrides = fmt.Sprintf(`, "overrides": %q`, r.overrides)
		}
		entries = append(entries, fmt.Sprintf(`{"id": %q, "revision": 0, "state": %q, "body": "Rule %s.",`+
			` "added_by": "github:test", "added_at": "2026-01-01", "supersedes": null%s}`, r.id, r.state, r.id, overrides))
	}
	if subEntities == "" {
		subEntities = "[]"
	}
	return fmt.Sprintf(`{"$schema": "./_schema/entity.v1.schema.json",
  "entity": {"id": %q, "title": "Title %s", "description": "d"%s},
  "rule_set": {"version": "0.1.0", "timestamp": "2026-01-01T00:00:00Z", "hash": null},
  "rules": [%s], "notes": [], "sub_entities": %s}`, euid, euid, inheritsField, strings.Join(entries, ","), subEntities)
}

// withNote adds a note on ruleRef to an entity written by inheritEntityJSON.
func withNote(body, ruleRef, noteType, content string) string {
	note := fmt.Sprintf(`"notes": [{"id": "%s/01", "rule_ref": %q, "type": %q,`+
		` "content": %q, "added_by": "github:test", "added_at": "2026-01-01", "revision": 0}]`, ruleRef, ruleRef, noteType, content)
	return strings.Replace(body, `"notes": []`, note, 1)
}

func writeRealmManifest(t *testing.T, dir, id string, deps ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": %q, "title": "t", "version": "1.0.0"}, "dependencies": [%s]}`, id, strings.Join(deps, ","))
	if err := os.WriteFile(filepath.Join(dir, "realm.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setupInheritProject writes the realm dev.app in rules/ depending on the
// realm dev.lib in lib/, which holds ACCT with two Published rules. The
// config lists the given sources. dir is a repository, which the sources
// of the realms must resolve inside.
func setupInheritProject(t *testing.T, provider string, sources ...string) (dir, diffFile string) {
	t.Helper()
	dir = t.TempDir()
	makeRepo(t, dir)
	writeRealmManifest(t, filepath.Join(dir, "rules"), "dev.app",
		`{"realm_id": "dev.lib", "version": "1.0.0", "source": "../lib/"}`)
	lib := filepath.Join(dir, "lib")
	writeRealmManifest(t, lib, "dev.lib")
	writeInheritEntity(t, lib, "ACCT", "", inheritRule{id: "ACCT-001", state: "P"}, inheritRule{id: "ACCT-002", state: "I"})

	var b strings.Builder
	b.WriteString("rules:\n")
	for _, s := range sources {
		fmt.Fprintf(&b, "  - source: %s\n    scope: global\n", s)
	}
	fmt.Fprintf(&b, "evaluator:\n  provider: %s\n  effort: low\ncache:\n  ttl: 24h\n", provider)
	writeRawCheckConfig(t, dir, b.String())

	diffFile = filepath.Join(dir, "change.diff")
	if err := os.WriteFile(diffFile, []byte(checkDiff), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, diffFile
}

func checkRuleCount(t *testing.T, dir string) int {
	t.Helper()
	output, err := runCheckCmd(t, dir, "--static-only", "--format", "json")
	assertExit(t, err, exitOK)
	var out checkOutput
	if err := json.Unmarshal([]byte(output), &out); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, output)
	}
	return out.RuleCount
}

// recordingProvider records the requests it receives, by rule ID.
type recordingProvider struct {
	stubProvider
	mu   sync.Mutex
	reqs []ruleeval.EvalRequest
}

func (p *recordingProvider) Evaluate(ctx context.Context, req ruleeval.EvalRequest) (*ruleeval.EvalResponse, error) { //nolint:gocritic // ruleeval.Provider signature
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	return p.stubProvider.Evaluate(ctx, req)
}

// requests returns the requests made for ruleID.
func (p *recordingProvider) requests(ruleID string) []ruleeval.EvalRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []ruleeval.EvalRequest
	for i := range p.reqs {
		if p.reqs[i].Rule.ID == ruleID {
			out = append(out, p.reqs[i])
		}
	}
	return out
}

func TestCheckStaticOnlyFailsOnMistypedInherits(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCNT", inheritRule{id: "SAVACCT-001", state: "P"})

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, output, "RR013")
	testutil.AssertContains(t, output, "dev.lib:ACCNT")
}

func TestCheckStaticOnlyFailsOnMistypedInheritsWithoutDependencies(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	writeRealmManifest(t, rules, "dev.app")
	writeInheritEntity(t, rules, "SAVACCT", "ACCNT", inheritRule{id: "SAVACCT-001", state: "P"})
	writeCheckConfig(t, dir, "./rules/", "null", nil, nil)

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, output, "RR013")
}

// A realm with no dependencies, sub-realms or inheritance still reaches
// realm-resolve: it can hold a relation note qualified with a realm it never
// declared. That the diagnostics surface is covered by
// TestCheckStaticOnlyFailsOnMistypedInheritsWithoutDependencies.
func TestCheckResolvesRealmWithNothingToResolve(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	writeRealmManifest(t, rules, "dev.app")
	writeInheritEntity(t, rules, "SAVACCT", "", inheritRule{id: "SAVACCT-001", state: "P"})
	writeCheckConfig(t, dir, "./rules/", "null", nil, nil)

	output, err := runCheckCmd(t, dir, "--static-only", "--verbose")
	if err != nil {
		t.Fatalf("check: %v\n%s", err, output)
	}
	testutil.AssertContains(t, output, "realm dev.app: 0 dependency(ies) resolved")
}

func TestCheckStaticOnlyFailsOnNoteToUndeclaredRealm(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	writeRealmManifest(t, rules, "dev.app")
	body := inheritEntityJSON("SAVACCT", "", "", inheritRule{id: "SAVACCT-001", state: "P"})
	writeInheritFile(t, rules, "SAVACCT", withNote(body, "SAVACCT-001", "related", "See dev.other:OTHER-001."))
	writeCheckConfig(t, dir, "./rules/", "null", nil, nil)

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, output, "RR017")
	testutil.AssertContains(t, output, "dev.other:OTHER-001")
}

func TestCheckStaticOnlyFailsOnUnknownOverrideTarget(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT",
		inheritRule{id: "SAVACCT-001", state: "P", overrides: "dev.lib:ACCT-009"})

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, output, "RR015")
}

// A Draft override of a Draft rule is a warning (RR016); a Published one is
// an error (RR028, RUL-028).
func TestCheckWarnsOnOverrideOfUnpublishedRule(t *testing.T) {
	for state, c := range map[string]struct {
		exit int
		code string
	}{"D": {exitOK, "RR016"}, "P": {exitConfig, "RR028"}} {
		t.Run(state, func(t *testing.T) {
			dir, _ := setupInheritProject(t, "null", "./rules/")
			writeInheritEntity(t, filepath.Join(dir, "lib"), "ACCT", "",
				inheritRule{id: "ACCT-001", state: "D"}, inheritRule{id: "ACCT-002", state: "I"})
			writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT",
				inheritRule{id: "SAVACCT-001", state: state, overrides: "dev.lib:ACCT-001"})

			output, err := runCheckCmd(t, dir, "--static-only")
			assertExit(t, err, c.exit)
			testutil.AssertContains(t, output, c.code)
		})
	}
}

func TestCheckStaticOnlyFailsOnOverrideWithoutInherits(t *testing.T) {
	override := inheritRule{id: "SAVACCT-001", state: "P", overrides: "dev.lib:ACCT-001"}
	tests := []struct {
		name, body string
	}{
		{"entity", inheritEntityJSON("SAVACCT", "", "", override)},
		{"sub-entity", inheritEntityJSON("TOP", "", "["+inheritEntityJSON("SAVACCT", "", "", override)+"]")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			rules := filepath.Join(dir, "rules")
			writeRealmManifest(t, rules, "dev.app")
			writeInheritFile(t, rules, "SAVACCT", tt.body)
			writeCheckConfig(t, dir, "./rules/", "null", nil, nil)

			output, err := runCheckCmd(t, dir, "--static-only")
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, output, "RR015")
		})
	}
}

// The chains of a check are keyed by EUID alone because this holds.
func TestCheckRejectsEUIDInTwoConfiguredSources(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/", "./other/")
	writeRealmManifest(t, filepath.Join(dir, "other"), "dev.other")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "", inheritRule{id: "SAVACCT-001", state: "P"})
	sub := inheritEntityJSON("SAVACCT", "", "", inheritRule{id: "SAVACCT-002", state: "P"})
	writeInheritFile(t, filepath.Join(dir, "other"), "OTHER", inheritEntityJSON("OTHER", "", "["+sub+"]"))

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, output, "RSV005")
}

func TestCheckCountsInheritedRules(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})

	if got := checkRuleCount(t, dir); got != 3 {
		t.Errorf("rule_count = %d, want 3 (1 own + 2 inherited)", got)
	}
}

func TestCheckOverrideReplacesInheritedRule(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT",
		inheritRule{id: "SAVACCT-001", state: "P", overrides: "dev.lib:ACCT-001"})

	if got := checkRuleCount(t, dir); got != 2 {
		t.Errorf("rule_count = %d, want 2 (1 own + 1 inherited)", got)
	}
}

func TestCheckCountsInheritedRulesWithoutDependencies(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	writeRealmManifest(t, rules, "dev.app")
	writeInheritEntity(t, rules, "ACCT", "", inheritRule{id: "ACCT-001", state: "P"}, inheritRule{id: "ACCT-002", state: "I"})
	writeInheritEntity(t, rules, "SAVACCT", "ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
	writeCheckConfig(t, dir, "./rules/", "null", nil, nil)

	// ACCT is a configured source too, so its rules are evaluated once, under
	// ACCT, not again as SAVACCT's inherited rules.
	if got := checkRuleCount(t, dir); got != 3 {
		t.Errorf("rule_count = %d, want 3 (2 ACCT + 1 own)", got)
	}
}

// requestsFor returns how many requests for ruleID the provider got under
// their owner (InheritedBy empty) and as inherited rules.
func requestsFor(p *recordingProvider, ruleID string) (own, inherited int) {
	reqs := p.requests(ruleID)
	for i := range reqs {
		if reqs[i].InheritedBy == "" {
			own++
		} else {
			inherited++
		}
	}
	return own, inherited
}

// An inherited rule whose owner is in a configured source that covers the
// inheriting entity's files is evaluated once, under its owner. The override
// the inheriting entity declares is still evaluated under it, with the rule
// it overrides as context (RUL-020).
func TestCheckEvaluatesInheritedRuleOnceUnderOwner(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	writeRealmManifest(t, rules, "dev.app")
	writeInheritEntity(t, rules, "ACCT", "", inheritRule{id: "ACCT-001", state: "P"}, inheritRule{id: "ACCT-002", state: "I"})
	writeInheritEntity(t, rules, "SAVACCT", "ACCT", inheritRule{id: "SAVACCT-001", state: "P", overrides: "dev.app:ACCT-001"})
	writeCheckConfig(t, dir, "./rules/", "claude", nil, nil)
	diff := filepath.Join(dir, "change.diff")
	if err := os.WriteFile(diff, []byte(checkDiff), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	for _, id := range []string{"ACCT-001", "ACCT-002"} {
		if own, inherited := requestsFor(p, id); own != 1 || inherited != 0 {
			t.Errorf("%s: %d under ACCT, %d inherited, want 1 and 0", id, own, inherited)
		}
	}
	over := p.requests("SAVACCT-001")
	if len(over) != 1 || over[0].Overrides != "dev.app:ACCT-001" || over[0].Overridden == nil || over[0].Overridden.ID != "dev.app:ACCT-001" {
		t.Errorf("SAVACCT-001 requests = %+v, want one overriding dev.app:ACCT-001 with it as context", over)
	}
}

// When the owner's source is local to another directory, its copy doesn't
// see the inheriting entity's files, so the inherited copy stays; a global
// owner source covers them. The diff changes nothing under lib/, so the
// owner's own copy, local there, is not applicable without a request
// (SPCFGSRC-005).
func TestCheckInheritedRuleKeptForNarrowerOwnerSource(t *testing.T) {
	for name, c := range map[string]struct {
		libScope       string
		own, inherited int
	}{
		"local owner":  {libScope: "local", own: 0, inherited: 1},
		"global owner": {libScope: "global", own: 1, inherited: 0},
	} {
		t.Run(name, func(t *testing.T) {
			dir, diff := setupInheritProject(t, "claude", "./rules/")
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: global\n  - source: ./lib/\n    scope: "+c.libScope+
				"\nevaluator:\n  provider: claude\n  effort: low\ncache:\n  ttl: 24h\n")
			writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
			p := &recordingProvider{}
			stubEvalProvider(t, p, nil)

			_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
			assertExit(t, err, exitOK)

			if own, inherited := requestsFor(p, "ACCT-002"); own != c.own || inherited != c.inherited {
				t.Errorf("ACCT-002: %d under ACCT, %d inherited, want %d and %d", own, inherited, c.own, c.inherited)
			}
		})
	}
}

func TestCheckCountsRulesInheritedBySubEntity(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/")
	sub := inheritEntityJSON("SAVSUB", "dev.lib:ACCT", "", inheritRule{id: "SAVSUB-001", state: "P"})
	writeInheritFile(t, filepath.Join(dir, "rules"), "SAVACCT",
		inheritEntityJSON("SAVACCT", "", "["+sub+"]", inheritRule{id: "SAVACCT-001", state: "P"}))

	if got := checkRuleCount(t, dir); got != 4 {
		t.Errorf("rule_count = %d, want 4 (2 own + 2 inherited by the sub-entity)", got)
	}
}

func TestCheckSendsInheritedRulesToTheProvider(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT",
		inheritRule{id: "SAVACCT-001", state: "P", overrides: "dev.lib:ACCT-001"})
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	if got := p.requests("ACCT-001"); len(got) != 0 {
		t.Errorf("overridden rule ACCT-001 was evaluated: %+v", got)
	}
	inherited := p.requests("ACCT-002")
	if len(inherited) != 1 {
		t.Fatalf("ACCT-002 requests = %d, want 1", len(inherited))
	}
	if inherited[0].Owner != "dev.lib:ACCT" || inherited[0].InheritedBy != "SAVACCT" {
		t.Errorf("owner=%q inherited_by=%q", inherited[0].Owner, inherited[0].InheritedBy)
	}
	own := p.requests("SAVACCT-001")
	if len(own) != 1 || own[0].Overrides != "dev.lib:ACCT-001" {
		t.Errorf("SAVACCT-001 requests = %+v, want overrides dev.lib:ACCT-001", own)
	}
}

// assertExtended fails unless the single request for ruleID carries id with
// the body inheritEntityJSON gives it.
func assertExtended(t *testing.T, p *recordingProvider, ruleID, id, targetID string) {
	t.Helper()
	got := p.requests(ruleID)
	if len(got) != 1 {
		t.Fatalf("%s requests = %d, want 1", ruleID, len(got))
	}
	if len(got[0].Extended) != 1 || got[0].Extended[0].ID != id || got[0].Extended[0].Body != "Rule "+targetID+"." {
		t.Errorf("%s extended = %+v, want %s with the body of %s", ruleID, got[0].Extended, id, targetID)
	}
}

func TestCheckSendsExtendedRuleToTheProvider(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/")
	body := inheritEntityJSON("SAVACCT", "", "", inheritRule{id: "SAVACCT-001", state: "P"})
	writeInheritFile(t, filepath.Join(dir, "rules"), "SAVACCT", withNote(body, "SAVACCT-001", "extends", "Builds on dev.lib:ACCT-002."))
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	assertExtended(t, p, "SAVACCT-001", "dev.lib:ACCT-002", "ACCT-002")
}

// An inherited rule's note resolves from the Realm that owns the rule, where
// the unqualified reference means something.
func TestCheckSendsExtendedRuleOfInheritedRule(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/")
	lib := inheritEntityJSON("ACCT", "", "", inheritRule{id: "ACCT-001", state: "P"}, inheritRule{id: "ACCT-002", state: "I"})
	writeInheritFile(t, filepath.Join(dir, "lib"), "ACCT", withNote(lib, "ACCT-002", "extends", "Builds on ACCT-001."))
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	assertExtended(t, p, "ACCT-002", "ACCT-001", "ACCT-001")
}

// A rule of a sub-realm is read under its source's realm.json, the Realm
// resolution keys it on.
func TestCheckSendsExtendedRuleOfSubRealm(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/")
	rules := filepath.Join(dir, "rules")
	manifest := `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.app", "title": "t", "version": "1.0.0"}, "sub_realms": ["payments"],` +
		` "dependencies": [{"realm_id": "dev.lib", "version": "1.0.0", "source": "../lib/"}]}`
	if err := os.WriteFile(filepath.Join(rules, "realm.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(rules, "payments")
	writeRealmManifest(t, sub, "dev.app.payments")
	body := inheritEntityJSON("PAY", "", "", inheritRule{id: "PAY-001", state: "P"})
	writeInheritFile(t, sub, "PAY", withNote(body, "PAY-001", "extends", "Builds on dev.lib:ACCT-002."))
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	assertExtended(t, p, "PAY-001", "dev.lib:ACCT-002", "ACCT-002")
}

func TestCheckOverrideOutsideEvaluateOnRestoresInheritedRule(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT",
		inheritRule{id: "SAVACCT-001", state: "D", overrides: "dev.lib:ACCT-001"})
	writeCheckConfig(t, dir, "./rules/", "claude", nil, []string{"P", "I"})
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	if got := p.requests("ACCT-001"); len(got) != 1 {
		t.Errorf("ACCT-001 requests = %d, want 1: its override is outside evaluate_on", len(got))
	}
}

func TestCheckAnnotatesOverriddenRuleOfConfiguredParent(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/", "./lib/")
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib:ACCT",
		inheritRule{id: "SAVACCT-001", state: "P", overrides: "dev.lib:ACCT-001"})
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	got := p.requests("ACCT-001")
	if len(got) != 1 {
		t.Fatalf("ACCT-001 requests = %d, want 1 from the configured parent", len(got))
	}
	want := []string{"dev.app:SAVACCT-001 (Title SAVACCT)"}
	if !slices.Equal(got[0].OverriddenBy, want) {
		t.Errorf("overridden_by = %v, want %v", got[0].OverriddenBy, want)
	}
}

func TestCheckWarnsWhenInheritsHasNoRealm(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	writeInheritEntity(t, rules, "SAVACCT", "dev.lib:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
	writeCheckConfig(t, dir, "./rules/", "null", nil, nil)

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "CHK003")
	testutil.AssertContains(t, output, "SAVACCT")
}

// An owner in a sub-realm of a configured source, named by the sub-realm's
// own ID, is found under it.
func TestCheckInheritedRuleOfConfiguredSubRealmOnce(t *testing.T) {
	dir, diff := setupInheritProject(t, "claude", "./rules/")
	lib := filepath.Join(dir, "lib")
	if err := os.Remove(filepath.Join(lib, "ACCT.json")); err != nil {
		t.Fatal(err)
	}
	manifest := `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}, "sub_realms": ["sub"]}`
	if err := os.WriteFile(filepath.Join(lib, "realm.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(lib, "sub")
	writeRealmManifest(t, sub, "dev.lib.sub")
	writeInheritEntity(t, sub, "ACCT", "", inheritRule{id: "ACCT-001", state: "P"}, inheritRule{id: "ACCT-002", state: "I"})
	writeInheritEntity(t, filepath.Join(dir, "rules"), "SAVACCT", "dev.lib.sub:ACCT", inheritRule{id: "SAVACCT-001", state: "P"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: global\n  - source: ./lib/\n    scope: global\n"+
		"evaluator:\n  provider: claude\n  effort: low\ncache:\n  ttl: 24h\n")
	p := &recordingProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)

	if own, inherited := requestsFor(p, "ACCT-002"); own != 1 || inherited != 0 {
		t.Errorf("ACCT-002: %d under ACCT, %d inherited, want 1 and 0", own, inherited)
	}
}

func TestEvaluatedSourceCovers(t *testing.T) {
	local := func(label string) evaluatedSource {
		return evaluatedSource{label: label, scope: ruleresolve.ScopeLocal}
	}
	global := func(label string) evaluatedSource {
		return evaluatedSource{label: label, scope: ruleresolve.ScopeGlobal}
	}
	for _, c := range []struct {
		name  string
		s, t  evaluatedSource
		cover bool
	}{
		{"global owner", global("lib/"), local("rules/"), true},
		{"same source", local("rules/"), local("rules/"), true},
		{"parent directory", local("rules/"), local("rules/app/"), true},
		{"repository root", local("./"), local("rules/"), true},
		{"root doesn't hold a parent", local("./"), local("../shared/"), false},
		{"sibling directory", local("lib/"), local("rules/"), false},
		{"prefix isn't a parent", local("rules/"), local("rules2/"), false},
		{"child directory", local("rules/app/"), local("rules/"), false},
		{"global inheritor", local("./"), global("rules/"), false},
		{"remote owner", local("github://o/r/rules"), local("rules/"), false},
	} {
		if got := c.s.covers(c.t); got != c.cover {
			t.Errorf("%s: %+v covers %+v = %v, want %v", c.name, c.s, c.t, got, c.cover)
		}
	}
}

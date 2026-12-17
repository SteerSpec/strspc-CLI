package cmd

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// fixRule is a Draft rule superseding old, with a clause and profile, as a
// Standard Realm's fix carries them.
func fixRule(id, old string) entity.Rule {
	r := makeRule(id, entity.StateDraft, "Verify that X MUST hold, fixed.", "github:alice")
	r.Supersedes = &old
	r.Clause, r.Profiles = "V1.2.3", []string{"L2"}
	return r
}

func standardRule(id, state string) entity.Rule {
	r := makeRule(id, state, "Verify that X MUST hold.", "github:alice")
	r.Clause, r.Profiles = "V1.2.3", []string{"L2"}
	return r
}

// A Standard Realm's rule never enters Implemented (STDRLM-010): promote
// refuses it, before any verification, and leaves the file as it was. A code
// Realm's rule does, with --skip-verify.
func TestRulePromoteStandardNeverImplemented(t *testing.T) {
	dir := t.TempDir()
	setupStandardRealm(t, dir)
	setupEntityFile(t, dir, "V01", standardRule("V01-001", entity.StatePublished))
	_, err := runRule(t, "promote", "V01-001", "--dir", dir)
	if err == nil {
		t.Fatal("a Standard Realm's rule was promoted to Implemented")
	}
	testutil.AssertContains(t, err.Error(), "STDRLM-010")
	testutil.AssertNotContains(t, err.Error(), "verify")
	if r := loadEntityFile(t, dir, "V01").Rules[0]; r.State != entity.StatePublished {
		t.Errorf("state = %s, want P", r.State)
	}

	code := t.TempDir()
	setupEntityFile(t, code, "TST", makeRule("TST-001", entity.StatePublished, "Do X.", "github:alice"))
	if out, err := runRule(t, "promote", "TST-001", "--dir", code, "--skip-verify"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if r := loadEntityFile(t, code, "TST").Rules[0]; r.State != entity.StateImplemented {
		t.Errorf("code realm: state = %s, want I", r.State)
	}
}

// A Standard Realm's fix enters Published only with the rule it supersedes
// entering Terminated in the same change (STDRLM-013); that rule must be
// Published (STDRLM-017). A code Realm terminates nothing.
func TestRulePromoteStandardFixTerminates(t *testing.T) {
	dir := t.TempDir()
	setupStandardRealm(t, dir)
	setupEntityFile(t, dir, "V01", standardRule("V01-001", entity.StatePublished), fixRule("V01-002", "V01-001"))
	out, err := runRule(t, "promote", "V01-002", "--dir", dir, "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got promoteOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Terminated != "V01-001" {
		t.Errorf("JSON = %s (%v), want terminated V01-001", out, err)
	}
	f := loadEntityFile(t, dir, "V01")
	if f.Rules[0].State != entity.StateTerminated || f.Rules[1].State != entity.StatePublished {
		t.Errorf("states = %s, %s, want T, P", f.Rules[0].State, f.Rules[1].State)
	}

	// The text output says so too.
	dir = t.TempDir()
	setupStandardRealm(t, dir)
	setupEntityFile(t, dir, "V01", standardRule("V01-001", entity.StatePublished), fixRule("V01-002", "V01-001"))
	out, err = runRule(t, "promote", "V01-002", "--dir", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Terminated V01-001, which it supersedes (STDRLM-013)")

	// With --terminate-superseded the fix terminates it under STDRLM-013 too.
	dir = t.TempDir()
	setupStandardRealm(t, dir)
	setupEntityFile(t, dir, "V01", standardRule("V01-001", entity.StatePublished), fixRule("V01-002", "V01-001"))
	out, err = runRule(t, "promote", "V01-002", "--dir", dir, "--terminate-superseded")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Terminated V01-001, which it supersedes (STDRLM-013)")
	if f := loadEntityFile(t, dir, "V01"); f.Rules[0].State != entity.StateTerminated {
		t.Errorf("V01-001 = %s, want T", f.Rules[0].State)
	}

	// A fix of a rule that isn't Published is refused, and nothing changes.
	dir = t.TempDir()
	setupStandardRealm(t, dir)
	setupEntityFile(t, dir, "V01", standardRule("V01-001", entity.StateRetired), fixRule("V01-002", "V01-001"))
	_, err = runRule(t, "promote", "V01-002", "--dir", dir)
	if err == nil {
		t.Fatal("a fix of a Retired rule was published")
	}
	testutil.AssertContains(t, err.Error(), "STDRLM-017")
	if f := loadEntityFile(t, dir, "V01"); f.Rules[1].State != entity.StateDraft {
		t.Errorf("fix state = %s, want D", f.Rules[1].State)
	}

	// In a code Realm the superseded rule is left to retire.
	code := t.TempDir()
	old := makeRule("TST-001", entity.StateImplemented, "Do X.", "github:alice")
	sup := "TST-001"
	next := makeRule("TST-002", entity.StateDraft, "Do X better.", "github:alice")
	next.Supersedes = &sup
	setupEntityFile(t, code, "TST", old, next)
	out, err = runRule(t, "promote", "TST-002", "--dir", code, "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if f := loadEntityFile(t, code, "TST"); f.Rules[0].State != entity.StateImplemented {
		t.Errorf("code realm: superseded state = %s, want I", f.Rules[0].State)
	}
}

// Each entity follows its own sub-realm's kind: a code sub-realm of a
// Standard Realm promotes to Implemented, a Standard sub-realm of a code
// Realm refuses.
func TestRulePromoteSubRealmKind(t *testing.T) {
	dir := t.TempDir()
	setupStandardRealm(t, dir)
	code := filepath.Join(dir, "code")
	writeJSONFile(t, filepath.Join(code, "realm.json"), &entity.RealmFile{
		Realm: entity.RealmMeta{ID: "dev.test.asvs.code", Title: "c", Version: "0.1.0"}, Dependencies: []entity.RealmDep{},
	})
	setupEntityFile(t, code, "CODE", makeRule("CODE-001", entity.StatePublished, "Do X.", "github:alice"))
	if out, err := runRule(t, "promote", "CODE-001", "--dir", code, "--skip-verify"); err != nil {
		t.Fatalf("code sub-realm: %v\n%s", err, out)
	}

	dir = t.TempDir()
	setupValidRealmWithSubs(t, dir)
	sub := filepath.Join(dir, "auth")
	writeJSONFile(t, filepath.Join(sub, "realm.json"), &entity.RealmFile{
		Realm: standardRealmMeta("dev.steerspec.test.auth", "L2"), Dependencies: []entity.RealmDep{},
	})
	setupEntityFile(t, sub, "V02", standardRule("V02-001", entity.StatePublished))
	_, err := runRule(t, "promote", "V02-001", "--dir", sub, "--skip-verify")
	if err == nil {
		t.Fatal("a standard sub-realm's rule entered Implemented")
	}
	testutil.AssertContains(t, err.Error(), "STDRLM-010")
}

// In a Standard Realm, rule supersede supersedes only a Published rule
// (STDRLM-017): another state is refused, and nothing is written.
func TestRuleSupersedeStandardNeedsPublished(t *testing.T) {
	for _, state := range []string{entity.StateRetired, entity.StateImplemented} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			setupStandardRealm(t, dir)
			setupEntityFile(t, dir, "V01", standardRule("V01-001", state))
			_, err := runRule(t, "supersede", "V01-001", "--body", "Verify again.", "--added-by", "github:alice", "--dir", dir)
			if err == nil {
				t.Fatalf("a %s rule of a Standard Realm was superseded", state)
			}
			testutil.AssertContains(t, err.Error(), "STDRLM-017")
			if n := len(loadEntityFile(t, dir, "V01").Rules); n != 1 {
				t.Errorf("%d rules, want the file left as it was", n)
			}
		})
	}
}

// realm validate reports RM031 for a license that is neither an SPDX
// identifier nor LicenseRef-… (RLMMNFST-016).
func TestRealmValidateLicenseForm(t *testing.T) {
	codes := func(t *testing.T, license string) []string {
		t.Helper()
		dir := t.TempDir()
		meta := standardRealmMeta("dev.test.asvs", "L1")
		meta.License = license
		writeJSONFile(t, filepath.Join(dir, "realm.json"), &entity.RealmFile{
			Schema: "./_schema/realm.v1.schema.json", Realm: meta, Dependencies: []entity.RealmDep{},
		})
		copyRepoSchemas(t, dir)
		setupEntityFile(t, dir, "V01")
		out, _ := runRealmValidateJSON(t, dir)
		var got []string
		for _, d := range out {
			if d.Code == "RM031" {
				got = append(got, d.Code)
			}
		}
		return got
	}
	if got := codes(t, "CC BY-SA 4.0"); !slices.Equal(got, []string{"RM031"}) {
		t.Errorf("CC BY-SA 4.0: %v, want RM031", got)
	}
	for _, ok := range []string{"CC-BY-SA-4.0", "LicenseRef-OWASP"} {
		if got := codes(t, ok); len(got) != 0 {
			t.Errorf("%s: %v, want none", ok, got)
		}
	}
}

// runRealmValidateJSON runs realm validate --json on dir and returns its
// diagnostics.
func runRealmValidateJSON(t *testing.T, dir string, args ...string) ([]struct{ Code, Path string }, error) {
	t.Helper()
	out, err := testutil.ExecuteCommand(NewRootCmd(), append([]string{"realm", "validate", dir, "--json"}, args...)...)
	var diags []struct{ Code, Path string }
	if jerr := json.Unmarshal([]byte(out), &diags); jerr != nil {
		t.Fatalf("realm validate --json: %v\n%s", jerr, out)
	}
	return diags, err
}

// RL046 (RULST-013): a Published rule whose body cites a Draft rule of its
// Realm tree. lint --cross-ref and realm validate --recursive, which compare
// files with each other, report it; lint's per-file mode and realm validate
// without --recursive read one file at a time and don't.
func TestDraftCitationRL046(t *testing.T) {
	dir := t.TempDir()
	writeKindManifest(t, dir, "dev.test", false)
	copyRepoSchemas(t, dir)
	setupEntityFile(t, dir, "APP",
		makeRule("APP-001", entity.StateDraft, "The app MUST log in.", "github:alice"),
		makeRule("APP-002", entity.StatePublished, "Read APP-001 before this rule.", "github:alice"))
	mustRun(t, "entity", "rehash", "APP", "--dir", dir)
	if got := lintFindings(t, []string{"RL046"}, dir, "--cross-ref"); !slices.Equal(got, []lintFinding{{"RL046", "APP.json"}}) {
		t.Errorf("lint --cross-ref: %v, want RL046 on APP.json", got)
	}
	diags, _ := runRealmValidateJSON(t, dir, "--recursive")
	if !slices.ContainsFunc(diags, func(d struct{ Code, Path string }) bool { return d.Code == "RL046" }) {
		t.Errorf("realm validate: %v, want RL046", diags)
	}
	if got := lintFindings(t, []string{"RL046"}, dir); len(got) != 0 {
		t.Errorf("lint per file: %v, want none", got)
	}
}

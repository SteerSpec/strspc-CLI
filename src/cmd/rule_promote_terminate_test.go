package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// supersedingRule is a rule in state that supersedes old.
func supersedingRule(id, state, old string) entity.Rule {
	r := makeRule(id, state, "The successor rule.", "github:alice")
	r.Supersedes = &old
	return r
}

// stateOf reads back the state of rule id of entity TST in dir.
func stateOf(t *testing.T, dir, id string) string {
	t.Helper()
	if r := findRule(loadEntityFile(t, dir, "TST"), id); r != nil {
		return r.State
	}
	t.Fatalf("%s not found", id)
	return ""
}

// Without --terminate-superseded, promoting a successor leaves the rule it
// supersedes as it was.
func TestRulePromoteKeepsSupersededByDefault(t *testing.T) {
	dir := t.TempDir()
	setupEntityFile(t, dir, "TST", makeRule("TST-001", "P", "The old rule.", "github:alice"), supersedingRule("TST-002", "D", "TST-001"))

	out, err := testutil.ExecuteCommand(NewRootCmd(), "rule", "promote", "TST-002", "--dir", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := stateOf(t, dir, "TST-002"); got != "P" {
		t.Errorf("TST-002 = %s, want P", got)
	}
	if got := stateOf(t, dir, "TST-001"); got != "P" {
		t.Errorf("TST-001 = %s, want P: not terminated without the flag", got)
	}
	testutil.AssertNotContains(t, out, "Terminated")
}

// --terminate-superseded terminates the Published rule the successor
// supersedes, in the same change, Draft → Published and, with --skip-verify,
// Published → Implemented; the JSON report names it.
func TestRulePromoteTerminatesSuperseded(t *testing.T) {
	dir := t.TempDir()
	setupEntityFile(t, dir, "TST", makeRule("TST-001", "P", "The old rule.", "github:alice"), supersedingRule("TST-002", "D", "TST-001"))
	out, err := testutil.ExecuteCommand(NewRootCmd(), "rule", "promote", "TST-002", "--dir", dir, "--terminate-superseded")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Terminated TST-001, which it supersedes (RULST-012)")
	if got := stateOf(t, dir, "TST-001"); got != "T" {
		t.Errorf("TST-001 = %s, want T", got)
	}

	dir = t.TempDir()
	setupEntityFile(t, dir, "TST", makeRule("TST-001", "P", "The old rule.", "github:alice"), supersedingRule("TST-002", "P", "TST-001"))
	out, err = testutil.ExecuteCommand(NewRootCmd(), "rule", "promote", "TST-002", "--dir", dir, "--terminate-superseded", "--skip-verify",
		"--project", t.TempDir(), "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var res promoteOutput
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if res.NewState != "I" || res.Terminated != "TST-001" || !res.VerifySkipped {
		t.Errorf("report = %+v, want TST-002 Implemented and TST-001 terminated", res)
	}
	if got := stateOf(t, dir, "TST-001"); got != "T" {
		t.Errorf("TST-001 = %s, want T", got)
	}
}

// A promotion --terminate-superseded can't make is refused with nothing
// changed: a supersedes chain that loops (RUL-034), and a rule that
// supersedes none. A Published rule is refused before the verify gate runs:
// no provider is configured, so a gate would fail otherwise.
func TestRulePromoteTerminateSupersededRefusals(t *testing.T) {
	tests := []struct {
		name  string
		rules []entity.Rule
		id    string
		want  string
	}{
		{"loop", []entity.Rule{supersedingRule("TST-001", "P", "TST-002"), supersedingRule("TST-002", "D", "TST-001")}, "TST-002", "loops (RUL-034)"},
		{"supersedes none", []entity.Rule{makeRule("TST-001", "D", "A rule.", "github:alice")}, "TST-001", "--terminate-superseded"},
		{"Published, before the gate", []entity.Rule{makeRule("TST-001", "P", "A rule.", "github:alice")}, "TST-001", "--terminate-superseded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			setupEntityFile(t, dir, "TST", tt.rules...)
			path := filepath.Join(dir, "TST.json")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out, err := testutil.ExecuteCommand(NewRootCmd(), "rule", "promote", tt.id, "--dir", dir, "--terminate-superseded",
				"--project", t.TempDir(), "--json")
			assertExit(t, err, exitViolations)
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			var res promoteOutput
			if jerr := json.Unmarshal([]byte(out), &res); jerr != nil || res.Error == "" || res.NewState != "" || res.Verify != nil {
				t.Errorf("report = %+v (%v), want a refusal with no verdict\n%s", res, jerr, out)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("the entity file changed on refusal")
			}
		})
	}
}

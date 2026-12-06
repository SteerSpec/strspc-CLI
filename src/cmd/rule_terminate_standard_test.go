package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/rulediff"
)

// realmManifest returns a realm.json of the given kind ("" for none).
func realmManifest(kind string) string {
	k := ""
	if kind != "" {
		k = `, "kind": "` + kind + `"`
	}
	return `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.std", "title": "t", "version": "1.0.0"` + k + `}}`
}

// In a Standard Realm a Published rule is terminated with no successor
// (strspc-manager v1.69.0, STDRLM-010); in any other Realm RULST-012 still
// asks for one.
func TestRuleTerminateStandardRealmWithoutSuccessor(t *testing.T) {
	for kind, wantOK := range map[string]bool{"standard": true, "code": false, "": false} {
		t.Run("kind "+kind, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "realm.json", realmManifest(kind))
			setupEntityFile(t, dir, "TST", makeRule("TST-001", "P", "Published rule", "github:alice"))

			out, err := testutil.ExecuteCommand(NewRootCmd(), "rule", "terminate", "TST-001", "--dir", dir)
			if wantOK {
				if err != nil {
					t.Fatalf("terminate: %v\n%s", err, out)
				}
				testutil.AssertContains(t, out, "Published → Terminated")
				if got := loadEntityFile(t, dir, "TST").Rules[0].State; got != "T" {
					t.Errorf("state = %s, want T", got)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "RULST-012") {
				t.Errorf("terminate in a %q Realm: err = %v, want a RULST-012 refusal", kind, err)
			}
		})
	}
}

// diff accepts the termination in a Standard Realm, as strspc-manager's
// CompareDir does (rulediff.WithStandardRealm), and refuses it (RD003) in a
// code Realm, when the file sits below its Standard Realm's directory, where
// a source rooted in between sees a code Realm, or when the same change
// flips the Realm's kind: the base must be a Standard Realm's too (one
// change for the structure, another for the rules).
func TestDiffStandardRealmTerminationMatchesCompareDir(t *testing.T) {
	for name, tc := range map[string]struct {
		kind, sub string
		headKind  string // the kind the change gives the Realm, "" to keep kind
		wantOK    bool
	}{
		"standard":                        {"standard", "", "", true},
		"code":                            {"code", "", "", false},
		"standard, file in a subdir":      {"standard", "sub", "", false},
		"code base made standard in head": {"code", "", "standard", false},
		"standard base made code in head": {"standard", "", "code", false},
	} {
		t.Run(name, func(t *testing.T) {
			setup := func(root string) string {
				rules := filepath.Join(root, "rules")
				writeFile(t, rules, "realm.json", realmManifest(tc.kind))
				if err := os.MkdirAll(filepath.Join(rules, tc.sub), 0o755); err != nil {
					t.Fatal(err)
				}
				setupEntityFile(t, filepath.Join(rules, tc.sub), "TST", makeRule("TST-001", "P", "Published rule", "github:alice"))
				return rules
			}
			baseRules := setup(t.TempDir())
			repo := t.TempDir()
			gitRun(t, repo, "init", "-q")
			rules := setup(repo)
			gitRun(t, repo, "add", "-A")
			gitRun(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "base")

			if tc.headKind != "" {
				writeFile(t, rules, "realm.json", realmManifest(tc.headKind))
			}

			// Terminated by hand: in a code Realm the command refuses.
			entDir := filepath.Join(rules, tc.sub)
			f := loadEntityFile(t, entDir, "TST")
			f.Rules[0].State = "T"
			f.RuleSet.Version = "0.2.0"
			f.RuleSet.Timestamp = "2026-12-06T00:00:00Z"
			data, err := json.MarshalIndent(f, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			hash, err := entity.ComputeHash(data)
			if err != nil {
				t.Fatal(err)
			}
			f.RuleSet.Hash = &hash
			if data, err = json.MarshalIndent(f, "", "  "); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(entDir, "TST.json"), data, 0o644); err != nil {
				t.Fatal(err)
			}

			out, diffErr := testutil.ExecuteCommand(NewRootCmd(), "diff", rules)
			rd003 := strings.Contains(out, "RD003")
			if tc.wantOK && (diffErr != nil || rd003) {
				t.Errorf("diff: %v\n%s", diffErr, out)
			}
			if !tc.wantOK && !rd003 {
				t.Errorf("diff: no RD003\n%s", out)
			}

			// One file alone decides the same.
			fileOut, _ := testutil.ExecuteCommand(NewRootCmd(), "diff", filepath.Join(entDir, "TST.json"))
			if strings.Contains(fileOut, "RD003") != rd003 {
				t.Errorf("diff of the file alone disagrees with the directory's on RD003\n%s", fileOut)
			}

			res := rulediff.CompareDir(baseRules, rules)
			managerRD003 := false
			for _, d := range res.Diagnostics {
				managerRD003 = managerRD003 || d.Code == "RD003"
			}
			if managerRD003 != rd003 {
				t.Errorf("CompareDir RD003 %v, strspc diff RD003 %v\n%s", managerRD003, rd003, out)
			}
		})
	}
}

// A realm.json that can't be read doesn't stop rule retire, nor rule
// terminate of a Retired rule, neither of which depends on the Realm's kind,
// and refuses rule terminate of a Published rule, which does: it is never
// taken for a Standard Realm's.
func TestRuleTransitionsWithAMalformedManifest(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "realm.json", "{not json")
	setupEntityFile(t, dir, "TST",
		makeRule("TST-001", "I", "Implemented rule", "github:alice"),
		makeRule("TST-002", "P", "Published rule", "github:alice"),
		makeRule("TST-003", "R", "Retired rule", "github:alice"))

	if out, err := testutil.ExecuteCommand(NewRootCmd(), "rule", "retire", "TST-001", "--dir", dir); err != nil {
		t.Fatalf("retire with a malformed manifest: %v\n%s", err, out)
	}
	if got := loadEntityFile(t, dir, "TST").Rules[0].State; got != "R" {
		t.Errorf("TST-001 state = %s, want R", got)
	}

	_, err := testutil.ExecuteCommand(NewRootCmd(), "rule", "terminate", "TST-002", "--dir", dir)
	if err == nil || !strings.Contains(err.Error(), "finding the Realm") {
		t.Errorf("terminate with a malformed manifest: err = %v, want a refusal", err)
	}
	if got := loadEntityFile(t, dir, "TST").Rules[1].State; got != "P" {
		t.Errorf("TST-002 state = %s, want P", got)
	}

	// R → T doesn't depend on the Realm's kind either.
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "rule", "terminate", "TST-003", "--dir", dir); err != nil {
		t.Fatalf("terminate a Retired rule with a malformed manifest: %v\n%s", err, out)
	}
	if got := loadEntityFile(t, dir, "TST").Rules[2].State; got != "T" {
		t.Errorf("TST-003 state = %s, want T", got)
	}
}

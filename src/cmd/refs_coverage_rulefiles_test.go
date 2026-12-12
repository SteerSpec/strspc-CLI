package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// The reproduction of #438: APP-001 (I) and APP-004 (D) are the rules of APP
// in the default states, and docs/notes.md cites none. An Entity file or a
// realm.json of a local rule source doesn't count toward a coverage set
// (SPCFGCOV-007), so a glob over the rule directory covers nothing, and the
// set judges no citation in it: those stay with the main scan.
func TestRefsCoverageSkipsRuleFiles(t *testing.T) {
	for _, tc := range []struct {
		name, files string
		hint        bool // the globs match only rule files
	}{
		{"docs/**", `"docs/**"`, false},
		{"rules/APP.json", `"rules/APP.json"`, true},
		{"rules/**", `"rules/**"`, true},
		{"rules/realm.json", `"rules/realm.json"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupRefsCoverage(t, "    - entities: [APP]\n      files: ["+tc.files+"]\n")
			writeRefsFile(t, dir, "docs/notes.md", "Nothing cited here.\n")
			out, err := runRefsCmd(t, "docs")
			assertExit(t, err, exitViolations)
			for _, id := range []string{"APP-001", "APP-004"} {
				testutil.AssertContains(t, out, id+" (entity APP) is not cited in any file of this coverage set")
			}
			if got := strings.Contains(out, "matches only Entity files and realm.json, which don't count: SPCFGCOV-007"); got != tc.hint {
				t.Errorf("hint shown = %v, want %v:\n%s", got, tc.hint, out)
			}
			for _, code := range []string{"RF001", "RF006", "RF007"} {
				if strings.Contains(out, code) {
					t.Errorf("the set judged a rule file (%s):\n%s", code, out)
				}
			}
		})
	}
}

// Other files of the rule directory still count: a README under rules/ that
// cites the rules covers them, and its findings are judged.
func TestRefsCoverageCountsOtherFilesOfTheRuleDirectory(t *testing.T) {
	dir := setupRefsCoverage(t, "    - entities: [APP]\n      files: ['rules/**']\n")
	writeRefsFile(t, dir, "rules/README.md", "See APP-001 and APP-004.\n")
	writeRefsFile(t, dir, "docs/notes.md", "Nothing cited here.\n")
	out, err := runRefsCmd(t, "docs")
	assertExit(t, err, exitOK)
	testutil.AssertNotContains(t, out, "RF008")
}

// An Entity file and the realm.json of a sub-realm of a local rule source
// don't count either.
func TestRefsCoverageSkipsSubRealmRuleFiles(t *testing.T) {
	dir := setupRefsCoverage(t, "    - entities: [APP]\n      files: ['rules/sub/**']\n")
	writeRefsSubRealm(t, dir)
	// An entity file of the sub-realm that cites APP rules in a body still
	// doesn't count; a note beside it, citing nothing, does.
	writeInheritFile(t, filepath.Join(dir, "rules", "sub"), "CITE", strings.Replace(
		inheritEntityJSON("CITE", "", "", inheritRule{id: "CITE-001", state: "D"}),
		"Rule CITE-001.", "Read APP-001 and APP-004.", 1,
	))
	writeRefsFile(t, dir, "rules/sub/NOTES.md", "Nothing cited here.\n")
	writeRefsFile(t, dir, "docs/notes.md", "Nothing cited here.\n")
	out, err := runRefsCmd(t, "docs")
	if exitCodeOf(err) == exitConfig {
		t.Fatalf("config error: %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "APP-001 (entity APP) is not cited in any file of this coverage set")

	project, perr := loadRefsProject(t.Context(), &strings.Builder{}, dir, true, "")
	if perr != nil {
		t.Fatal(perr)
	}
	ruleFiles := project.ruleFiles
	for _, f := range []string{"rules/APP.json", "rules/realm.json", "rules/sub/realm.json", "rules/sub/SUBE.json", "rules/sub/CITE.json"} {
		if !ruleFiles[f] {
			t.Errorf("%s is not a rule file: %v", f, ruleFiles)
		}
	}
	if ruleFiles["rules/sub/NOTES.md"] || ruleFiles["lib/ACCT.json"] {
		t.Errorf("a note or a dependency's file is a rule file: %v", ruleFiles)
	}
}

// states: [] is refused, naming the field; an absent states is the default.
func TestRefsCoverageEmptyStates(t *testing.T) {
	setupRefsCoverage(t, "    - entities: [APP]\n      files: ['docs/**']\n      states: []\n")
	_, err := runRefsCmd(t)
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "refs.coverage[0] in .strspc/config.yaml: states must list at least one state")

	sets, err := buildRefsCoverage([]refsCoverageConfig{{Entities: []string{"APP"}, Files: []string{"docs/**"}}})
	if err != nil || len(sets) != 1 || len(sets[0].states) != 0 {
		t.Errorf("absent states: %+v, %v", sets, err)
	}
}

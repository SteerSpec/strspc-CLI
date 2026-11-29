package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// diff lists, as RD034 (Info), an unchanged rule body that cites a rule whose
// body the change revised, in directory mode, where it compares the Realm
// trees; it never fails the diff, also under --strict. Comparing the file
// alone has no tree, so no RD034.
func TestDiffListsCitersOfAChangedRule(t *testing.T) {
	dir, commit := baseRepo(t, func(d string) {
		writeRealmManifest(t, d, "dev.app")
		setupEntityFile(t, d, "APP", makeRule("APP-001", "D", "The app MUST log in.", "github:alice"))
		setupEntityFile(t, d, "CIT", makeRule("CIT-001", "D", "Read APP-001 before this rule.", "github:alice"))
	})
	base := commit("base")
	mustRun(t, "rule", "update", "APP-001", "--body", "The app MUST log in with a key.", "--dir", dir)
	commit("revise APP-001")

	for _, args := range [][]string{{dir, "--base", base}, {dir, "--base", base, "--strict"}} {
		out, err := runDiff(t, args...)
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "RD034")
		testutil.AssertContains(t, out, "cites APP-001")
	}

	out, err := runDiff(t, filepath.Join(dir, "CIT.json"), "--base", base)
	assertExit(t, err, exitOK)
	if strings.Contains(out, "RD034") {
		t.Errorf("file mode lists citers:\n%s", out)
	}
}

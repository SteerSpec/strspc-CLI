package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// diff lists, as RD034 (Info), an unchanged rule body that cites a rule whose
// body the change revised, in directory mode, where it compares the Realm
// trees; it never fails the diff, also under --strict. Comparing one file has
// no tree, so no RD034, also when that file holds both the changed rule and
// its unchanged citer.
func TestDiffListsCitersOfAChangedRule(t *testing.T) {
	dir, commit := baseRepo(t, func(d string) {
		writeRealmManifest(t, d, "dev.app")
		setupEntityFile(t, d, "APP",
			makeRule("APP-001", "D", "The app MUST log in.", "github:alice"),
			makeRule("APP-002", "D", "Read APP-001 before this rule.", "github:alice"))
		setupEntityFile(t, d, "CIT", makeRule("CIT-001", "D", "Read APP-001 before this rule.", "github:alice"))
	})
	base := commit("base")
	mustRun(t, "rule", "update", "APP-001", "--body", "The app MUST log in with a key.", "--dir", dir)
	// A visibility of its own is an Info in the file comparison (RD020): it
	// shows that file mode compared APP.json, not that it skipped it.
	editEntityFile(t, dir, "APP", func(f *entity.File) { f.Entity.Visibility = entity.VisibilityPublic })
	mustRun(t, "entity", "rehash", "APP", "--dir", dir)
	commit("revise APP-001")

	for _, args := range [][]string{{dir, "--base", base}, {dir, "--base", base, "--strict"}} {
		out, err := runDiff(t, args...)
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "cites APP-001")
		if n := strings.Count(out, "RD034"); n != 2 {
			t.Errorf("diff %v: %d RD034, want 2 (APP-002 and CIT-001):\n%s", args, n, out)
		}
	}

	// APP.json changed, so file mode compares it: RD020 shows it did.
	out, err := runDiff(t, filepath.Join(dir, "APP.json"), "--base", base)
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, "RD020")
	if strings.Contains(out, "RD034") {
		t.Errorf("file mode lists citers:\n%s", out)
	}
}

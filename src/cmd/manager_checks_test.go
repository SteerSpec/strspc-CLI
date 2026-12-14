package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// A top-level realm other than core with no dev.steerspec.core dependency
// fails realm validate with RM034 (RLM-031); adding the dependency clears it.
func TestRealmValidateRequiresCoreDependency(t *testing.T) {
	setupRealmValidateTest(t)
	dir := t.TempDir()
	setupValidRealm(t, dir)

	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir)
	if err == nil {
		t.Fatalf("a realm without a core dependency passed:\n%s", out)
	}
	testutil.AssertContains(t, out, "RM034")
	testutil.AssertContains(t, out, coreRealmID)

	withCoreDep(t, dir)
	out, err = testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir)
	if err != nil {
		t.Fatalf("with the core dependency: %v\n%s", err, out)
	}
	testutil.AssertNotContains(t, out, "RM034")
}

// standards add refuses an implements reference without --version
// (STDREF-032) and leaves the file untouched; derived_from needs none.
func TestStandardsAddImplementsNeedsVersion(t *testing.T) {
	scopes := []struct {
		name  string
		setup func(t *testing.T, dir string)
		file  string
		args  []string
	}{
		{"entity", func(t *testing.T, dir string) { setupEntityFile(t, dir, "MYE") }, "MYE.json", []string{"entity", "standards", "add", "MYE"}},
		{"realm", setupValidRealm, "realm.json", []string{"realm", "standards", "add"}},
	}
	for _, sc := range scopes {
		t.Run(sc.name, func(t *testing.T) {
			dir := t.TempDir()
			sc.setup(t, dir)
			path := filepath.Join(dir, sc.file)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			args := append(append([]string{}, sc.args...), "--id", "owasp.asvs", "--relation", "implements", "--dir", dir)
			if _, err := testutil.ExecuteCommand(NewRootCmd(), args...); err == nil || !strings.Contains(err.Error(), "STDREF-032") {
				t.Fatalf("error = %v, want STDREF-032", err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("%s changed on a refused add", sc.file)
			}

			args = append(append([]string{}, sc.args...), "--id", "owasp.asvs", "--relation", "derived_from", "--dir", dir)
			if out, err := testutil.ExecuteCommand(NewRootCmd(), args...); err != nil {
				t.Fatalf("derived_from without a version: %v\n%s", err, out)
			}
		})
	}
}

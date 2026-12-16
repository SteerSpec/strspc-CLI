package cmd

import (
	"path/filepath"
	"slices"
	"testing"
)

// A target qualified with a Realm of the tree reads as its bare ID: lint
// follows an `inherits` chain through it (RL018), as realm-resolve does, once
// the linter has the tree's Realm IDs (rulelint.WithRealmIDs).
func TestLintReadsQualifiedInheritsTarget(t *testing.T) {
	dir := t.TempDir()
	setupValidRealm(t, dir)
	writeInheritEntity(t, dir, "APP", "dev.steerspec.test:APP", inheritRule{id: "APP-001", state: "P"})

	got := lintFindings(t, []string{"RL016", "RL018"}, filepath.Join(dir, "APP.json"))
	if !slices.Equal(got, []lintFinding{{"RL018", "APP.json"}}) {
		t.Errorf("findings = %v, want RL018 for the entity inheriting itself through a qualified target", got)
	}
}

// treeRealmIDs gives a sub-realm the IDs of its whole tree.
func TestTreeRealmIDs(t *testing.T) {
	dir := t.TempDir()
	setupValidRealmWithSubs(t, dir)
	want := []string{"dev.steerspec.test", "dev.steerspec.test.auth"}
	for _, d := range []string{dir, filepath.Join(dir, "auth")} {
		if got := treeRealmIDs(d); !slices.Equal(got, want) {
			t.Errorf("treeRealmIDs(%s) = %v, want %v", d, got, want)
		}
	}
	if got := treeRealmIDs(t.TempDir()); got != nil {
		t.Errorf("no manifest: %v", got)
	}
}

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// lintFinding is one diagnostic of lint --json: its code and the file it
// names.
type lintFinding struct{ code, file string }

// lintFindings runs lint --json with args and returns the findings with one
// of codes.
func lintFindings(t *testing.T, codes []string, args ...string) []lintFinding {
	t.Helper()
	out, _ := testutil.ExecuteCommand(NewRootCmd(), append(append([]string{"lint"}, args...), "--json")...)
	var diags []struct{ Code, Path string }
	if err := json.Unmarshal([]byte(out), &diags); err != nil {
		t.Fatalf("lint --json: %v\n%s", err, out)
	}
	var got []lintFinding
	for _, d := range diags {
		if slices.Contains(codes, d.Code) {
			got = append(got, lintFinding{d.Code, filepath.Base(firstPathPart(d.Path))})
		}
	}
	return got
}

// clauseRule is a Published rule with a clause and no profiles.
func clauseRule(id string) entity.Rule {
	r := makeRule(id, entity.StatePublished, verbatimBody, "github:alice")
	r.Clause = "V1.1.1"
	return r
}

var realmCheckCodes = []string{"RL031", "RL033", "RL034", "RL045"}

// TestLintRealmChecksStandardRealm: lint reports RL045 for a live rule
// without profiles in a Standard Realm that declares some, in directory,
// --cross-ref and single-file modes, as realm validate does.
func TestLintRealmChecksStandardRealm(t *testing.T) {
	dir := t.TempDir()
	setupStandardRealm(t, dir)
	setupEntityFile(t, dir, "V02", clauseRule("V02-001"))
	want := []lintFinding{{"RL045", "V02.json"}}
	for name, args := range map[string][]string{
		"directory":   {dir},
		"--cross-ref": {dir, "--cross-ref"},
		"single file": {filepath.Join(dir, "V02.json")},
	} {
		t.Run(name, func(t *testing.T) {
			if got := lintFindings(t, realmCheckCodes, args...); !slices.Equal(got, want) {
				t.Errorf("findings = %v, want %v", got, want)
			}
		})
	}
	// A single file gets only its own findings, with the path as given.
	out, _ := testutil.ExecuteCommand(NewRootCmd(), "lint", filepath.Join(dir, "V01.json"))
	testutil.AssertNotContains(t, out, "RL045")
	out, _ = testutil.ExecuteCommand(NewRootCmd(), "lint", filepath.Join(dir, "V02.json"))
	testutil.AssertContains(t, out, filepath.Join(dir, "V02.json"))
}

// TestLintRealmChecksCodeRealm: a code Realm's rule with a clause is RL034,
// and RL045 never applies there.
func TestLintRealmChecksCodeRealm(t *testing.T) {
	dir := t.TempDir()
	writeKindManifest(t, dir, "dev.test.code", false)
	copyRepoSchemas(t, dir)
	setupEntityFile(t, dir, "CODE", clauseRule("CODE-001"))
	if got, want := lintFindings(t, realmCheckCodes, dir), []lintFinding{{"RL034", "CODE.json"}}; !slices.Equal(got, want) {
		t.Errorf("findings = %v, want %v", got, want)
	}
}

// TestLintRealmChecksSubRealmKind judges each sub-realm by its own manifest:
// a Standard sub-realm of a code Realm gets RL045, a code sub-realm of a
// Standard Realm gets RL034. With --cross-ref, which reads only the files
// directly in the directory, the sub-realms' findings aren't reported.
func TestLintRealmChecksSubRealmKind(t *testing.T) {
	dir := t.TempDir()
	writeKindManifest(t, dir, "dev.test", false, "std")
	copyRepoSchemas(t, dir)
	setupEntityFile(t, dir, "TOP")
	std := filepath.Join(dir, "std")
	writeKindManifest(t, std, "dev.test.std", true)
	setupEntityFile(t, std, "V03", clauseRule("V03-001"))
	if got, want := lintFindings(t, realmCheckCodes, dir), []lintFinding{{"RL045", "V03.json"}}; !slices.Equal(got, want) {
		t.Errorf("standard sub-realm: findings = %v, want %v", got, want)
	}
	if got := lintFindings(t, realmCheckCodes, dir, "--cross-ref"); len(got) != 0 {
		t.Errorf("--cross-ref: findings = %v, want none from the sub-realm", got)
	}

	dir = t.TempDir()
	writeKindManifest(t, dir, "dev.test", true, "code")
	copyRepoSchemas(t, dir)
	code := filepath.Join(dir, "code")
	writeKindManifest(t, code, "dev.test.code", false)
	setupEntityFile(t, code, "CODE", clauseRule("CODE-001"))
	if got, want := lintFindings(t, realmCheckCodes, dir), []lintFinding{{"RL034", "CODE.json"}}; !slices.Equal(got, want) {
		t.Errorf("code sub-realm: findings = %v, want %v", got, want)
	}
}

// TestLintRealmChecksStandardNotes: a standard note naming a standard no one
// declares is RL031.
func TestLintRealmChecksStandardNotes(t *testing.T) {
	dir := t.TempDir()
	writeKindManifest(t, dir, "dev.test.code", false)
	copyRepoSchemas(t, dir)
	writeInheritFile(t, dir, "AUTH", withStandardNotes(inheritEntityJSON("AUTH", "", "",
		inheritRule{id: "AUTH-001", state: "I"}), [2]string{"AUTH-001", "owasp.asvs:V1"}))
	if got, want := lintFindings(t, realmCheckCodes, dir), []lintFinding{{"RL031", "AUTH.json"}}; !slices.Equal(got, want) {
		t.Errorf("findings = %v, want %v", got, want)
	}
}

// TestLintRealmChecksNeedARealmRoot: a directory without a realm.json, and a
// file in one, get none of the Realm-level checks.
func TestLintRealmChecksNeedARealmRoot(t *testing.T) {
	dir := t.TempDir()
	setupEntityFile(t, dir, "CODE", clauseRule("CODE-001"))
	if _, err := os.Stat(filepath.Join(dir, "realm.json")); err == nil {
		t.Fatal("the fixture must have no manifest")
	}
	for _, args := range [][]string{{dir}, {dir, "--cross-ref"}, {filepath.Join(dir, "CODE.json")}} {
		if got := lintFindings(t, realmCheckCodes, args...); len(got) != 0 {
			t.Errorf("lint %v: findings = %v, want none", args, got)
		}
	}
}

// TestLintRealmChecksNestedSubRealm follows sub_realms below the first level:
// a Standard Realm two levels down is judged by its own manifest, not by the
// code sub-realm listing it, and each finding is reported once.
func TestLintRealmChecksNestedSubRealm(t *testing.T) {
	dir := t.TempDir()
	writeKindManifest(t, dir, "dev.test", false, "a")
	copyRepoSchemas(t, dir)
	a := filepath.Join(dir, "a")
	writeKindManifest(t, a, "dev.test.a", false, "leaf")
	setupEntityFile(t, a, "AAA", clauseRule("AAA-001"))
	leaf := filepath.Join(a, "leaf")
	writeKindManifest(t, leaf, "dev.test.a.leaf", true)
	setupEntityFile(t, leaf, "V04", clauseRule("V04-001"))

	want := []lintFinding{{"RL034", "AAA.json"}, {"RL045", "V04.json"}}
	got := lintFindings(t, realmCheckCodes, dir)
	slices.SortFunc(got, func(x, y lintFinding) int { return strings.Compare(x.code+x.file, y.code+y.file) })
	if !slices.Equal(got, want) {
		t.Errorf("findings = %v, want %v", got, want)
	}
}

func TestInAny(t *testing.T) {
	dirs := []string{filepath.Join("r", "sub")}
	for path, want := range map[string]bool{
		filepath.Join("r", "sub", "X.json"):       true,
		filepath.Join("r", "sub", "in", "X.json"): true,
		filepath.Join("r", "X.json"):              false,
		filepath.Join("r", "subway", "X.json"):    false,
	} {
		if got := inAny(path, dirs); got != want {
			t.Errorf("inAny(%q) = %v, want %v", path, got, want)
		}
	}
	for name, want := range map[string]bool{"sub": true, "": false, ".": false, "..": false, "a/b": false, "../x": false} {
		if got := isPlainSubRealmName(name); got != want {
			t.Errorf("isPlainSubRealmName(%q) = %v, want %v", name, got, want)
		}
	}
}

// A sub-realm listed twice in a manifest is checked, and reported, once.
func TestLintRealmChecksDuplicateSubRealm(t *testing.T) {
	dir := t.TempDir()
	writeKindManifest(t, dir, "dev.test", false, "std", "std")
	copyRepoSchemas(t, dir)
	setupEntityFile(t, dir, "TOP")
	std := filepath.Join(dir, "std")
	writeKindManifest(t, std, "dev.test.std", true)
	setupEntityFile(t, std, "V05", clauseRule("V05-001"))
	if got, want := lintFindings(t, realmCheckCodes, dir), []lintFinding{{"RL045", "V05.json"}}; !slices.Equal(got, want) {
		t.Errorf("findings = %v, want %v", got, want)
	}
}

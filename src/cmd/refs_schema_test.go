package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// breakRuleSetVersion makes the entity file at path one the entity schema
// refuses: its rule_set.version isn't SemVer.
func breakRuleSetVersion(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(data), `"version": "0.1.0"`, `"version": "one"`, 1)
	if broken == string(data) {
		t.Fatalf("%s holds no rule_set version 0.1.0", path)
	}
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
}

// SEC-006: refs and rule show validate the rule files of the configured
// sources against their schemas before they read them, as check does.
func TestRefsAndRuleShowRefuseAnInvalidRuleFile(t *testing.T) {
	for name, run := range map[string]func(t *testing.T) (string, error){
		"refs":      func(t *testing.T) (string, error) { return runRefsCmd(t) },
		"rule show": func(t *testing.T) (string, error) { return runRuleShowCmd(t, "APP-001") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := setupRefsProject(t)
			writeRefsFile(t, dir, "README.md", "See APP-001.\n")
			breakRuleSetVersion(t, filepath.Join(dir, "rules", "APP.json"))
			out, err := run(t)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), "does not match the entity/v1.json schema")
			testutil.AssertNotContains(t, out, "APP-001")
		})
	}
}

// standards coverage reads the rule files too, and validates them first.
func TestStandardsCoverageRefusesAnInvalidRuleFile(t *testing.T) {
	dir := setupCoverageProject(t, "null", "./rules/")
	breakRuleSetVersion(t, filepath.Join(dir, "rules", "AUTH.json"))
	_, err := runCoverage(t, dir)
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "does not match the entity/v1.json schema")
}

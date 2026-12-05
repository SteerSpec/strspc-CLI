package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// The #453 cases, through strspc-manager v1.68.0: a null rule_set.hash
// (RSTHSH-007, RL049) and a number written -0 (RSTHSH-008, RL050 in an
// Entity file, RM033 in a realm manifest) fail lint and realm validate.
func TestLintReportsNullHashAndNegativeZero(t *testing.T) {
	// withHash gives body the Rule Set Hash it should have.
	withHash := func(t *testing.T, body string) string {
		t.Helper()
		h, err := entity.ComputeHash([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Replace(body, `"hash": null`, `"hash": "`+h+`"`, 1)
	}
	nullHash := regexp.MustCompile(`"hash": "[^"]*"`).ReplaceAllString(validEntityJSON, `"hash": null`)
	negZero := strings.Replace(nullHash, `"revision": 0`, `"revision": -0`, 1)
	for name, tc := range map[string]struct{ content, code string }{
		"null rule_set.hash":    {nullHash, "RL049"},
		"a revision written -0": {withHash(t, negZero), "RL050"},
	} {
		t.Run(name, func(t *testing.T) {
			setupLintTest(t)
			dir := t.TempDir()
			writeEntityFile(t, dir, "TST.json", tc.content)
			out, err := testutil.ExecuteCommand(NewRootCmd(), "lint", "--strict", filepath.Join(dir, "TST.json"))
			if err == nil {
				t.Fatalf("lint passed:\n%s", out)
			}
			testutil.AssertContains(t, out, "[error] "+tc.code)
		})
	}
}

func TestRealmValidateReportsNegativeZeroInManifest(t *testing.T) {
	setupRealmValidateTest(t)
	dir := t.TempDir()
	setupValidRealm(t, dir)
	manifest := strings.Replace(validRealmJSON, `"rule_identifier_format": null`,
		`"rule_identifier_format": null,
  "notes": [{"id": "REALM/001", "type": "rationale", "content": "x", "added_by": "github:alice", "added_at": "2026-01-01", "revision": -0}]`, 1)
	if err := os.WriteFile(filepath.Join(dir, "realm.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir)
	if err == nil {
		t.Fatalf("realm validate passed:\n%s", out)
	}
	testutil.AssertContains(t, out, "[error] RM033")
}

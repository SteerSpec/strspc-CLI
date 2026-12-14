package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// A github:// rule source may name a repository that starts with a dot, such
// as an organization's .github repository (strspc-manager #534): check
// resolves it from the cache like any other.
func TestCheckDotRepositorySource(t *testing.T) {
	dir := t.TempDir()
	sum := sha256.Sum256([]byte("rules"))
	cached := filepath.Join(dir, ".strspc", "cache", "github", "acme", ".github", "v1.0.0", hex.EncodeToString(sum[:])[:12])
	writeInheritEntity(t, cached, "ORG", "", inheritRule{id: "ORG-001", state: "P"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: github://acme/.github@v1.0.0/rules\n    scope: global\nevaluator:\n  provider: null\n")
	t.Chdir(dir)

	out, err := testutil.ExecuteCommand(NewRootCmd(), "check", "--static-only")
	if err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Checked 1 rule(s) from 1 source(s)")

	out, err = testutil.ExecuteCommand(NewRootCmd(), "rule", "show", "ORG-001")
	if err != nil {
		t.Fatalf("rule show: %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "ORG-001")
}

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// A rule of a Standard Realm declares no overrides (STDRLM-022): rule add and
// rule supersede refuse --overrides there, through entityops, and leave the
// file as it was.
func TestOverridesRefusedInStandardRealm(t *testing.T) {
	for name, args := range map[string][]string{
		"rule add":       {"add", "V01", "--body", "Verify that X MUST hold.", "--clause", "V1.1.1", "--profiles", "L1"},
		"rule supersede": {"supersede", "V01-001", "--body", "Verify that X MUST hold, fixed."},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			setupStandardRealm(t, dir)
			setupEntityFile(t, dir, "V01", standardRule("V01-001", entity.StatePublished))
			before, err := os.ReadFile(filepath.Join(dir, "V01.json"))
			if err != nil {
				t.Fatal(err)
			}
			_, err = runRule(t, append(args, "--overrides", "dev.lib:ACCT-001", "--added-by", "github:alice", "--dir", dir)...)
			if err == nil {
				t.Fatal("--overrides was accepted in a Standard Realm")
			}
			testutil.AssertContains(t, err.Error(), "STDRLM-022")
			if after, _ := os.ReadFile(filepath.Join(dir, "V01.json")); !bytes.Equal(before, after) {
				t.Error("the entity file changed")
			}
		})
	}
}

// In a code Realm the override is recorded on the new rule by entityops, and
// the file's hash covers it.
func TestOverridesRecordedInCodeRealm(t *testing.T) {
	dir := t.TempDir()
	setupEntityFile(t, dir, "SAV", makeRule("SAV-001", entity.StateDraft, "Do X.", "github:alice"))
	if out, err := runRule(t, "add", "SAV", "--body", "Do Y.", "--overrides", " dev.lib:ACCT-001 ", "--added-by", "github:alice", "--dir", dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f := loadEntityFile(t, dir, "SAV")
	if r := f.Rules[1]; r.Overrides == nil || *r.Overrides != "dev.lib:ACCT-001" {
		t.Errorf("new rule = %+v, want overrides dev.lib:ACCT-001 (trimmed)", r)
	}
	assertFileHashFresh(t, dir, "SAV")

	_, err := runRule(t, "add", "SAV", "--body", "Do Z.", "--overrides", "not a rule", "--added-by", "github:alice", "--dir", dir)
	if err == nil {
		t.Fatal("a malformed --overrides was accepted")
	}
	testutil.AssertContains(t, err.Error(), "invalid overrides")
}

package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// SEC-006: the rule and entity commands validate an entity file against its
// schema before they use its rules. An entity whose version isn't SemVer is
// refused by the entity schema, so each command fails before it reads the
// file's content, and leaves it as it was.

const entitySchemaRefusal = "does not match the entity/v1.json schema"

// invalidEntity writes TST, with sub-entity TSTSUB and rule TST-001, whose
// rule_set.version the schema refuses.
func invalidEntity(t *testing.T, dir string) []byte {
	t.Helper()
	setupEntityFileWithSub(t, dir, "TST", "TSTSUB")
	editEntityFile(t, dir, "TST", func(f *entity.File) {
		f.Rules = []entity.Rule{makeRule("TST-001", "D", "Rule", "github:alice")}
		f.RuleSet.Version = "one"
	})
	data, err := os.ReadFile(filepath.Join(dir, "TST.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEntityCommandsRefuseAnInvalidEntityFile(t *testing.T) {
	for name, args := range map[string][]string{
		"rule promote":                  {"rule", "promote", "TST-001"},
		"rule add --sub-entity":         {"rule", "add", "TST", "--sub-entity", "TSTSUB", "--body", "Must do it."},
		"entity standards list":         {"entity", "standards", "list", "TST"},
		"entity standards list sub":     {"entity", "standards", "list", "TSTSUB"},
		"entity standards add sub":      {"entity", "standards", "add", "TSTSUB", "--id", "owasp.asvs", "--relation", "implements", "--version", "4.0.3"},
		"entity standards remove sub":   {"entity", "standards", "remove", "TSTSUB", "--id", "owasp.asvs"},
		"rule update (modifyEntity)":    {"rule", "update", "TST-001", "--body", "Must do it again."},
		"entity standards add (modify)": {"entity", "standards", "add", "TST", "--id", "owasp.asvs", "--relation", "implements", "--version", "4.0.3"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			before := invalidEntity(t, dir)
			_, err := testutil.ExecuteCommand(NewRootCmd(), append(args, "--dir", dir)...)
			if err == nil {
				t.Fatal("want a schema refusal, got none")
			}
			testutil.AssertContains(t, err.Error(), entitySchemaRefusal)
			if after, _ := os.ReadFile(filepath.Join(dir, "TST.json")); !bytes.Equal(before, after) {
				t.Error("entity file changed")
			}
		})
	}
}

// The base copy rule update and note update compare against is validated too.
func TestUpdateBaseRefusesAnInvalidBaseEntity(t *testing.T) {
	for name, args := range map[string][]string{
		"rule update": {"rule", "update", "TST-001", "--body", "Reworded."},
		"note update": {"note", "update", "TST-001/01", "--body", "Reworded."},
	} {
		t.Run(name, func(t *testing.T) {
			dir, commit := baseRepo(t, func(d string) { oneRule(d, t) })
			addTestNote(t, dir, "TST-001", "rationale", "first")
			editEntityFile(t, dir, "TST", func(f *entity.File) { f.RuleSet.Version = "one" })
			base := commit("invalid base")
			editEntityFile(t, dir, "TST", func(f *entity.File) { f.RuleSet.Version = "0.1.1" })
			commit("fixed")

			_, err := testutil.ExecuteCommand(NewRootCmd(), append(args, "--dir", dir, "--base", base)...)
			if err == nil {
				t.Fatal("want a schema refusal of the base copy, got none")
			}
			testutil.AssertContains(t, err.Error(), entitySchemaRefusal)
			testutil.AssertContains(t, err.Error(), "at "+base)
		})
	}
}

// The shared loader refuses a link, as a Realm tree holds none, and returns
// the file parsed from the bytes it validated.
func TestLoadValidatedEntity(t *testing.T) {
	dir := t.TempDir()
	setupEntityFile(t, dir, "TST")
	f, err := loadValidatedEntity(context.Background(), filepath.Join(dir, "TST.json"))
	if err != nil || f == nil || f.Entity.ID != "TST" {
		t.Fatalf("got %v, %v; want TST", f, err)
	}
	if _, err := loadValidatedEntity(context.Background(), filepath.Join(dir, "NOPE.json")); err == nil {
		t.Error("a missing file must be an error")
	}
	link := filepath.Join(dir, "LINK.json")
	if err := os.Symlink(filepath.Join(dir, "TST.json"), link); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	if _, err := loadValidatedEntity(context.Background(), link); err == nil {
		t.Error("a linked entity file must be refused")
	}
}

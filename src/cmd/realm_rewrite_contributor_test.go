package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// One contributor identifier maps to another only within one contributor
// (CTRB-011): with no contributor listing both, the rewrite is refused and
// the file is left as it was.
func TestRealmRewriteAddedByRefusesAnotherContributor(t *testing.T) {
	dir := t.TempDir()
	setupEntityFile(t, dir, "AAA", makeRule("AAA-001", "D", "The system MUST run.", "github:alice"))
	before := readBytes(t, filepath.Join(dir, "AAA.json"))

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "rewrite-added-by", "--map", "github:alice=github:bob", "--dir", dir)
	if err == nil || !strings.Contains(err.Error(), "CTRB-011") {
		t.Fatalf("error = %v, want CTRB-011", err)
	}
	if after := readBytes(t, filepath.Join(dir, "AAA.json")); after != before {
		t.Error("the entity file changed on a refused rewrite")
	}
}

// A change of case is the same GitHub login, listed or not; a value that is
// not an identifier still migrates to one.
func TestRealmRewriteAddedByCaseAndMigration(t *testing.T) {
	dir := t.TempDir()
	setupEntityFile(t, dir, "AAA",
		makeRule("AAA-001", "D", "The system MUST run.", "github:alice"),
		makeRule("AAA-002", "D", "The system MUST stop.", "@carol"))
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "rewrite-added-by",
		"--map", "github:alice=github:Alice", "--map", "@carol=github:carol", "--dir", dir); err != nil {
		t.Fatalf("rewrite-added-by: %v\n%s", err, out)
	}
	rules := loadEntityFile(t, dir, "AAA").Rules
	if rules[0].AddedBy != "github:Alice" || rules[1].AddedBy != "github:carol" {
		t.Errorf("added_by = %q, %q", rules[0].AddedBy, rules[1].AddedBy)
	}
}

// A Realm Note's author follows the same rule: github:bob isn't
// github:carol, so the rewrite is refused and realm.json kept.
func TestRealmRewriteAddedByRefusesRealmNoteToAnotherContributor(t *testing.T) {
	dir := t.TempDir()
	setupNotesRealmTree(t, dir)
	sub := filepath.Join(dir, "auth", "realm.json")
	before := readBytes(t, sub)

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "rewrite-added-by", "--map", "github:bob=github:carol", "--dir", dir)
	if err == nil || !strings.Contains(err.Error(), "CTRB-011") || !strings.Contains(err.Error(), "REALM/002") {
		t.Fatalf("error = %v, want CTRB-011 for REALM/002", err)
	}
	if after := readBytes(t, sub); after != before {
		t.Error("the sub-realm manifest changed on a refused rewrite")
	}
}

// A sub-realm's entity files use the parent's contributors (CTRB-006): the
// rename listed there lets a rule in the sub-realm follow it.
func TestRealmRewriteAddedBySubRealmUsesParentContributors(t *testing.T) {
	dir := t.TempDir()
	setupNotesRealmTree(t, dir)
	sub := filepath.Join(dir, "auth")
	setupEntityFile(t, sub, "AUTH", makeRule("AUTH-001", "D", "The system MUST log in.", "github:alice"))

	res := runRewriteJSON(t, "--map", "github:alice=github:alice-gh", "--dir", dir)
	found := false
	for _, u := range res.Updated {
		if u.Entity == "AUTH" {
			found = true
		}
	}
	if !found {
		t.Errorf("AUTH wasn't rewritten: %+v", res.Updated)
	}
	if got := loadEntityFile(t, sub, "AUTH").Rules[0].AddedBy; got != "github:alice-gh" {
		t.Errorf("AUTH-001 added_by = %q, want github:alice-gh", got)
	}
}

// A refusal anywhere in the tree, here a sub-realm's Realm Note, leaves
// every file as it was, entity files the walk had already rewritten in
// memory included.
func TestRealmRewriteAddedByRefusalWritesNothing(t *testing.T) {
	dir := t.TempDir()
	setupNotesRealmTree(t, dir)
	sub := filepath.Join(dir, "auth")
	setupEntityFile(t, sub, "AUTH", makeRule("AUTH-001", "D", "The system MUST log in.", "github:alice"))
	paths := []string{
		filepath.Join(dir, "MYE.json"), filepath.Join(sub, "AUTH.json"),
		filepath.Join(dir, "realm.json"), filepath.Join(sub, "realm.json"),
	}
	before := map[string]string{}
	for _, p := range paths {
		before[p] = readBytes(t, p)
	}

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "rewrite-added-by",
		"--map", "github:alice=github:alice-gh", "--map", "github:bob=github:carol", "--dir", dir)
	if err == nil || !strings.Contains(err.Error(), "REALM/002") {
		t.Fatalf("error = %v, want the refusal of REALM/002", err)
	}
	for _, p := range paths {
		if after := readBytes(t, p); after != before[p] {
			t.Errorf("%s changed on a refused rewrite", p)
		}
	}
}

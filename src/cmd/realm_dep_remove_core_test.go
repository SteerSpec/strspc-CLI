package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// A top-level realm keeps its core dependency: removing it is refused, names
// the realm and the way to change the version, and leaves realm.json as it
// was.
func TestRealmDepRemoveKeepsCoreOfTopLevelRealm(t *testing.T) {
	// A directory a shell would split, so the suggestion must quote it.
	dir := filepath.Join(t.TempDir(), "my rules")
	setupValidRealm(t, dir)
	writeRealmDeps(t, dir, entity.RealmDep{RealmID: coreRealmID, Version: "0.1.0"})
	before := readBytes(t, filepath.Join(dir, "realm.json"))

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "dep", "remove", coreRealmID, "--dir", dir)
	if err == nil {
		t.Fatal("removing the core dependency of a top-level realm succeeded")
	}
	for _, want := range []string{"dev.steerspec.test", "top-level realm", "RM034", "realm dep upgrade " + coreRealmID + " --to <version> --dir " + shellQuote(dir)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't contain %q", err, want)
		}
	}
	if after := readBytes(t, filepath.Join(dir, "realm.json")); after != before {
		t.Errorf("realm.json changed on a refused remove:\n%s", after)
	}
}

// A sub-realm inherits its parent's dependencies (RLM-014), so it may drop
// its own core dependency.
func TestRealmDepRemoveCoreOfSubRealm(t *testing.T) {
	dir := t.TempDir()
	setupValidRealmWithSubs(t, dir)
	sub := filepath.Join(dir, "auth")
	writeRealmDeps(t, sub, entity.RealmDep{RealmID: coreRealmID, Version: "0.1.0"})

	if out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "dep", "remove", coreRealmID, "--dir", sub); err != nil {
		t.Fatalf("removing the core dependency of a sub-realm: %v\n%s", err, out)
	}
	if deps := readRealmDeps(t, sub); len(deps) != 0 {
		t.Errorf("dependencies = %v, want none", deps)
	}
}

// The core realm itself is exempt: removing its dependencies is never refused
// for want of a core dependency.
func TestRealmDepRemoveFromCoreRealm(t *testing.T) {
	dir := t.TempDir()
	setupValidRealm(t, dir)
	editRealmJSON(t, dir, func(m map[string]any) { m["realm"].(map[string]any)["id"] = coreRealmID })
	writeRealmDeps(t, dir, entity.RealmDep{RealmID: "dev.lib", Version: "0.1.0"})

	if out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "dep", "remove", "dev.lib", "--dir", dir); err != nil {
		t.Fatalf("removing a dependency of the core realm: %v\n%s", err, out)
	}
}

func TestRefuseCoreRemoval(t *testing.T) {
	dir := t.TempDir()
	core := entity.RealmDep{RealmID: coreRealmID, Version: "0.1.0"}
	lib := entity.RealmDep{RealmID: "dev.lib", Version: "0.1.0"}
	realm := func(id string, deps ...entity.RealmDep) *entity.RealmFile {
		rf := &entity.RealmFile{Dependencies: deps}
		rf.Realm.ID = id
		return rf
	}
	tests := []struct {
		name    string
		rf      *entity.RealmFile
		after   []entity.RealmDep
		refused bool
	}{
		{"drops core", realm("dev.app", core, lib), []entity.RealmDep{lib}, true},
		{"keeps core", realm("dev.app", core, lib), []entity.RealmDep{core}, false},
		{"never had core", realm("dev.app", lib), nil, false},
		{"core itself", realm(coreRealmID, core), nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := refuseCoreRemoval(dir, tt.rf, tt.after); (err != nil) != tt.refused {
				t.Errorf("refuseCoreRemoval = %v, want refused %v", err, tt.refused)
			}
		})
	}
}

package cmd

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// A top-level realm keeps its core dependency: removing it is refused, names
// the realm and the command that changes the dependency in place (realm dep
// upgrade for a source it moves, else realm dep add --replace), and leaves
// realm.json as it was.
func TestRealmDepRemoveKeepsCoreOfTopLevelRealm(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"release tag", coreSource, "`strspc realm dep upgrade " + coreRealmID + " --to <version> --dir %s`"},
		{"local", "../core", "`strspc realm dep add '" + coreRealmID + "@<version>=../core' --replace --dir %s`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A directory a shell would split, so the suggestion must quote it.
			dir := filepath.Join(t.TempDir(), "my rules")
			setupValidRealm(t, dir)
			writeRealmDeps(t, dir, entity.RealmDep{RealmID: coreRealmID, Version: "0.1.0", Source: tc.source})
			before := readBytes(t, filepath.Join(dir, "realm.json"))

			_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "dep", "remove", coreRealmID, "--dir", dir)
			if err == nil {
				t.Fatal("removing the core dependency of a top-level realm succeeded")
			}
			for _, want := range []string{"dev.steerspec.test", "top-level realm", "RM034", fmt.Sprintf(tc.want, shellQuote(dir))} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q doesn't contain %q", err, want)
				}
			}
			if after := readBytes(t, filepath.Join(dir, "realm.json")); after != before {
				t.Errorf("realm.json changed on a refused remove:\n%s", after)
			}
		})
	}
}

// realm dep add --replace re-pins core in one write, keeping a local source
// realm dep upgrade can't move.
func TestRealmDepAddReplaceCore(t *testing.T) {
	dir := t.TempDir()
	setupValidRealm(t, dir)
	writeRealmDeps(t, dir,
		entity.RealmDep{RealmID: "dev.lib", Version: "0.1.0"},
		entity.RealmDep{RealmID: coreRealmID, Version: "0.1.0", Source: "../core"})

	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "dep", "add", coreRealmID+"@0.2.0=../core", "--replace", "--dir", dir)
	if err != nil {
		t.Fatalf("realm dep add --replace: %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Replaced dependency "+coreRealmID+"@0.2.0")
	want := []entity.RealmDep{
		{RealmID: "dev.lib", Version: "0.1.0"},
		{RealmID: coreRealmID, Version: "0.2.0", Source: "../core"},
	}
	if got := readRealmDeps(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("dependencies = %+v, want %+v", got, want)
	}
}

func TestRealmDepAddReplaceRefusals(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"existing without --replace", []string{coreRealmID + "@0.2.0=../core"}, "pass --replace"},
		{"--replace with no entry", []string{"dev.lib@0.1.0", "--replace"}, `no dependency "dev.lib" to replace`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			setupValidRealm(t, dir)
			writeRealmDeps(t, dir, entity.RealmDep{RealmID: coreRealmID, Version: "0.1.0", Source: "../core"})
			before := readBytes(t, filepath.Join(dir, "realm.json"))
			args := append(append([]string{"realm", "dep", "add"}, tt.args...), "--dir", dir)
			if _, err := testutil.ExecuteCommand(NewRootCmd(), args...); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			if after := readBytes(t, filepath.Join(dir, "realm.json")); after != before {
				t.Error("realm.json changed on a refused add")
			}
		})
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

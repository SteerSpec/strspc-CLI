package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/remote"
)

// coreDeps returns the dependencies on dev.steerspec.core the manifest in
// target declares.
func coreDeps(t *testing.T, target string) []entity.RealmDep {
	t.Helper()
	rf, err := entity.LoadRealm(filepath.Join(target, "realm.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out []entity.RealmDep
	for _, d := range rf.Dependencies {
		if d.RealmID == coreRealmID {
			out = append(out, d)
		}
	}
	return out
}

// realm init declares a dependency on the core release it vendors the
// schemas from (RLM-031), in the form --dependency writes, and says so.
func TestRealmInitDeclaresCoreDependency(t *testing.T) {
	for name, tc := range map[string]struct {
		args    []string
		version string
	}{
		"latest":          {nil, "9.9.9"},
		"--core-version":  {[]string{"--core-version", "1.21.0"}, "1.21.0"},
		"--kind standard": {append([]string{"--core-version", "1.22.0"}, standardInitArgs...), "1.22.0"},
	} {
		t.Run(name, func(t *testing.T) {
			setupSchemaServer(t)
			target := filepath.Join(t.TempDir(), "rules")
			out, err := runRealmInit(t, target, tc.args...)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			want, err := parseDependency(coreDependencyArg("v" + tc.version))
			if err != nil {
				t.Fatal(err)
			}
			if got := coreDeps(t, target); len(got) != 1 || got[0] != want {
				t.Errorf("core dependencies = %+v, want %+v", got, want)
			}
			testutil.AssertContains(t, out, "Depends on "+coreRealmID+" "+tc.version+", whose schemas are in _schema/ (RLM-031)")
		})
	}
}

// A --dependency on core is the one the manifest declares: no second one is
// added, and a --core-version that differs is refused before anything is
// written.
func TestRealmInitCoreDependencyFlag(t *testing.T) {
	setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")
	dep := coreDependencyArg("v1.21.0")
	if out, err := runRealmInit(t, target, "--dependency", dep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := coreDeps(t, target); len(got) != 1 || got[0].Version != "1.21.0" {
		t.Errorf("core dependencies = %+v, want one at 1.21.0", got)
	}

	target = filepath.Join(t.TempDir(), "rules")
	_, err := runRealmInit(t, target, "--dependency", dep, "--core-version", "1.22.0")
	if err == nil {
		t.Fatal("a --core-version that differs from the core dependency was accepted")
	}
	testutil.AssertContains(t, err.Error(), "conflicts with the "+coreRealmID+" dependency")
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("refused init left %s behind: %v", target, err)
	}
}

// Offline, with no release cached, realm init fails as before and writes no
// manifest: never a dependency on a release whose schemas aren't vendored.
func TestRealmInitOfflineWritesNoDependency(t *testing.T) {
	setupSchemaServer(t)
	latest := latestReleaseTag
	latestReleaseTag = func(context.Context, remote.Ref, string) (string, error) { return "", errors.New("offline") }
	t.Cleanup(func() { latestReleaseTag = latest })
	target := filepath.Join(t.TempDir(), "rules")
	if _, err := runRealmInit(t, target); err == nil {
		t.Fatal("realm init succeeded with no release to vendor")
	}
	if _, err := os.Stat(filepath.Join(target, "realm.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("realm.json was written: %v", err)
	}
}

// The core Realm itself depends on no core (RLM-031 leaves it out).
func TestRealmInitCoreRealmHasNoCoreDependency(t *testing.T) {
	setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "core")
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", coreRealmID, "--title", "Core")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := coreDeps(t, target); len(got) != 0 {
		t.Errorf("core depends on %+v, want nothing", got)
	}
	testutil.AssertNotContains(t, out, "Depends on")
}

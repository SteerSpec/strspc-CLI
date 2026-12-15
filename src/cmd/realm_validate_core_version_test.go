package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/realmlint"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/rulelint"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// userRealmCache points the user cache at a temporary directory and returns
// the cache realm validate fetches dependencies into.
func userRealmCache(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "AppData", "Local"))
	dir, err := os.UserCacheDir()
	if err != nil {
		t.Skipf("no user cache directory: %v", err)
	}
	return filepath.Join(dir, "strspc", "realms")
}

// setupRealmCoreVersion writes the realm dev.app in a temporary directory,
// depending on core at olderCore from GitHub, and core's two releases in the
// user cache: SAV overrides RUL-002, which only newerCore has. It returns the
// realm directory and the core versions the schema fetchers were built with.
func setupRealmCoreVersion(t *testing.T) (dir string, versions *[]string) {
	t.Helper()
	cache := userRealmCache(t)
	writeCoreInCache(t, cache, olderCore, inheritRule{id: "RUL-001", state: "P"})
	writeCoreInCache(t, cache, newerCore, inheritRule{id: "RUL-001", state: "P"}, inheritRule{id: "RUL-002", state: "P"})

	dir = filepath.Join(t.TempDir(), "rules")
	writeRealmManifest(t, dir, "dev.app",
		fmt.Sprintf(`{"realm_id": %q, "version": %q, "source": %q}`, coreRealmID, strings.TrimPrefix(olderCore, "v"), coreSourceFor(olderCore)))
	writeInheritEntity(t, dir, "SAV", coreRealmID+":RUL",
		inheritRule{id: "SAV-001", state: "P", overrides: coreRealmID + ":RUL-002"})
	writeFile(t, dir, "_schema/entity.v1.schema.json", `{"$id": "entity-v1"}`)
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", "--all", "--dir", dir); err != nil {
		t.Fatalf("rehash: %v\n%s", err, out)
	}

	var got []string
	orig := newRealmValidator
	t.Cleanup(func() { newRealmValidator = orig })
	newRealmValidator = func(_ string, strict, recursive, _ bool, schemaOpts []schema.Option) *realmValidatorSet {
		var c schema.Config
		for _, o := range schemaOpts {
			o(&c)
		}
		got = append(got, c.CoreVersion)
		rl := rulelint.New(rulelint.WithStrict(strict))
		return &realmValidatorSet{
			realmLinter: realmlint.New(realmlint.WithStrict(strict), entityLinting(recursive, rl)),
			ruleLinter:  rl,
		}
	}
	return dir, &got
}

func TestRealmValidateCoreVersion(t *testing.T) {
	dir, versions := setupRealmCoreVersion(t)
	manifest := readBytes(t, filepath.Join(dir, "realm.json"))

	// At the pin, RUL-002 doesn't exist: the override names nothing.
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir)
	if err == nil || !strings.Contains(out, "RR015") {
		t.Fatalf("at the pin: err %v, want RR015\n%s", err, out)
	}
	testutil.AssertNotContains(t, out, "Core rules:")
	if (*versions)[0] != "" {
		t.Errorf("schemas of core %q without the flag", (*versions)[0])
	}

	*versions = nil
	out, err = testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir, "--recursive", "--core-version", strings.TrimPrefix(newerCore, "v"))
	if err != nil {
		t.Fatalf("with --core-version: %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Core rules: "+newerCore+" (--core-version; realm.json pins core @"+olderCore+")")
	if len(*versions) != 1 || (*versions)[0] != strings.TrimPrefix(newerCore, "v") {
		t.Errorf("schema fetchers built with core %v, want %s", *versions, newerCore)
	}
	if readBytes(t, filepath.Join(dir, "realm.json")) != manifest {
		t.Error("--core-version changed realm.json")
	}

	// JSON stays one document; the line goes to stderr.
	stdout, stderr, err := executeSplit("realm", "validate", dir, "--json", "--core-version", newerCore)
	if err != nil {
		t.Fatalf("--json: %v", err)
	}
	var diags []result.Diagnostic
	if jerr := json.Unmarshal([]byte(stdout), &diags); jerr != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", jerr, stdout)
	}
	testutil.AssertContains(t, stderr, "Core rules: "+newerCore)
}

func TestRealmValidateCoreVersionRefusals(t *testing.T) {
	for _, v := range []string{"main", "abc1234", "1.21.0-rc.1"} {
		t.Run(v, func(t *testing.T) {
			dir, _ := setupRealmCoreVersion(t)
			_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir, "--core-version", v)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), "invalid --core-version")
		})
	}
	t.Run("latest unknown", func(t *testing.T) {
		dir, _ := setupRealmCoreVersion(t)
		stubLatestCore(t, "", errors.New("offline"))
		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir, "--core-version", "latest")
		assertExit(t, err, exitConfig)
		testutil.AssertContains(t, err.Error(), "offline")
	})
	t.Run("latest", func(t *testing.T) {
		dir, _ := setupRealmCoreVersion(t)
		stubLatestCore(t, newerCore, nil)
		out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir, "--core-version", "latest")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		testutil.AssertContains(t, out, "Core rules: "+newerCore)
	})
	for name, dep := range map[string]string{
		"no core dependency": "",
		"local core":         fmt.Sprintf(`{"realm_id": %q, "version": "1.20.0", "source": "../core/"}`, coreRealmID),
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := setupRealmCoreVersion(t)
			var deps []string
			if dep != "" {
				deps = append(deps, dep)
				makeRepo(t, filepath.Dir(dir))
				writeRealmManifest(t, filepath.Join(filepath.Dir(dir), "core"), coreRealmID)
			}
			writeRealmManifest(t, dir, "dev.app", deps...)
			stubLatestCore(t, "", errors.New("latest must not be looked up"))
			_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir, "--core-version", "latest")
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), "--core-version needs a github:// "+coreRealmID+" dependency")
		})
	}
	t.Run("with --core", func(t *testing.T) {
		dir, _ := setupRealmCoreVersion(t)
		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", dir, "--core", "--core-version", newerCore)
		if err == nil || !strings.Contains(err.Error(), "core-version") {
			t.Errorf("got %v, want a refusal", err)
		}
	})
}

// The override reaches the schema fetcher of a sub-realm too, also one that
// pins core itself under a parent that doesn't, which gets its own linter.
func TestRealmValidateCoreVersionReachesSubRealms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rules")
	writeRealmManifest(t, dir, "dev.app")
	manifest := strings.Replace(readBytes(t, filepath.Join(dir, "realm.json")), `"dependencies"`, `"sub_realms": ["web"], "dependencies"`, 1)
	writeRefsFile(t, dir, "realm.json", manifest)
	sub := filepath.Join(dir, "web")
	writeRealmManifest(t, sub, "dev.app.web",
		fmt.Sprintf(`{"realm_id": %q, "version": %q, "source": %q}`, coreRealmID, strings.TrimPrefix(olderCore, "v"), coreSourceFor(olderCore)))
	writeInheritEntity(t, sub, "WEB", "", inheritRule{id: "WEB-001", state: "P"})

	var versions []string
	orig := newSchemaFetcher
	t.Cleanup(func() { newSchemaFetcher = orig })
	newSchemaFetcher = func(opts ...schema.Option) *schema.Fetcher {
		var c schema.Config
		for _, o := range opts {
			o(&c)
		}
		versions = append(versions, c.CoreVersion)
		return orig(opts...)
	}
	noDeps := func(context.Context, string, entity.RealmDep) (string, error) { return "", errors.New("offline") }
	ov := realmCoreVersion{tag: newerCore}
	vs := buildRealmValidator(dir, false, true, false, ov.schemaOpts(), noDeps)
	vs.ruleLinter.LintRealm(t.Context(), dir)

	if len(versions) < 2 {
		t.Fatalf("schema fetchers built: %v, want the root's and the sub-realm's", versions)
	}
	for _, v := range versions {
		if v != strings.TrimPrefix(newerCore, "v") {
			t.Errorf("a schema fetcher uses core %q, want %s for every realm: %v", v, newerCore, versions)
		}
	}
}

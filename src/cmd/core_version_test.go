package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/remote"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// Two old core releases: RUL-002 exists only in the newer one, so a citation
// of it, or the rule count, tells which release a run used.
const (
	olderCore = "v1.20.0"
	newerCore = "v1.21.0"
)

func coreSourceFor(tag string) string {
	return "github://SteerSpec/strspc-rules@" + tag + "/rules/core"
}

// writeCachedCore fills the cache with core at tag, as a sync would.
func writeCachedCore(t *testing.T, project, tag string, rules ...inheritRule) {
	t.Helper()
	writeCoreInCache(t, filepath.Join(project, ".strspc", "cache"), tag, rules...)
}

// writeCoreInCache writes core at tag in the fetcher cache cacheDir.
func writeCoreInCache(t *testing.T, cacheDir, tag string, rules ...inheritRule) {
	t.Helper()
	sum := sha256.Sum256([]byte("rules/core"))
	dir := filepath.Join(cacheDir, "github", "SteerSpec", "strspc-rules", tag, hex.EncodeToString(sum[:])[:12])
	writeRealmManifest(t, dir, coreRealmID)
	// The release's own version, which a dependency on it must declare (RR004).
	writeRefsFile(t, dir, "realm.json", strings.Replace(readBytes(t, filepath.Join(dir, "realm.json")),
		`"version": "1.0.0"`, `"version": "`+strings.TrimPrefix(tag, "v")+`"`, 1))
	writeInheritEntity(t, dir, "RUL", "", rules...)
}

// setupCoreVersionProject writes the realm dev.app in rules/, which depends on
// core at pin, a config listing it and core at pin, and both core releases in
// the cache; it moves into the project.
func setupCoreVersionProject(t *testing.T, pin string) string {
	t.Helper()
	dir := t.TempDir()
	writeCachedCore(t, dir, olderCore, inheritRule{id: "RUL-001", state: "P"})
	writeCachedCore(t, dir, newerCore, inheritRule{id: "RUL-001", state: "P"}, inheritRule{id: "RUL-002", state: "P"})
	rules := filepath.Join(dir, "rules")
	writeRealmManifest(t, rules, "dev.app",
		fmt.Sprintf(`{"realm_id": %q, "version": %q, "source": %q}`, coreRealmID, strings.TrimPrefix(pin, "v"), coreSourceFor(pin)))
	writeInheritEntity(t, rules, "APP", "", inheritRule{id: "APP-001", state: "P"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\n  - source: "+coreSourceFor(pin)+
		"\n    scope: global\nevaluator:\n  provider: null\nfail_on: []\n")
	t.Chdir(dir)
	return dir
}

// stubLatestCore makes core's latest release tag, or err.
func stubLatestCore(t *testing.T, tag string, err error) {
	t.Helper()
	orig := latestReleaseTag
	t.Cleanup(func() { latestReleaseTag = orig })
	latestReleaseTag = func(_ context.Context, ref remote.Ref, _ string) (string, error) {
		if ref.Owner != "SteerSpec" || ref.Repo != "strspc-rules" {
			t.Errorf("latest release of %s/%s asked, want SteerSpec/strspc-rules", ref.Owner, ref.Repo)
		}
		return tag, err
	}
}

func readBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRefsCoreVersionJudgesAgainstThatRelease(t *testing.T) {
	t.Run("newer than the pin", func(t *testing.T) {
		dir := setupCoreVersionProject(t, olderCore)
		writeRefsFile(t, dir, "SPEC.md", "See RUL-002.\n")
		_, err := runRefsCmd(t, "SPEC.md")
		assertExit(t, err, exitViolations)

		config, manifest := readBytes(t, ".strspc/config.yaml"), readBytes(t, "rules/realm.json")
		out, err := runRefsCmd(t, "SPEC.md", "--core-version", strings.TrimPrefix(newerCore, "v"))
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "Core rules: "+newerCore+" (--core-version; the config pins "+olderCore+")")
		if readBytes(t, ".strspc/config.yaml") != config || readBytes(t, "rules/realm.json") != manifest {
			t.Error("--core-version changed the config or realm.json")
		}
	})
	t.Run("older than the pin, realm dependency included", func(t *testing.T) {
		dir := setupCoreVersionProject(t, newerCore)
		writeRefsFile(t, dir, "SPEC.md", "See RUL-002.\n")
		_, err := runRefsCmd(t, "SPEC.md")
		assertExit(t, err, exitOK)
		// The realm's own core dependency moves too: RUL-002 can't be
		// reached through it at the pinned release.
		out, err := runRefsCmd(t, "SPEC.md", "--core-version", olderCore)
		assertExit(t, err, exitViolations)
		testutil.AssertContains(t, out, "RF001")
	})
	t.Run("JSON stays one document", func(t *testing.T) {
		dir := setupCoreVersionProject(t, olderCore)
		writeRefsFile(t, dir, "SPEC.md", "See RUL-002.\n")
		stdout, stderr, err := executeSplit("refs", "SPEC.md", "--json", "--core-version", newerCore)
		assertExit(t, err, exitOK)
		var diags []json.RawMessage
		if err := json.Unmarshal([]byte(stdout), &diags); err != nil {
			t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout)
		}
		testutil.AssertContains(t, stderr, "Core rules: "+newerCore)
	})
}

func TestCheckCoreVersionNamesTheReleaseUsed(t *testing.T) {
	setupCoreVersionProject(t, olderCore)
	stubLatestCore(t, newerCore, nil)
	out, _, err := executeSplit("check", "--static-only", "--format", "json", "--core-version", "latest")
	assertExit(t, err, exitOK)
	var got checkOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if got.CoreVersion != newerCore || got.CorePinned != olderCore {
		t.Errorf("core_version %q, core_pinned %q; want %q, %q", got.CoreVersion, got.CorePinned, newerCore, olderCore)
	}
	if got.RuleCount != 3 {
		t.Errorf("rule_count %d, want 3 (APP-001, RUL-001, RUL-002)", got.RuleCount)
	}

	stdout, stderr, err := executeSplit("check", "--static-only", "--verbose", "--core-version", "v1.21.0")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, stdout, "core "+newerCore+" (--core-version; the config pins "+olderCore+")")
	testutil.AssertContains(t, stderr, "core: "+newerCore+" for this run (--core-version), in place of "+olderCore)

	out, _, err = executeSplit("check", "--static-only", "--format", "json")
	assertExit(t, err, exitOK)
	if strings.Contains(out, "core_version") || strings.Contains(out, "core_pinned") {
		t.Errorf("JSON names a core version without the flag:\n%s", out)
	}
}

func TestCoreVersionRefusals(t *testing.T) {
	type cmdArgs func(v string) []string
	commands := map[string]cmdArgs{
		"check": func(v string) []string { return []string{"check", "--static-only", "--core-version", v} },
		"refs":  func(v string) []string { return []string{"refs", "--core-version", v} },
		"lint":  func(v string) []string { return []string{"lint", "rules", "--core-version", v} },
	}
	for _, v := range []string{"main", "abc1234", "1.21.0-rc.1", "1.21", ""} {
		for name, args := range commands {
			if v == "" {
				continue // an empty value is no override
			}
			t.Run(name+" "+v, func(t *testing.T) {
				setupCoreVersionProject(t, olderCore)
				_, err := testutil.ExecuteCommand(NewRootCmd(), args(v)...)
				assertExit(t, err, exitConfig)
				testutil.AssertContains(t, err.Error(), "invalid --core-version")
				testutil.AssertContains(t, err.Error(), "must be a release version such as 1.25.0, or latest")
			})
		}
	}
	for name, args := range commands {
		t.Run(name+" latest unknown", func(t *testing.T) {
			setupCoreVersionProject(t, olderCore)
			stubLatestCore(t, "", errors.New("offline"))
			_, err := testutil.ExecuteCommand(NewRootCmd(), args("latest")...)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), "--core-version latest: resolving core's latest release")
			testutil.AssertContains(t, err.Error(), "offline")
		})
		t.Run(name+" latest not a release", func(t *testing.T) {
			setupCoreVersionProject(t, olderCore)
			stubLatestCore(t, "nightly", nil)
			_, err := testutil.ExecuteCommand(NewRootCmd(), args("LATEST")...)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), `core's latest release "nightly" is not a release version`)
		})
	}
}

func TestCoreVersionNeedsAGitHubCoreSource(t *testing.T) {
	for name, sources := range map[string]string{
		"no core source": "  - source: ./rules/\n    scope: local\n",
		"local core":     "  - source: ./rules/\n    scope: local\n  - source: ./core/\n    scope: global\n",
	} {
		for _, command := range []string{"check", "refs"} {
			t.Run(name+" "+command, func(t *testing.T) {
				dir := t.TempDir()
				writeRealmManifest(t, filepath.Join(dir, "rules"), "dev.app")
				writeInheritEntity(t, filepath.Join(dir, "rules"), "APP", "", inheritRule{id: "APP-001", state: "P"})
				writeRealmManifest(t, filepath.Join(dir, "core"), coreRealmID)
				writeInheritEntity(t, filepath.Join(dir, "core"), "RUL", "", inheritRule{id: "RUL-001", state: "P"})
				writeRawCheckConfig(t, dir, "rules:\n"+sources+"evaluator:\n  provider: null\nfail_on: []\n")
				t.Chdir(dir)
				stubLatestCore(t, "", errors.New("latest must not be looked up"))
				args := []string{command, "--core-version", "latest"}
				if command == "check" {
					args = append(args, "--static-only")
				}
				_, err := testutil.ExecuteCommand(NewRootCmd(), args...)
				assertExit(t, err, exitConfig)
				testutil.AssertContains(t, err.Error(), "--core-version needs a github:// core rule source")
			})
		}
	}
}

func TestLintCoreVersionSelectsThatReleaseSchemas(t *testing.T) {
	dir := setupCoreVersionProject(t, olderCore)
	sub := filepath.Join(dir, "rules", "web")
	writeRealmManifest(t, sub, "dev.app.web")
	writeInheritEntity(t, sub, "WEB", "", inheritRule{id: "WEB-001", state: "P"})
	manifest := strings.Replace(readBytes(t, "rules/realm.json"), `"dependencies"`, `"sub_realms": ["web"], "dependencies"`, 1)
	writeRefsFile(t, dir, "rules/realm.json", manifest)
	// lint wants each Entity's Rule Set Hash (RL049).
	for _, e := range [][2]string{{"APP", "rules"}, {"WEB", "rules/web"}} {
		if out, err := testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", e[0], "--dir", e[1]); err != nil {
			t.Fatalf("rehash %s: %v\n%s", e[0], err, out)
		}
	}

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

	for _, target := range []string{"rules", "rules/APP.json"} {
		versions = nil
		out, err := testutil.ExecuteCommand(NewRootCmd(), "lint", target, "--core-version", newerCore)
		assertExit(t, err, exitOK)
		testutil.AssertContains(t, out, "Core rules: "+newerCore+" (--core-version; realm.json pins core @"+olderCore+")")
		if len(versions) == 0 {
			t.Fatalf("%s: no schema fetcher built", target)
		}
		for _, v := range versions {
			if v != strings.TrimPrefix(newerCore, "v") {
				t.Errorf("%s: schemas of core %q, want %s for every realm: %v", target, v, newerCore, versions)
			}
		}
	}
	if readBytes(t, "rules/realm.json") != manifest {
		t.Error("lint --core-version changed realm.json")
	}

	// Without a pin, the line names only the release used; JSON goes to
	// stdout alone.
	writeRealmManifest(t, sub, "dev.app.web")
	stdout, stderr, err := executeSplit("lint", "rules/web", "--json", "--core-version", newerCore)
	assertExit(t, err, exitOK)
	if !json.Valid([]byte(stdout)) {
		t.Errorf("stdout is not JSON:\n%s", stdout)
	}
	testutil.AssertContains(t, stderr, "Core rules: "+newerCore+" (--core-version)\n")

	_, err = testutil.ExecuteCommand(NewRootCmd(), "lint", "rules", "--core", "--core-version", newerCore)
	if err == nil || !strings.Contains(err.Error(), "core-version") {
		t.Errorf("--core with --core-version: got %v, want a refusal", err)
	}
}

func TestApplyCoreVersionMovesEveryCoreSource(t *testing.T) {
	entries := []ruleresolve.SourceEntry{
		{Source: "./rules/"},
		{Source: "github://steerspec/STRSPC-RULES@" + olderCore + "/rules/core/"},
		{Source: "github://SteerSpec/strspc-rules@" + olderCore + "/rules/other"},
		{Source: "github://Other/strspc-rules@" + olderCore + "/rules/core"},
		{Source: "github://SteerSpec/strspc-rules@" + olderCore + "/rules/core"},
	}
	stubLatestCore(t, "", errors.New("not used"))
	tag, pinned, err := applyCoreVersion(t.Context(), entries, " "+strings.TrimPrefix(newerCore, "v")+" ")
	if err != nil || tag != newerCore || pinned != olderCore {
		t.Fatalf("got %q, %q, %v", tag, pinned, err)
	}
	want := []string{
		"./rules/",
		"github://steerspec/STRSPC-RULES@" + newerCore + "/rules/core",
		"github://SteerSpec/strspc-rules@" + olderCore + "/rules/other",
		"github://Other/strspc-rules@" + olderCore + "/rules/core",
		coreSourceFor(newerCore),
	}
	for i, e := range entries {
		if e.Source != want[i] {
			t.Errorf("entry %d: %q, want %q", i, e.Source, want[i])
		}
	}
	if got := withCoreDependency(nil, newerCore); got != nil {
		t.Errorf("nil manifest: %v", got)
	}
}

// executeSplit runs strspc with args and returns stdout and stderr apart.
func executeSplit(args ...string) (stdout, stderr string, err error) {
	root := NewRootCmd()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

// lint names the ref the realm's core source is written with, which may float
// whatever version the dependency declares, and the version of a local one.
func TestLintCoreVersionNamesTheRealmsCoreRef(t *testing.T) {
	for name, tt := range map[string]struct{ source, want string }{
		"latest":  {"github://SteerSpec/strspc-rules@latest/rules/core", "realm.json pins core @latest)"},
		"release": {coreSourceFor(olderCore), "realm.json pins core @" + olderCore + ")"},
		"local":   {"../core/", "realm.json pins core version 1.20.0)"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setupCoreVersionProject(t, olderCore)
			writeRefsFile(t, dir, "rules/realm.json", strings.Replace(readBytes(t, "rules/realm.json"),
				coreSourceFor(olderCore), tt.source, 1))
			out, _ := testutil.ExecuteCommand(NewRootCmd(), "lint", "rules", "--core-version", newerCore)
			testutil.AssertContains(t, out, "Core rules: "+newerCore+" (--core-version; "+tt.want)
			testutil.AssertNotContains(t, out, "the config pins")
		})
	}
}

// Under --core-version a source realm's manifest must be the validated one
// with exactly the move applied: a core dependency naming any other ref or
// version is refused, as is the unmoved one; without the flag, only the
// manifest as validated passes.
func TestCheckSourceManifestComparesAgainstTheMovedOne(t *testing.T) {
	dir := t.TempDir()
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	validated := &entity.RealmFile{Dependencies: []entity.RealmDep{
		{RealmID: coreRealmID, Version: "1.20.0", Source: coreSourceFor(olderCore)},
		{RealmID: "dev.lib", Version: "1.0.0", Source: "../lib/"},
	}}
	withDep := func(version, source string) *entity.RealmFile {
		out := *validated
		out.Dependencies = slices.Clone(validated.Dependencies)
		out.Dependencies[0].Version, out.Dependencies[0].Source = version, source
		return &out
	}
	moved := withDep("1.21.0", coreSourceFor(newerCore))
	tests := []struct {
		name    string
		coreTag string
		used    *entity.RealmFile
		ok      bool
	}{
		{"moved", newerCore, moved, true},
		{"unmoved under the flag", newerCore, validated, false},
		{"another ref", newerCore, withDep("1.21.0", coreSourceFor("v1.22.0")), false},
		{"another version", newerCore, withDep("1.22.0", coreSourceFor(newerCore)), false},
		{"no flag, as validated", "", validated, true},
		{"no flag, moved", "", moved, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newSchemaValidator(t.Context())
			v.coreTag = tt.coreTag
			v.manifests[abs] = validated
			err := v.checkSourceManifest(dir, tt.used)
			if tt.ok != (err == nil) || (err != nil && !errors.Is(err, errNotValidated)) {
				t.Errorf("got %v, want ok=%v", err, tt.ok)
			}
		})
	}
	// A dependency's manifest is compared as read, under the flag too.
	v := newSchemaValidator(t.Context())
	v.coreTag = newerCore
	v.manifests[abs] = validated
	if err := v.checkManifest(dir, validated, nil); err != nil {
		t.Errorf("dependency manifest as read: %v", err)
	}
	if err := v.checkManifest(dir, moved, nil); !errors.Is(err, errNotValidated) {
		t.Errorf("dependency manifest moved: got %v, want errNotValidated", err)
	}
}

package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// outsideTitle is the title of the realm outside the repository: an error
// must never show it.
const outsideTitle = "Outside Title Marker"

// setupSourceRepo writes, under a new directory, a repository repo/ holding a
// realm in repo/rules and a realm in repo/lib, and a realm outside it in
// outside/. It returns the new directory.
func setupSourceRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	makeRepo(t, filepath.Join(root, "repo"))
	for _, r := range []struct{ dir, id, title string }{
		{"repo/rules", "dev.app", "App"},
		{"repo/lib", "dev.lib", "Lib"},
		{"outside", "dev.outside", outsideTitle},
	} {
		writeJSONFile(t, filepath.Join(root, filepath.FromSlash(r.dir), "realm.json"), &entity.RealmFile{
			Schema: "./_schema/realm.v1.schema.json",
			Realm:  entity.RealmMeta{ID: r.id, Title: r.title, Version: "1.0.0"},
		})
	}
	return root
}

// appRealm returns the realm in repo/rules depending on source.
func appRealm(source string) *entity.RealmFile {
	return &entity.RealmFile{
		Realm:        entity.RealmMeta{ID: "dev.app", Title: "App", Version: "1.0.0"},
		Dependencies: []entity.RealmDep{{RealmID: "dev.dep", Version: "1.0.0", Source: source}},
	}
}

// symlinkOrSkip links link to target, or skips the test where the system
// can't make a link.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
}

// TestDependencySourceInRepository refuses a local dependency source that
// resolves outside the repository, through .. or a link inside it or as an
// absolute path, and accepts one inside it. The error names the source and
// never the content of what it names.
func TestDependencySourceInRepository(t *testing.T) {
	root := setupSourceRepo(t)
	rules := filepath.Join(root, "repo", "rules")
	outside := filepath.Join(root, "outside")
	outsideAbs := filepath.ToSlash(outside)

	tests := []struct {
		name, source string
		refused      bool
	}{
		{"sibling inside", "../lib/", false},
		{"sub-directory", "./sub/", false},
		{"missing inside", "../none/", false},
		{"up and out", "../../outside/", true},
		{"far up and out", "../../../../../../../../../../../../outside/", true},
		{"missing outside", "../../none/", true},
		{"through a link inside", "../link/", true},
		{"absolute outside", outsideAbs, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.source == "../link/" {
				symlinkOrSkip(t, outside, filepath.Join(root, "repo", "link"))
			}
			for name, err := range map[string]error{
				"walk":  checkDependencySources(rules, appRealm(tt.source), &dirSet{}),
				"fetch": fetchOnly(rules, tt.source),
			} {
				if name == "fetch" && isRootedPath(tt.source) {
					continue // refused as a rooted path, as before
				}
				if !tt.refused {
					if err != nil {
						t.Errorf("%s: %v", name, err)
					}
					continue
				}
				if refuseProjectLinks && errors.Is(err, errProjectLink) {
					continue // Windows refuses the link itself first
				}
				if !errors.Is(err, errSourceOutsideRepo) {
					t.Fatalf("%s: error = %v, want the source refused", name, err)
				}
				if !strings.Contains(err.Error(), `source "`+tt.source+`"`) || strings.Contains(err.Error(), outsideTitle) {
					t.Errorf("%s: error = %v, want the source named and nothing it holds", name, err)
				}
			}
		})
	}
}

// fetchOnly runs fetchRealmDependency for a local source of the realm in dir.
func fetchOnly(dir, source string) error {
	_, err := fetchRealmDependency(context.Background(), dir, entity.RealmDep{RealmID: "dev.dep", Version: "1.0.0", Source: source})
	return err
}

// TestDependencySourceOfDependency holds a dependency's own local sources to
// the repository of the realm walked.
func TestDependencySourceOfDependency(t *testing.T) {
	root := setupSourceRepo(t)
	writeJSONFile(t, filepath.Join(root, "repo", "lib", "realm.json"), &entity.RealmFile{
		Schema:       "./_schema/realm.v1.schema.json",
		Realm:        entity.RealmMeta{ID: "dev.lib", Title: "Lib", Version: "1.0.0"},
		Dependencies: []entity.RealmDep{{RealmID: "dev.outside", Version: "1.0.0", Source: "../../outside/"}},
	})
	err := checkDependencySources(filepath.Join(root, "repo", "rules"), appRealm("../lib/"), &dirSet{})
	if !errors.Is(err, errSourceOutsideRepo) || !strings.Contains(err.Error(), "dependency dev.outside of dev.lib") {
		t.Fatalf("error = %v, want the source of dev.lib refused", err)
	}
}

// TestDependencySourceNestedRepository holds the sources of a realm in a
// repository nested in another, a submodule's, to the nested repository: one
// resolving into the outer repository is refused, one inside it is not.
func TestDependencySourceNestedRepository(t *testing.T) {
	root := setupSourceRepo(t)
	repo := filepath.Join(root, "repo")
	sub := filepath.Join(repo, "vendor", "sub")
	// A submodule: its .git is a file naming its directory in the outer one.
	if err := os.MkdirAll(filepath.Join(repo, ".git", "modules", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".git"), []byte("gitdir: ../../.git/modules/sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSub := func(source string) {
		t.Helper()
		writeJSONFile(t, filepath.Join(sub, "realm.json"), &entity.RealmFile{
			Schema:       "./_schema/realm.v1.schema.json",
			Realm:        entity.RealmMeta{ID: "dev.sub", Title: "Sub", Version: "1.0.0"},
			Dependencies: []entity.RealmDep{{RealmID: "dev.lib", Version: "1.0.0", Source: source}},
		})
	}
	rules := filepath.Join(repo, "rules")

	writeSub("../../lib/") // the outer repository's lib
	err := checkDependencySources(rules, appRealm("../vendor/sub/"), &dirSet{})
	if !errors.Is(err, errSourceOutsideRepo) || !strings.Contains(err.Error(), "dependency dev.lib of dev.sub") {
		t.Fatalf("error = %v, want the source of dev.sub refused", err)
	}
	// The same source, declared by the outer repository's realm, is inside.
	if err := checkDependencySources(filepath.Join(repo, "vendor"), appRealm("../lib/"), &dirSet{}); err != nil {
		t.Errorf("outer realm: %v", err)
	}

	writeSub("./inner/")
	if err := checkDependencySources(rules, appRealm("../vendor/sub/"), &dirSet{}); err != nil {
		t.Errorf("source inside the nested repository: %v", err)
	}
}

// TestDependencySourceRealmLinkedElsewhere refuses a sub-realm or a
// dependency whose directory is a link into a repository outside the root,
// before anything in it is read, so its sources are never held to that
// repository instead.
func TestDependencySourceRealmLinkedElsewhere(t *testing.T) {
	root := setupSourceRepo(t)
	repo := filepath.Join(root, "repo")
	other := filepath.Join(root, "other")
	makeRepo(t, other)
	writeJSONFile(t, filepath.Join(other, "realm.json"), &entity.RealmFile{
		Schema:       "./_schema/realm.v1.schema.json",
		Realm:        entity.RealmMeta{ID: "dev.other", Title: outsideTitle, Version: "1.0.0"},
		Dependencies: []entity.RealmDep{{RealmID: "dev.x", Version: "1.0.0", Source: "./x/"}},
	})
	symlinkOrSkip(t, other, filepath.Join(repo, "rules", "linked"))
	symlinkOrSkip(t, other, filepath.Join(repo, "deplink"))
	rules := filepath.Join(repo, "rules")

	sub := appRealm("../lib/")
	sub.SubRealms = []string{"linked"}
	var probed []string
	err := walkDependencySources(rules, sub, &dirSet{}, func(manifest, _ string) { probed = append(probed, manifest) })
	switch {
	case refuseProjectLinks && errors.Is(err, errProjectLink): // Windows refuses the link itself
	case !errors.Is(err, errRealmOutsideRepo) || !strings.Contains(err.Error(), `sub-realm of dev.app: "linked"`):
		t.Fatalf("sub-realm: error = %v, want it refused", err)
	}
	if strings.Contains(err.Error(), outsideTitle) {
		t.Errorf("the error shows what the link holds: %v", err)
	}
	for _, m := range probed {
		if strings.Contains(m, "linked") {
			t.Errorf("the linked sub-realm was looked at: %s", m)
		}
	}

	err = checkDependencySources(rules, appRealm("../deplink/"), &dirSet{})
	if !errors.Is(err, errSourceOutsideRepo) && (!refuseProjectLinks || !errors.Is(err, errProjectLink)) {
		t.Fatalf("dependency: error = %v, want it refused", err)
	}
}

// TestDependencySourceRealmThroughLink refuses, where links are refused
// (Windows, set here on every system), a realm whose directory goes through a
// link or junction below the repository, before its root is worked out: a
// junction isn't evaluated there, so the root would come from the path as
// written.
func TestDependencySourceRealmThroughLink(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	makeRepo(t, repo)
	if err := os.MkdirAll(filepath.Join(repo, "real", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkOrSkip(t, filepath.Join(repo, "real"), filepath.Join(repo, "inner"))
	rules := filepath.Join(repo, "inner", "rules")
	realRepo := mustRealPath(t, repo)

	// Where links are followed, the realm is inside its repository.
	if !refuseProjectLinks {
		assertSourceRoot(t, rules, "", repo)
		if _, err := declarerRoot(realRepo, rules); err != nil {
			t.Fatalf("links followed: %v", err)
		}
	}

	refuseLinks(t)
	if _, err := sourceRoot(rules, ""); !errors.Is(err, errProjectLink) || !strings.Contains(err.Error(), "inner") {
		t.Errorf("sourceRoot: error = %v, want the link refused", err)
	}
	if _, err := declarerRoot(realRepo, rules); !errors.Is(err, errProjectLink) {
		t.Errorf("declarerRoot: error = %v, want the link refused", err)
	}
	err := checkDependencySources(rules, appRealm("./sub/"), &dirSet{})
	if !errors.Is(err, errProjectLink) {
		t.Errorf("walk: error = %v, want the link refused", err)
	}
	// Without a link, the realm is checked as before.
	direct := filepath.Join(repo, "real", "rules")
	if err := checkDependencySources(direct, appRealm("./sub/"), &dirSet{}); err != nil {
		t.Errorf("no link: %v", err)
	}
	if _, err := declarerRoot(realRepo, filepath.Join(root, "elsewhere")); !errors.Is(err, errRealmOutsideRepo) {
		t.Errorf("outside the root: error = %v", err)
	}
}

// TestDependencySourceRealmDirIsLink refuses, where links are refused, a
// realm directory that is itself a link, or that lies in a repository whose
// top is one: the component taken for the root is checked before it is
// accepted, so no dependency is opened through it.
func TestDependencySourceRealmDirIsLink(t *testing.T) {
	root := t.TempDir()
	setHome(t, root)
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(realDir, "rules", "dep"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeRepo(t, realDir)
	linkOrSkip(t, filepath.Join(realDir, "rules"), filepath.Join(root, "rules-link"))
	linkOrSkip(t, realDir, filepath.Join(root, "repo-link"))
	refuseLinks(t)

	for name, dir := range map[string]string{
		"realm directory, no repository": filepath.Join(root, "rules-link"),
		"repository top":                 filepath.Join(root, "repo-link", "rules"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := sourceRoot(dir, ""); !errors.Is(err, errProjectLink) {
				t.Errorf("sourceRoot: error = %v, want the link refused", err)
			}
			if err := checkDependencySources(dir, appRealm("./dep/"), &dirSet{}); !errors.Is(err, errProjectLink) {
				t.Errorf("walk: error = %v, want the link refused", err)
			}
			if err := fetchOnly(dir, "./dep/"); !errors.Is(err, errProjectLink) {
				t.Errorf("fetch: error = %v, want the link refused", err)
			}
		})
	}
	// The same realm without a link is accepted.
	if err := checkDependencySources(filepath.Join(realDir, "rules"), appRealm("./dep/"), &dirSet{}); err != nil {
		t.Errorf("no link: %v", err)
	}
}

// TestDependencySourceRealmUnresolved refuses a realm whose directory can't
// be resolved, rather than holding its sources to the walk's root.
func TestDependencySourceRealmUnresolved(t *testing.T) {
	root := setupSourceRepo(t)
	rules := filepath.Join(root, "repo", "rules")
	orig := resolveDir
	t.Cleanup(func() { resolveDir = orig })
	resolveDir = func(string) (string, error) { return "", errors.New("cannot resolve") }
	err := walkDependencySourcesIn(mustRealPath(t, filepath.Join(root, "repo")), rules, appRealm("../lib/"), &dirSet{}, nil)
	if err == nil || !strings.Contains(err.Error(), "realm dev.app: resolving its directory: cannot resolve") {
		t.Fatalf("error = %v, want the realm refused", err)
	}
}

// TestDependencySourceWalkedUnheldFirst checks a directory that a walk held to
// no root entered first, a downloaded realm's, against the root of a later
// walk: the source it declares outside that root is refused.
func TestDependencySourceWalkedUnheldFirst(t *testing.T) {
	root := setupSourceRepo(t)
	writeJSONFile(t, filepath.Join(root, "repo", "lib", "realm.json"), &entity.RealmFile{
		Schema:       "./_schema/realm.v1.schema.json",
		Realm:        entity.RealmMeta{ID: "dev.lib", Title: "Lib", Version: "1.0.0"},
		Dependencies: []entity.RealmDep{{RealmID: "dev.outside", Version: "1.0.0", Source: "../../outside/"}},
	})
	rules := filepath.Join(root, "repo", "rules")
	seen := &dirSet{}
	if err := checkCachedDependencySources(rules, appRealm("../lib/"), seen); err != nil {
		t.Fatalf("walk held to no root: %v", err)
	}
	err := checkDependencySources(rules, appRealm("../lib/"), seen)
	if !errors.Is(err, errSourceOutsideRepo) || !strings.Contains(err.Error(), "dependency dev.outside of dev.lib") {
		t.Fatalf("error = %v, want the source of dev.lib refused", err)
	}
}

// makeRepo makes dir the top level of a repository: a .git holding HEAD.
func makeRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setHome makes dir the user's home directory for the test.
func setHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// mustRealPath is realPath, failing the test on an error.
func mustRealPath(t *testing.T, p string) string {
	t.Helper()
	r, err := realPath(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// assertSourceRoot checks the root sourceRoot gives the realm in dir.
func assertSourceRoot(t *testing.T, dir, project, want string) {
	t.Helper()
	got, err := sourceRoot(dir, project)
	if err != nil {
		t.Fatal(err)
	}
	if want = mustRealPath(t, want); got != want {
		t.Errorf("sourceRoot(%s, %q) = %s, want %s", dir, project, got, want)
	}
}

// TestSourceRootRepository takes a .git for a repository only when it is
// one: a directory holding HEAD, or a file whose gitdir: exists.
func TestSourceRootRepository(t *testing.T) {
	root := t.TempDir()
	setHome(t, root) // the repository of the test run, above, is not looked at
	a := filepath.Join(root, "a")
	c := filepath.Join(a, "b", "c")
	rules := filepath.Join(c, "rules")
	if err := os.MkdirAll(filepath.Join(a, ".git"), 0o755); err != nil { // empty
		t.Fatal(err)
	}
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(a, "b", ".git"): "not a gitfile\n",
		filepath.Join(c, ".git"):      "gitdir: ../missing\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assertSourceRoot(t, rules, "", rules)

	makeRepo(t, a)
	assertSourceRoot(t, rules, "", a)

	if err := os.WriteFile(filepath.Join(c, ".git"), []byte("gitdir: ../../.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	assertSourceRoot(t, rules, "", c)
}

// TestSourceRootStopsBelowHome ignores a repository at the home directory or
// above it.
func TestSourceRootStopsBelowHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	rules := filepath.Join(home, "proj", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	makeRepo(t, root)
	makeRepo(t, home)
	setHome(t, home)
	assertSourceRoot(t, rules, "", rules)

	makeRepo(t, filepath.Join(home, "proj"))
	assertSourceRoot(t, rules, "", filepath.Join(home, "proj"))
}

// TestSourceRootNoRepository takes, outside a repository, the project
// directory the user named when it holds the realm, and the realm's own
// directory otherwise: never the working directory.
func TestSourceRootNoRepository(t *testing.T) {
	root := t.TempDir()
	setHome(t, root)
	project := filepath.Join(root, "project")
	rules := filepath.Join(project, "rules")
	for _, d := range []string{rules, filepath.Join(project, "lib")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	assertSourceRoot(t, rules, "", rules)
	assertSourceRoot(t, rules, project, project)
	assertSourceRoot(t, rules, filepath.Join(root, "unrelated"), rules)

	if err := checkDependencySources(rules, appRealm("../lib/"), &dirSet{}); !errors.Is(err, errSourceOutsideRepo) {
		t.Errorf("sibling, no repository: error = %v, want the realm's own directory as the limit", err)
	}
	if err := checkDependencySources(rules, appRealm("./sub/"), &dirSet{}); err != nil {
		t.Errorf("below the realm, no repository: %v", err)
	}
}

// TestRealmValidateRefusesSourceOutsideRepository runs realm validate on a
// realm whose dependency is outside its repository, then inside it.
func TestRealmValidateRefusesSourceOutsideRepository(t *testing.T) {
	root := setupSourceRepo(t)
	rules := filepath.Join(root, "repo", "rules")
	setupValidRealm(t, rules)
	setDeps := func(source string) {
		t.Helper()
		if err := loadModifyWriteRealm(context.Background(), filepath.Join(rules, "realm.json"), func(rf *entity.RealmFile) error {
			rf.Dependencies = []entity.RealmDep{{RealmID: "dev.lib", Version: "1.0.0", Source: source}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	setDeps("../../outside/")
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", rules)
	if err == nil || !strings.Contains(err.Error(), `source "../../outside/" resolves outside the repository`) {
		t.Fatalf("error = %v, want the source refused\n%s", err, out)
	}
	if strings.Contains(out+err.Error(), outsideTitle) {
		t.Errorf("the output shows what the source holds:\n%s", out)
	}

	setDeps("../lib/")
	out, err = testutil.ExecuteCommand(NewRootCmd(), "realm", "validate", rules)
	if err != nil && strings.Contains(err.Error(), "outside the repository") || strings.Contains(out, "outside the repository") {
		t.Errorf("a source inside the repository is refused: %v\n%s", err, out)
	}
}

// TestCheckRefusesSourceOutsideRepository runs check on a project whose
// source realm depends on a realm outside the repository.
func TestCheckRefusesSourceOutsideRepository(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/")
	makeRepo(t, dir)
	// In the repository: the sibling lib/ is resolved.
	if out, err := runCheckCmd(t, dir, "--static-only"); err != nil {
		t.Fatalf("a source inside the repository: %v\n%s", err, out)
	}

	outside := filepath.Join(filepath.Dir(dir), "outside")
	writeRealmManifest(t, outside, "dev.lib")
	writeRealmManifest(t, filepath.Join(dir, "rules"), "dev.app",
		`{"realm_id": "dev.lib", "version": "1.0.0", "source": "../../outside/"}`)
	out, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitConfig)
	if !strings.Contains(err.Error(), `source "../../outside/" resolves outside the repository`) {
		t.Errorf("error = %v, want the source refused\n%s", err, out)
	}
}

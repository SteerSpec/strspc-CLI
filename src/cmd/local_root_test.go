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

// setupSourceRepo writes, under a new directory, a repository repo/ (marked
// by .git) holding a realm in repo/rules and a realm in repo/lib, and a realm
// outside it in outside/. It returns the new directory.
func setupSourceRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "repo", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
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

// TestDependencySourceOutsideRepositoryProject takes the project directory
// for the repository when there is none: the working directory, or the realm's
// own directory when the working directory doesn't hold it.
func TestDependencySourceOutsideRepositoryProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	rules := filepath.Join(project, "rules")
	for _, d := range []string{rules, filepath.Join(project, "lib")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	orig := workingDir
	t.Cleanup(func() { workingDir = orig })

	workingDir = func() (string, error) { return project, nil }
	if err := checkDependencySources(rules, appRealm("../lib/"), &dirSet{}); err != nil {
		t.Errorf("sibling inside the project: %v", err)
	}
	if err := checkDependencySources(rules, appRealm("../../elsewhere/"), &dirSet{}); !errors.Is(err, errSourceOutsideRepo) {
		t.Errorf("outside the project: error = %v", err)
	}

	workingDir = func() (string, error) { return filepath.Join(root, "unrelated"), nil }
	if err := checkDependencySources(rules, appRealm("../lib/"), &dirSet{}); !errors.Is(err, errSourceOutsideRepo) {
		t.Errorf("working directory not holding the realm: error = %v, want the realm's own directory as the limit", err)
	}

	workingDir = func() (string, error) { return "", errors.New("gone") }
	if err := checkDependencySources(rules, appRealm("./sub/"), &dirSet{}); err != nil {
		t.Errorf("no working directory: %v", err)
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
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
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

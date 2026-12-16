package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// TestSubRealmDirInRepository accepts a sub-realm directory inside the
// repository holding its realm, a link to another place in it included where
// links are followed, and refuses one that resolves outside it. The error
// names the sub-realm and shows nothing it holds.
func TestSubRealmDirInRepository(t *testing.T) {
	root := setupSourceRepo(t)
	repo := filepath.Join(root, "repo")
	rules := filepath.Join(repo, "rules")
	if err := os.MkdirAll(filepath.Join(rules, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := subRealmDir(rules, "inside"); err != nil || got != filepath.Join(rules, "inside") {
		t.Errorf("inside: %q, %v", got, err)
	}
	if _, err := subRealmDir(rules, "missing"); err != nil {
		t.Errorf("missing, inside: %v", err)
	}

	linkOrSkip(t, filepath.Join(repo, "lib"), filepath.Join(rules, "in-link"))
	linkOrSkip(t, filepath.Join(root, "outside"), filepath.Join(rules, "out-link"))
	if !refuseProjectLinks {
		if _, err := subRealmDir(rules, "in-link"); err != nil {
			t.Errorf("link inside the repository: %v", err)
		}
	}
	_, err := subRealmDir(rules, "out-link")
	switch {
	case refuseProjectLinks && errors.Is(err, errProjectLink): // Windows refuses the link itself
	case !errors.Is(err, errSubRealmOutsideRepo) || !strings.Contains(err.Error(), `sub-realm "out-link"`):
		t.Fatalf("link out: error = %v, want the sub-realm refused", err)
	}
	if strings.Contains(err.Error(), outsideTitle) {
		t.Errorf("the error shows what the link holds: %v", err)
	}

	// subRealmsOf leaves out the refused one: it is never read.
	rf := &entity.RealmFile{Realm: entity.RealmMeta{ID: "dev.app"}, SubRealms: []string{"out-link"}}
	if subs := subRealmsOf(rules, rf); len(subs) != 0 {
		t.Errorf("subRealmsOf = %+v, want none", subs)
	}

	// Where links are refused, both links are.
	refuseLinks(t)
	for _, name := range []string{"in-link", "out-link"} {
		if _, err := subRealmDir(rules, name); !errors.Is(err, errProjectLink) {
			t.Errorf("%s, links refused: error = %v", name, err)
		}
	}
}

// TestLocalRuleSourceDirInRepository accepts a local rule source inside the
// repository holding the project and refuses one outside it, through .., a
// link or an absolute path.
func TestLocalRuleSourceDirInRepository(t *testing.T) {
	root := setupSourceRepo(t)
	repo := filepath.Join(root, "repo")
	for _, source := range []string{"./rules/", "rules", "./missing/"} {
		if _, err := localRuleSourceDir(repo, source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	linkOrSkip(t, filepath.Join(root, "outside"), filepath.Join(repo, "out-link"))
	for _, source := range []string{"../outside/", "./out-link/", filepath.ToSlash(filepath.Join(root, "outside"))} {
		_, err := localRuleSourceDir(repo, source)
		if refuseProjectLinks && errors.Is(err, errProjectLink) {
			continue // Windows refuses the link itself
		}
		if !errors.Is(err, errRuleSourceOutsideRepo) || !strings.Contains(err.Error(), `source "`+source+`"`) {
			t.Errorf("%s: error = %v, want the source refused", source, err)
		}
	}
	// Outside a repository the project directory is the limit.
	project := filepath.Join(root, "outside")
	setHome(t, root)
	if _, err := localRuleSourceDir(project, "./rules/"); err != nil {
		t.Errorf("inside the project, no repository: %v", err)
	}
	if _, err := localRuleSourceDir(project, "../repo/"); !errors.Is(err, errRuleSourceOutsideRepo) {
		t.Errorf("outside the project, no repository: error = %v", err)
	}
}

// TestCheckRefusesRuleSourceOutsideRepository runs check, status and doctor
// on a project whose config names a rule source outside its repository.
func TestCheckRefusesRuleSourceOutsideRepository(t *testing.T) {
	dir, _ := setupInheritProject(t, "null", "./rules/")
	if out, err := runCheckCmd(t, dir, "--static-only"); err != nil {
		t.Fatalf("a rule source inside the repository: %v\n%s", err, out)
	}

	outside := filepath.Join(filepath.Dir(dir), "elsewhere")
	writeRealmManifest(t, outside, "dev.elsewhere")
	writeRawCheckConfig(t, dir, "rules:\n  - source: ../elsewhere/\n    scope: local\nevaluator:\n  provider: null\n")
	_, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), `source "../elsewhere/" resolves outside the repository: local rule sources must be inside it`)

	s, gotDir := sourceStatus(dir, nil, "../elsewhere/")
	if s.State != sourceInvalid || gotDir != "" || !strings.Contains(s.Error, "local rule sources must be inside it") {
		t.Errorf("status = %+v, %q, want it invalid", s, gotDir)
	}
}

// TestStandardsDeclarationsSkipsRefusedSubRealm reads neither the manifest
// nor the entity files of a sub-realm that links outside the repository: the
// walk of its parent leaves it out and it is not walked itself. An accepted
// sub-realm is read.
func TestStandardsDeclarationsSkipsRefusedSubRealm(t *testing.T) {
	root := setupSourceRepo(t)
	rules := filepath.Join(root, "repo", "rules")
	std := []entity.StandardRef{{ID: "owasp.asvs", Relation: "implements"}}
	writeJSONFile(t, filepath.Join(rules, "realm.json"), &entity.RealmFile{
		Realm:     entity.RealmMeta{ID: "dev.app", Title: "App", Version: "1.0.0"},
		SubRealms: []string{"inside", "out-link"},
	})
	for _, d := range []string{filepath.Join(rules, "inside"), filepath.Join(root, "outside")} {
		writeJSONFile(t, filepath.Join(d, "realm.json"), &entity.RealmFile{
			Realm: entity.RealmMeta{ID: "dev.app.x", Title: "X", Version: "1.0.0", Standards: std},
		})
		writeJSONFile(t, filepath.Join(d, "STD.json"), &entity.File{
			Entity:  entity.Entity{ID: "STD", Title: "S", Standards: std},
			RuleSet: entity.RuleSet{Version: "0.1.0", Timestamp: "2026-01-01T00:00:00Z"},
		})
	}
	linkOrSkip(t, filepath.Join(root, "outside"), filepath.Join(rules, "out-link"))

	got := standardsDeclarations(rules)
	for _, p := range got {
		if strings.Contains(p, "out-link") || strings.Contains(p, "outside") {
			t.Errorf("read through the refused sub-realm: %s", p)
		}
	}
	for _, p := range []string{filepath.Join(rules, "inside", "realm.json"), filepath.Join(rules, "inside", "STD.json")} {
		if !slices.Contains(got, p) {
			t.Errorf("%s not listed: %v", p, got)
		}
	}
}

// TestRealPathFollowsEveryLink judges a link by its target whether that
// target exists or not, and through a chain of links: a link whose target
// is missing is followed to where it would lead, so it is refused when that
// is outside the repository and accepted when it is inside. A directory that
// is simply missing is still accepted.
func TestRealPathFollowsEveryLink(t *testing.T) {
	if refuseProjectLinks {
		t.Skip("links are refused here before they are followed")
	}
	root := setupSourceRepo(t)
	repo := filepath.Join(root, "repo")
	rules := filepath.Join(repo, "rules")
	link := func(target, at string) {
		t.Helper()
		linkOrSkip(t, target, at)
	}
	link(filepath.Join(root, "outside", "future"), filepath.Join(rules, "dangling-out"))
	link(filepath.Join(repo, "future"), filepath.Join(rules, "dangling-in"))
	link("../../outside/future", filepath.Join(rules, "dangling-out-rel"))
	link(filepath.Join(repo, "hop"), filepath.Join(rules, "chain-out"))
	link(filepath.Join(root, "outside"), filepath.Join(repo, "hop"))
	link(filepath.Join(repo, "hop2"), filepath.Join(rules, "chain-in"))
	link("lib", filepath.Join(repo, "hop2"))
	link("loop-b", filepath.Join(repo, "loop-a"))
	link("loop-a", filepath.Join(repo, "loop-b"))

	for name, refused := range map[string]bool{
		"dangling-out": true, "dangling-out-rel": true, "chain-out": true,
		"dangling-in": false, "chain-in": false, "missing": false,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := subRealmDir(rules, name)
			if refused != errors.Is(err, errSubRealmOutsideRepo) || (!refused && err != nil) {
				t.Errorf("sub-realm: error = %v, want refused %v", err, refused)
			}
			if err != nil && strings.Contains(err.Error(), "future") {
				t.Errorf("the error shows the target: %v", err)
			}
			_, err = localRuleSourceDir(repo, "./rules/"+name+"/")
			if refused != errors.Is(err, errRuleSourceOutsideRepo) || (!refused && err != nil) {
				t.Errorf("rule source: error = %v, want refused %v", err, refused)
			}
			err = checkDependencySources(filepath.Join(repo, "lib"), appRealm("../rules/"+name+"/"), &dirSet{})
			if refused != errors.Is(err, errSourceOutsideRepo) || (!refused && err != nil) {
				t.Errorf("dependency source: error = %v, want refused %v", err, refused)
			}
		})
	}
	if _, err := realPath(filepath.Join(repo, "loop-a", "x")); !errors.Is(err, errLinkHops) {
		t.Errorf("a loop of links: error = %v", err)
	}
}

// TestRealPathDanglingLink checks realPath itself, on every system where
// links can be made: a link whose target is missing resolves to that target.
func TestRealPathDanglingLink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "elsewhere", "future")
	linkOrSkip(t, target, filepath.Join(root, "link"))
	got, err := realPath(filepath.Join(root, "link", "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(mustRealPath(t, root), "elsewhere", "future", "sub"); got != want {
		t.Errorf("realPath = %s, want %s", got, want)
	}
}

// TestRealPathTargetDotDot walks a link target as written: in <repo>/lnk/../x
// the .. is taken after lnk, a link elsewhere, was followed, so the target is
// outside the repository, absolute or relative. The same shape through a
// plain directory stays inside.
func TestRealPathTargetDotDot(t *testing.T) {
	root := setupSourceRepo(t)
	repo := filepath.Join(root, "repo")
	rules := filepath.Join(repo, "rules")
	for _, d := range []string{filepath.Join(root, "outside", "deep"), filepath.Join(repo, "plain")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkOrSkip(t, filepath.Join(root, "outside", "deep"), filepath.Join(repo, "lnk"))
	sep := string(filepath.Separator)
	for name, target := range map[string]string{
		"abs-link":  repo + sep + "lnk" + sep + ".." + sep + "x",
		"rel-link":  ".." + sep + "lnk" + sep + ".." + sep + "x",
		"abs-plain": repo + sep + "plain" + sep + ".." + sep + "x",
		"rel-plain": ".." + sep + "plain" + sep + ".." + sep + "x",
	} {
		linkOrSkip(t, target, filepath.Join(rules, name))
	}
	realRepo := mustRealPath(t, repo)
	for name, inside := range map[string]bool{"abs-link": false, "rel-link": false, "abs-plain": true, "rel-plain": true} {
		t.Run(name, func(t *testing.T) {
			stored, err := os.Readlink(filepath.Join(rules, name))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("target stored for %s: %q", name, stored)
			if runtime.GOOS == "windows" {
				t.Errorf("probe, removed in the next commit: target stored for %s: %q", name, stored)
			}
			if runtime.GOOS == "windows" && !strings.Contains(stored, "..") {
				// Windows stores an absolute target already normalized,
				// its .. collapsed as the path was written, and that is
				// the path it opens: inside, as written.
				inside = true
			}
			got, err := realPath(filepath.Join(rules, name))
			if err != nil {
				t.Fatal(err)
			}
			if pathWithin(realRepo, got) != inside {
				t.Errorf("realPath = %s, want inside the repository %v", got, inside)
			}
			if refuseProjectLinks {
				return // the links themselves are refused first here
			}
			_, err = subRealmDir(rules, name)
			if inside != (err == nil) || (!inside && !errors.Is(err, errSubRealmOutsideRepo)) {
				t.Errorf("sub-realm: error = %v, want inside %v", err, inside)
			}
		})
	}
}

package cmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// commitBlob adds content as the blob at path, with mode, to the index of the
// repository in dir, without touching the working tree.
func commitBlob(t *testing.T, dir, mode, path, content string) {
	t.Helper()
	// The bytes as given: no line-ending or other filter, whatever the
	// repository's or the platform's configuration.
	cmd := exec.Command("git", "hash-object", "-w", "--no-filters", "--stdin")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(content)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git hash-object failed: %v\n%s", err, stderr.Bytes())
	}
	sha := strings.TrimSpace(string(out))
	gitRun(t, dir, "update-index", "--add", "--cacheinfo", mode+","+sha+","+path)
}

// The base tree diff writes for the tree checks holds no link: a base with a
// link Link and a file link/planted.txt writes nothing outside it, also on a
// case-insensitive file system.
func TestDiffBaseTreeStaysInItsDirectory(t *testing.T) {
	outside := t.TempDir()
	dir := newPublishedRepo(t, "rules/ENT.json")
	commitBlob(t, dir, "120000", "rules/Link", outside)
	commitBlob(t, dir, "100644", "rules/link/planted.txt", "planted")
	gitRun(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "plant")
	gitRun(t, dir, "reset", "-q", "--hard")

	if _, err := runDiff(t, filepath.Join(dir, "rules")); err != nil {
		t.Logf("diff: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "planted.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the base tree wrote outside its directory (stat: %v)", err)
	}
}

// A JSON file named in another case, which the resolver's walk refuses
// rather than skips, fails diff too.
func TestDiffRefusesJSONNameInAnotherCase(t *testing.T) {
	for _, name := range []string{"X.JSON", "realm.JSON"} {
		t.Run(name, func(t *testing.T) {
			dir := newPublishedRepo(t, "rules/ENT.json")
			writeFile(t, dir, "rules/"+name, string(entityV1("X")))
			_, err := runDiff(t, filepath.Join(dir, "rules"))
			if err == nil {
				t.Fatal("diff passed")
			}
			testutil.AssertContains(t, err.Error(), "must end in .json")
		})
	}
}

// diff refuses a link or special file named *.json, in any case, in the
// head tree, and leaves any other link alone: never followed, so nothing
// behind it is compared.
func TestDiffRefusesLinksInTree(t *testing.T) {
	for name, link := range map[string]string{"entity file": "X.json", "another case": "X.JSON"} {
		t.Run(name, func(t *testing.T) {
			dir := newPublishedRepo(t, "rules/ENT.json", "elsewhere/X.json")
			linkOrSkip(t, filepath.Join(dir, "elsewhere", "X.json"), filepath.Join(dir, "rules", link))
			if _, err := runDiff(t, filepath.Join(dir, "rules")); !errors.Is(err, errDiffLink) {
				t.Errorf("err = %v, want errDiffLink", err)
			}
		})
	}
	t.Run("directory", func(t *testing.T) {
		// elsewhere/X.json rewrites ENT-001; behind the link it isn't read.
		dir := newPublishedRepo(t, "rules/ENT.json")
		writeFile(t, dir, "elsewhere/X.json", string(entityV2InvalidEdit("ENT")))
		linkOrSkip(t, filepath.Join(dir, "elsewhere"), filepath.Join(dir, "rules", "sub"))
		_, err := runDiff(t, filepath.Join(dir, "rules"))
		assertExit(t, err, exitOK)
	})
	t.Run("other file", func(t *testing.T) {
		dir := newPublishedRepo(t, "rules/ENT.json", "README.md")
		linkOrSkip(t, "/etc/hosts", filepath.Join(dir, "rules", "README.md"))
		_, err := runDiff(t, filepath.Join(dir, "rules"))
		assertExit(t, err, exitOK)
	})
	t.Run("file mode", func(t *testing.T) {
		dir := newPublishedRepo(t, "rules/ENT.json", "elsewhere/ENT.json")
		if err := os.RemoveAll(filepath.Join(dir, "rules")); err != nil {
			t.Fatal(err)
		}
		linkOrSkip(t, "elsewhere", filepath.Join(dir, "rules"))
		_, err := runDiff(t, filepath.Join(dir, "rules", "ENT.json"))
		if !errors.Is(err, errDiffLink) {
			t.Errorf("err = %v, want errDiffLink", err)
		}
	})
}

// A link named *.json at the base is refused whatever the change does with
// it: keeping, deleting, replacing or renaming it can't be compared with what
// it held. A link of another name at the base is never read.
func TestDiffRefusesBaseJSONLinks(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, dir string){
		"kept":    func(*testing.T, string) {},
		"deleted": func(t *testing.T, dir string) { gitRun(t, dir, "rm", "-q", "--cached", "rules/L.json") },
		"replaced": func(t *testing.T, dir string) {
			gitRun(t, dir, "rm", "-q", "--cached", "rules/L.json")
			writeFile(t, dir, "rules/L.json", string(entityV1("LNK")))
		},
		"renamed": func(t *testing.T, dir string) {
			gitRun(t, dir, "rm", "-q", "--cached", "rules/L.json")
			writeFile(t, dir, "rules/NEW.json", string(entityV1("LNK")))
		},
		"in another case": func(t *testing.T, dir string) {},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newPublishedRepo(t, "rules/ENT.json", "rules/data/lnk.txt")
			linkName := "rules/L.json"
			if name == "in another case" {
				linkName = "rules/L.JSON"
			}
			commitBlob(t, dir, "120000", linkName, "data/lnk.txt")
			gitRun(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "link")
			change(t, dir)
			paths := []string{filepath.Join(dir, "rules")}
			if name == "replaced" {
				paths = append(paths, filepath.Join(dir, "rules", "L.json"))
			}
			for _, p := range paths {
				if _, err := runDiff(t, p); !errors.Is(err, errDiffLink) {
					t.Errorf("diff %s: err = %v, want errDiffLink", p, err)
				}
			}
		})
	}
	t.Run("other name", func(t *testing.T) {
		dir := newPublishedRepo(t, "rules/ENT.json")
		commitBlob(t, dir, "120000", "rules/README.md", "/etc/hosts")
		gitRun(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "link")
		_, err := runDiff(t, filepath.Join(dir, "rules"))
		assertExit(t, err, exitOK)
	})
}

// diff runs the tree checks of rulediff.CompareRealms: repointing a
// dependency to another directory is RD031.
func TestDiffRunsRealmChecks(t *testing.T) {
	dir := newPublishedRepo(t, "rules/ENT.json")
	writeRealmManifest(t, filepath.Join(dir, "rules"), "dev.app",
		`{"realm_id": "dev.lib", "version": "1.0.0", "source": "../lib/"}`)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "manifest")
	writeRealmManifest(t, filepath.Join(dir, "rules"), "dev.app",
		`{"realm_id": "dev.lib", "version": "1.0.0", "source": "../weak/"}`)

	out, err := runDiff(t, filepath.Join(dir, "rules"))
	assertExit(t, err, exitViolations)
	testutil.AssertContains(t, out, "RD031")
}

// Deleting a .json file that held no entity, such as a stray manifest, isn't
// the deletion of rules (rulediff.DeletionAllowed).
func TestDiffAllowsDeletingFileWithoutEntity(t *testing.T) {
	dir := newPublishedRepo(t, "rules/ENT.json")
	writeFile(t, dir, "rules/stray.json", `{"realm": {"id": "dev.stray", "title": "t", "version": "1.0.0"}}`)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "stray")
	if err := os.Remove(filepath.Join(dir, "rules", "stray.json")); err != nil {
		t.Fatal(err)
	}
	out, err := runDiff(t, filepath.Join(dir, "rules"))
	assertExit(t, err, exitOK)
	testutil.AssertNotContains(t, out, "RD005")
}

// A compared path that is a link to another repository's root is refused:
// git would answer for that repository, and its base would be compared.
func TestDiffRefusesLinkToAnotherRepository(t *testing.T) {
	dir := newPublishedRepo(t, "rules/ENT.json")
	weak := filepath.Join(dir, "weak")
	gitRun(t, dir, "init", "-q", weak)
	writeFile(t, weak, "ENT.json", string(entityV2InvalidEdit("ENT")))
	gitRun(t, weak, "add", "-A")
	gitRun(t, weak, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "weak")
	if err := os.RemoveAll(filepath.Join(dir, "rules")); err != nil {
		t.Fatal(err)
	}
	linkOrSkip(t, weak, filepath.Join(dir, "rules"))
	for _, p := range []string{filepath.Join(dir, "rules") + string(filepath.Separator), filepath.Join(dir, "rules", "ENT.json")} {
		if _, err := runDiff(t, p); !errors.Is(err, errDiffLink) {
			t.Errorf("diff %s: err = %v, want errDiffLink", p, err)
		}
	}
}

// A new Realm Note by someone not in the Realm's contributors is RD023, also
// when diff runs above the Realm.
func TestDiffChecksRealmNoteContributors(t *testing.T) {
	manifest := func(notes string) string {
		return `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.app", "title": "t", "version": "1.0.0",` +
			` "contributors": [{"id": "github:alice"}]}, "notes": [` + notes + `]}`
	}
	dir := newPublishedRepo(t, "rules/ENT.json")
	writeFile(t, dir, "rules/realm.json", manifest(""))
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "manifest")
	writeFile(t, dir, "rules/realm.json", manifest(`{"id": "REALM/001", "type": "rationale", "content": "Because.",`+
		` "added_by": "github:mallory", "added_at": "2026-01-01", "revision": 0}`))
	for _, p := range []string{filepath.Join(dir, "rules"), dir} {
		out, err := runDiff(t, p)
		assertExit(t, err, exitViolations)
		testutil.AssertContains(t, out, "RD023")
	}
}

// An entity file rewritten as a manifest, which the resolver would no longer
// read as rules, fails diff.
func TestDiffRefusesEntityFileRewrittenAsManifest(t *testing.T) {
	dir := newPublishedRepo(t, "rules/ENT.json")
	writeFile(t, dir, "rules/ENT.json", `{"realm": {"id": "dev.stray", "title": "t", "version": "1.0.0"}}`)
	_, err := runDiff(t, filepath.Join(dir, "rules"))
	assertExit(t, err, exitViolations)
}

// A compared path with ./ or a trailing separator at the repository root
// doesn't take the repository's own .git for a submodule.
func TestDiffRepositoryRootSpelledLoosely(t *testing.T) {
	dir := newPublishedRepo(t, "ENT.json")
	t.Chdir(dir)
	for _, p := range []string{".", "./", dir + string(filepath.Separator)} {
		if _, err := runDiff(t, p); err != nil {
			t.Errorf("diff %q: %v", p, err)
		}
	}
}

// A repository whose root holds no .git entry (GIT_DIR) is still one: a link
// in it is refused.
func TestDiffRefusesLinkInRepositoryWithoutGitEntry(t *testing.T) {
	dir := newPublishedRepo(t, "rules/ENT.json", "elsewhere/ENT.json")
	gitDir := filepath.Join(t.TempDir(), "git")
	if err := os.Rename(filepath.Join(dir, ".git"), gitDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_WORK_TREE", dir)
	if err := os.RemoveAll(filepath.Join(dir, "rules")); err != nil {
		t.Fatal(err)
	}
	linkOrSkip(t, "elsewhere", filepath.Join(dir, "rules"))
	if _, err := runDiff(t, filepath.Join(dir, "rules")+string(filepath.Separator)); !errors.Is(err, errDiffLink) {
		t.Errorf("err = %v, want errDiffLink", err)
	}
}

package cmd

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

var (
	aliceOnly = []entity.Contributor{{ID: "github:alice"}}
	carolOnly = []entity.Contributor{{ID: "github:carol"}}
)

// Two Realms share a Realm ID. A file edited in place, by an author its own
// Realm lists, is no move, whatever the other Realm lists (or doesn't).
func TestDiffInPlaceEditWithSharedRealmID(t *testing.T) {
	for name, other := range map[string][]entity.Contributor{"other lists carol": carolOnly, "other lists no one": nil} {
		repo := gitRepoWith(t, map[string][]byte{
			"a/realm.json": manifestJSON(t, "dev.x", aliceOnly),
			"a/ENT.json":   diffEntity("ENT", "0.1.0", "github:alice"),
			"b/realm.json": manifestJSON(t, "dev.x", other),
			"b/OTH.json":   diffEntity("OTH", "0.1.0", "github:carol"),
		}, map[string][]byte{
			"a/ENT.json": diffEntity("ENT", "0.2.0", "github:alice", "github:alice"),
		})
		for _, target := range []string{repo, filepath.Join(repo, "a"), filepath.Join(repo, "a", "ENT.json")} {
			if out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); err != nil {
				t.Errorf("%s: diff %s: %v\n%s", name, target, err, out)
			}
		}
	}
}

// An unchanged file passes, before any Realm is looked at.
func TestDiffUnchangedFileWithSharedRealmID(t *testing.T) {
	repo := gitRepoWith(t, map[string][]byte{
		"a/realm.json": manifestJSON(t, "dev.x", aliceOnly),
		"a/ENT.json":   diffEntity("ENT", "0.1.0", "github:alice"),
		"b/realm.json": manifestJSON(t, "dev.x", nil),
		"b/OTH.json":   diffEntity("OTH", "0.1.0", "github:carol"),
	}, nil)
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", filepath.Join(repo, "a", "ENT.json")); err != nil {
		t.Errorf("unchanged file: %v\n%s", err, out)
	}
}

// A realm.json link the base holds outside the Realms the diff compares
// doesn't refuse the diff; a rule moved from under it is refused.
func TestDiffUnrelatedManifestLink(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	writeFile(t, repo, "a/realm.json", string(manifestJSON(t, "dev.x", aliceOnly)))
	writeFile(t, repo, "a/ENT.json", string(diffEntity("ENT", "0.1.0", "github:alice")))
	writeFile(t, repo, "vendor/real.json", string(manifestJSON(t, "dev.v", nil)))
	writeFile(t, repo, "vendor/VEN.json", string(diffEntity("VEN", "0.1.0", "github:carol")))
	gitRun(t, repo, "add", "-A")
	commitBlob(t, repo, "120000", "vendor/realm.json", "real.json")
	gitRun(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "base")

	writeFile(t, repo, "a/ENT.json", string(diffEntity("ENT", "0.2.0", "github:alice", "github:alice")))
	for _, target := range []string{filepath.Join(repo, "a"), filepath.Join(repo, "a", "ENT.json")} {
		if out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); err != nil {
			t.Errorf("diff %s with an unrelated link: %v\n%s", target, err, out)
		}
	}

	// VEN moved from the linked Realm into a: its list can't be read.
	if err := os.Remove(filepath.Join(repo, "vendor", "VEN.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "a/VEN.json", string(diffEntity("VEN", "0.2.0", "github:carol", "github:carol")))
	for _, target := range []string{filepath.Join(repo, "a"), filepath.Join(repo, "a", "VEN.json")} {
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); !errors.Is(err, errDiffLink) {
			t.Errorf("diff %s, a rule moved from under the link: err = %v, want errDiffLink", target, err)
		}
	}
}

// PLB's atomic-changes principle: a change that renames the Realm's ID and
// edits its rules is refused, and told to split.
func TestDiffRealmRenameWithEditIsRefused(t *testing.T) {
	repo := gitRepoWith(t, map[string][]byte{
		"a/realm.json": manifestJSON(t, "dev.x", aliceOnly),
		"a/ENT.json":   diffEntity("ENT", "0.1.0", "github:alice"),
	}, map[string][]byte{
		"a/realm.json": manifestJSON(t, "dev.y", aliceOnly),
		"a/ENT.json":   diffEntity("ENT", "0.2.0", "github:alice", "github:alice"),
	})
	for _, target := range []string{filepath.Join(repo, "a"), filepath.Join(repo, "a", "ENT.json")} {
		_, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target)
		if !errors.Is(err, errRealmBoundaryMove) || !strings.Contains(err.Error(), "split the change") {
			t.Errorf("diff %s: err = %v, want errRealmBoundaryMove telling to split the change", target, err)
		}
	}
}

// A rule moved within Realm A, while Realm C deletes an entity of the same
// ID: A's list applies, not A's and C's together.
func TestDiffMoveWithinRealmBesideSameIDDelete(t *testing.T) {
	repo := gitRepoWith(t, map[string][]byte{
		"a/realm.json": manifestJSON(t, "dev.a", aliceOnly),
		"a/ENT.json":   diffEntity("ENT", "0.1.0", "github:alice"),
		"c/realm.json": manifestJSON(t, "dev.c", carolOnly),
		"c/ENT.json":   diffEntity("ENT", "0.1.0", "github:carol"),
	}, map[string][]byte{
		"a/ENT.json":     nil,
		"a/sub/ENT.json": diffEntity("ENT", "0.2.0", "github:alice", "github:alice"),
		"c/ENT.json":     nil,
	})
	for _, target := range []string{filepath.Join(repo, "a", "sub"), filepath.Join(repo, "a", "sub", "ENT.json")} {
		if out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); err != nil {
			t.Errorf("diff %s: %v\n%s", target, err, out)
		}
	}
}

// Kept as is: a rule moved between Realms whose lists share no one fails
// RD023, whoever adds to it.
func TestDiffMoveBetweenDisjointListsFailsRD023(t *testing.T) {
	repo := gitRepoWith(t, map[string][]byte{
		"a/realm.json": manifestJSON(t, "dev.a", aliceOnly),
		"a/ENT.json":   diffEntity("ENT", "0.1.0", "github:alice"),
		"b/realm.json": manifestJSON(t, "dev.b", carolOnly),
	}, map[string][]byte{
		"a/ENT.json": nil,
		"b/ENT.json": diffEntity("ENT", "0.2.0", "github:alice", "github:alice"),
	})
	for _, target := range []string{filepath.Join(repo, "b"), filepath.Join(repo, "b", "ENT.json")} {
		out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target)
		if err == nil || !strings.Contains(out, "RD023") {
			t.Errorf("diff %s: err %v, want RD023\n%s", target, err, out)
		}
	}
}

// benchRepo returns a repository whose base holds n entity files in one
// Realm, the first edited in the work tree.
func benchRepo(tb testing.TB, n int) string {
	tb.Helper()
	base := map[string][]byte{"rules/realm.json": []byte(`{"realm":{"id":"dev.test","title":"T","version":"0.1.0","contributors":[{"id":"github:alice"}]}}`)}
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("E%d", i)
		base["rules/"+id+".json"] = diffEntity(id, "0.1.0", "github:alice")
	}
	return gitRepoWith(tb, base, map[string][]byte{"rules/E1.json": diffEntity("E1", "0.2.0", "github:alice", "github:alice")})
}

// A file edited in place reads its own base blob, not every entity file of
// the repository: the entity index stays unbuilt.
func TestDiffInPlaceEditReadsNoIndex(t *testing.T) {
	repo := benchRepo(t, 20)
	rel := "rules/E1.json"
	base, err := listBase("HEAD", rel, repo)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := writeBaseTree(base, "HEAD", path.Dir(rel), repo)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.close()
	head := filepath.Join(repo, filepath.FromSlash(rel))
	data, err := os.ReadFile(head)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tree.contributorsFor(rel, head, repo, data); err != nil {
		t.Fatal(err)
	}
	if tree.entityIDs != nil {
		t.Errorf("an in-place edit built the entity index of %d files", len(tree.entries))
	}
}

// BenchmarkDiffFile diffs one file edited in place in a Realm of 500.
func BenchmarkDiffFile(b *testing.B) {
	repo := benchRepo(b, 500)
	target := filepath.Join(repo, "rules", "E1.json")
	b.ResetTimer()
	for range b.N {
		if _, err := diffFile(target, "HEAD", repo, false); err != nil {
			b.Fatal(err)
		}
	}
}

// A linked realm.json outside the compared path isn't read, so its Realm ID
// is unknown: a file in a new Realm whose ID chain no readable Realm of the
// base resolves could be in it, and is refused. An in-place edit in a Realm
// the base holds readably still passes (TestDiffUnrelatedManifestLink).
func TestDiffUnresolvedRealmWithALinkedManifest(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	writeFile(t, repo, "a/realm.json", string(manifestJSON(t, "dev.x", aliceOnly)))
	writeFile(t, repo, "a/ENT.json", string(diffEntity("ENT", "0.1.0", "github:alice")))
	writeFile(t, repo, "vendor/real.json", string(manifestJSON(t, "dev.v", carolOnly)))
	gitRun(t, repo, "add", "-A")
	commitBlob(t, repo, "120000", "vendor/realm.json", "real.json")
	gitRun(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "base")

	// A new sub-realm of the linked Realm, outside it: its list is the
	// linked parent's, which can't be read.
	writeFile(t, repo, "child/realm.json", string(manifestJSON(t, "dev.v.child", nil)))
	writeFile(t, repo, "child/NEW.json", string(diffEntity("NEW", "0.1.0", "github:mallory")))
	for _, target := range []string{filepath.Join(repo, "child"), filepath.Join(repo, "child", "NEW.json")} {
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); !errors.Is(err, errDiffLink) {
			t.Errorf("diff %s: err = %v, want errDiffLink", target, err)
		}
	}
}

// A rule moved from Realm A into Realm B while Realm C deletes an entity of
// the same ID: the move leaves its Realm, so every origin's list applies,
// C's included (fail closed); only a move within the head's own Realm drops
// the others.
func TestDiffCrossRealmMoveBesideSameIDDelete(t *testing.T) {
	both := []entity.Contributor{{ID: "github:alice"}, {ID: "github:carol"}}
	repo := gitRepoWith(t, map[string][]byte{
		"a/realm.json": manifestJSON(t, "dev.a", both),
		"a/ENT.json":   diffEntity("ENT", "0.1.0", "github:alice"),
		"b/realm.json": manifestJSON(t, "dev.b", both),
		"c/realm.json": manifestJSON(t, "dev.c", carolOnly),
		"c/ENT.json":   diffEntity("ENT", "0.1.0", "github:carol"),
	}, map[string][]byte{
		"a/ENT.json": nil,
		"b/ENT.json": diffEntity("ENT", "0.2.0", "github:alice", "github:alice"),
		"c/ENT.json": nil,
	})
	out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", filepath.Join(repo, "b"))
	if err == nil || !strings.Contains(out, "RD023") {
		t.Errorf("err %v, want RD023 from C's list\n%s", err, out)
	}
}

// The climb stops at the first level the base doesn't resolve while it holds
// a linked manifest: a change in a new Realm a.b.c, with a readable a and a
// link that may be a.b, is refused, not checked against a's list.
func TestDiffClimbStopsAtAnUnresolvedLevelWithALink(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	writeFile(t, repo, "a/realm.json", string(manifestJSON(t, "a", []entity.Contributor{{ID: "github:alice"}, {ID: "github:mallory"}})))
	writeFile(t, repo, "a/ENT.json", string(diffEntity("ENT", "0.1.0", "github:alice")))
	writeFile(t, repo, "ab/real.json", string(manifestJSON(t, "a.b", aliceOnly)))
	gitRun(t, repo, "add", "-A")
	commitBlob(t, repo, "120000", "ab/realm.json", "real.json")
	gitRun(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "base")

	writeFile(t, repo, "abc/realm.json", string(manifestJSON(t, "a.b.c", nil)))
	writeFile(t, repo, "abc/NEW.json", string(diffEntity("NEW", "0.1.0", "github:mallory")))
	for _, target := range []string{filepath.Join(repo, "abc"), filepath.Join(repo, "abc", "NEW.json")} {
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); !errors.Is(err, errDiffLink) {
			t.Errorf("diff %s: err = %v, want errDiffLink", target, err)
		}
	}

	// A new file in a, the Realm the base resolves at its own level, passes.
	if err := os.RemoveAll(filepath.Join(repo, "abc")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "a/OTH.json", string(diffEntity("OTH", "0.1.0", "github:alice")))
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", filepath.Join(repo, "a")); err != nil {
		t.Errorf("diff a: %v\n%s", err, out)
	}
}

// linkedBase commits files and, as a link, each path of links, then returns
// the repository.
func linkedBase(t *testing.T, files map[string][]byte, links ...string) string {
	t.Helper()
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	for name, data := range files {
		writeFile(t, repo, name, string(data))
	}
	gitRun(t, repo, "add", "-A")
	for _, l := range links {
		commitBlob(t, repo, "120000", l, "real.json")
	}
	gitRun(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "base")
	return repo
}

// A rule moved from under a linked manifest is refused even when the head's
// Realm also deletes an entity of the same ID: the linked origin is seen
// before the origins are narrowed to the head's Realm.
func TestDiffLinkedOriginBeforeNarrowing(t *testing.T) {
	repo := linkedBase(t, map[string][]byte{
		"a/realm.json":     manifestJSON(t, "dev.a", aliceOnly),
		"a/ENT.json":       diffEntity("ENT", "0.1.0", "github:alice"),
		"vendor/real.json": manifestJSON(t, "dev.v", carolOnly),
		"vendor/ENT.json":  diffEntity("ENT", "0.1.0", "github:carol"),
	}, "vendor/realm.json")
	if err := os.Remove(filepath.Join(repo, "a", "ENT.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "vendor", "ENT.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "a/sub/ENT.json", string(diffEntity("ENT", "0.2.0", "github:alice", "github:alice")))
	for _, target := range []string{filepath.Join(repo, "a", "sub"), filepath.Join(repo, "a", "sub", "ENT.json")} {
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); !errors.Is(err, errDiffLink) {
			t.Errorf("diff %s: err = %v, want errDiffLink", target, err)
		}
	}
}

// While the base holds a link, a new Realm is refused even when its ID is
// one a readable Realm elsewhere holds: the head's Realm must be the base's,
// at the same path.
func TestDiffNewRealmReusingAReadableIDWithALink(t *testing.T) {
	repo := linkedBase(t, map[string][]byte{
		"a/realm.json":     manifestJSON(t, "dev.a", []entity.Contributor{{ID: "github:alice"}, {ID: "github:mallory"}}),
		"a/ENT.json":       diffEntity("ENT", "0.1.0", "github:alice"),
		"vendor/real.json": manifestJSON(t, "dev.v", aliceOnly),
	}, "vendor/realm.json")
	writeFile(t, repo, "copy/realm.json", string(manifestJSON(t, "dev.a", nil)))
	writeFile(t, repo, "copy/NEW.json", string(diffEntity("NEW", "0.1.0", "github:mallory")))
	for _, target := range []string{filepath.Join(repo, "copy"), filepath.Join(repo, "copy", "NEW.json")} {
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); !errors.Is(err, errDiffLink) {
			t.Errorf("diff %s: err = %v, want errDiffLink", target, err)
		}
	}
}

// A head realm.json with no Realm ID can't be matched to any list: a file in
// it is refused, with errDiffLink while the base holds a link.
func TestDiffRealmWithoutIDIsRefused(t *testing.T) {
	noID := []byte(`{"realm":{"title":"T","version":"0.1.0"}}`)
	for name, tc := range map[string]struct {
		links []string
		want  error
	}{
		"with a linked manifest": {[]string{"vendor/realm.json"}, errDiffLink},
		"without one":            {nil, errRealmWithoutID},
	} {
		t.Run(name, func(t *testing.T) {
			repo := linkedBase(t, map[string][]byte{
				"a/realm.json":     manifestJSON(t, "dev.a", aliceOnly),
				"a/ENT.json":       diffEntity("ENT", "0.1.0", "github:alice"),
				"vendor/real.json": manifestJSON(t, "dev.v", aliceOnly),
			}, tc.links...)
			writeFile(t, repo, "x/realm.json", string(noID))
			writeFile(t, repo, "x/NEW.json", string(diffEntity("NEW", "0.1.0", "github:mallory")))
			for _, target := range []string{filepath.Join(repo, "x"), filepath.Join(repo, "x", "NEW.json")} {
				if _, err := testutil.ExecuteCommand(NewRootCmd(), "diff", target); !errors.Is(err, tc.want) {
					t.Errorf("diff %s: err = %v, want %v", target, err, tc.want)
				}
			}
		})
	}
}

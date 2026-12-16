package cmd

import (
	"path/filepath"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

var renamedContributors = []entity.Contributor{{ID: "github:alice", GitHubID: 1234567}, {ID: "github:alice-gh", GitHubID: 1234567}}

func TestRenamesIdentifier(t *testing.T) {
	for _, tc := range []struct {
		m    map[string]string
		want bool
	}{
		{map[string]string{"github:alice": "github:alice-gh"}, true},
		{map[string]string{"@alice": "github:alice"}, false},
		{map[string]string{"github:alice": "github:alice"}, false},
	} {
		if got := renamesIdentifier(tc.m); got != tc.want {
			t.Errorf("renamesIdentifier(%v) = %v, want %v", tc.m, got, tc.want)
		}
	}
}

func TestUncommittedContributors(t *testing.T) {
	tests := []struct {
		name       string
		base, head map[string][]byte
		dir        string
		want       bool
	}{
		{
			"listed in the working tree only",
			map[string][]byte{"rules/realm.json": manifestJSON(t, "dev.test", nil)},
			map[string][]byte{"rules/realm.json": manifestJSON(t, "dev.test", renamedContributors)},
			"rules", true,
		},
		{
			"committed",
			map[string][]byte{"rules/realm.json": manifestJSON(t, "dev.test", renamedContributors)},
			nil, "rules", false,
		},
		{
			"a sub-realm, its parent's list changed",
			map[string][]byte{
				"rules/realm.json":      manifestJSON(t, "dev.test", nil, "auth"),
				"rules/auth/realm.json": manifestJSON(t, "dev.test.auth", nil),
			},
			map[string][]byte{"rules/realm.json": manifestJSON(t, "dev.test", renamedContributors, "auth")},
			"rules/auth", true,
		},
		{
			"a manifest never committed",
			map[string][]byte{"README": []byte("x")},
			map[string][]byte{"rules/realm.json": manifestJSON(t, "dev.test", renamedContributors)},
			"rules", true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := gitRepoWith(t, tt.base, tt.head)
			if _, got := uncommittedContributors(filepath.Join(repo, tt.dir)); got != tt.want {
				t.Errorf("uncommittedContributors = %v, want %v", got, tt.want)
			}
		})
	}

	// Outside a git repository nothing can be told.
	dir := t.TempDir()
	writeFile(t, dir, "realm.json", string(manifestJSON(t, "dev.test", renamedContributors)))
	if _, got := uncommittedContributors(dir); got {
		t.Error("a realm outside git reported uncommitted contributors")
	}
}

// rewrite-added-by warns, without failing on that account, when it renames
// an identifier against contributors that aren't committed.
func TestRealmRewriteAddedByWarnsUncommittedContributors(t *testing.T) {
	repo := gitRepoWith(t,
		map[string][]byte{"rules/realm.json": manifestJSON(t, "dev.test", nil)},
		map[string][]byte{"rules/realm.json": manifestJSON(t, "dev.test", renamedContributors)})
	out, _ := testutil.ExecuteCommand(NewRootCmd(), "realm", "rewrite-added-by",
		"--map", "github:alice=github:alice-gh", "--dir", filepath.Join(repo, "rules"), "--dry-run")
	testutil.AssertContains(t, out, "warning: the contributors in")
	testutil.AssertContains(t, out, "RD037")

	out, _ = testutil.ExecuteCommand(NewRootCmd(), "realm", "rewrite-added-by",
		"--map", "@alice=github:alice", "--dir", filepath.Join(repo, "rules"), "--dry-run")
	testutil.AssertNotContains(t, out, "warning: the contributors in")
}

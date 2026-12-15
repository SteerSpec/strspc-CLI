package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// RD037 judges an added_by change against the contributors of the base Realm
// holding the file (CTRB-011): a change can't list the new login with the
// old one's github_id and rename in one go. Listing them in the base first
// lets the rename through.
func TestDiffAddedByRenameUsesBaseContributors(t *testing.T) {
	renamed := []entity.Contributor{{ID: "github:alice", GitHubID: 1234567}, {ID: "github:alice-gh", GitHubID: 1234567}}
	tests := []struct {
		name   string
		base   []entity.Contributor
		target string
		want   int
	}{
		{"base lists none, file", nil, "rules/AAA.json", 1},
		{"base lists none, directory", nil, "rules", 1},
		{"base lists the rename", renamed, "rules/AAA.json", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := gitRepoWith(t,
				map[string][]byte{
					"rules/realm.json": manifestJSON(t, "dev.test", tt.base),
					"rules/AAA.json":   diffEntity("AAA", "0.1.0", "github:alice"),
				},
				map[string][]byte{
					"rules/realm.json": manifestJSON(t, "dev.test", renamed),
					"rules/AAA.json":   diffEntity("AAA", "0.1.1", "github:alice-gh"),
				})
			out, err := testutil.ExecuteCommand(NewRootCmd(), "diff", filepath.Join(repo, tt.target))
			if got := strings.Count(out, "RD037"); got != tt.want {
				t.Errorf("RD037 reported %d times, want %d (error %v):\n%s", got, tt.want, err, out)
			}
			if tt.want > 0 && err == nil {
				t.Errorf("diff passed with RD037:\n%s", out)
			}
		})
	}
}

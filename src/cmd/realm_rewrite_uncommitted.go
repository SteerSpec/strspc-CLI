package cmd

import (
	"path/filepath"
	"slices"

	"github.com/SteerSpec/strspc-manager/src/entity"
)

// renamesIdentifier reports whether m maps a contributor identifier to
// another value: a change CTRB-011 checks against the Realm's contributors.
func renamesIdentifier(m map[string]string) bool {
	for from, to := range m {
		if from != to && entity.IsContributorID(from) {
			return true
		}
	}
	return false
}

// uncommittedContributors returns the realm.json whose contributors the
// Realm in dir uses (CTRB-006: a sub-realm's parent's), and whether its
// contributors differ from those of the committed copy at HEAD, or it has
// none committed. It is false whenever that can't be told, such as outside
// a git repository: the result only decides a warning.
func uncommittedContributors(dir string) (string, bool) {
	abs := resolvedPath(dir)
	rf, err := entity.LoadRealm(filepath.Join(abs, "realm.json"))
	if err != nil {
		return "", false
	}
	for parent := entity.ParentRealm(abs, rf.Realm.ID); parent != nil; parent = entity.ParentRealm(abs, rf.Realm.ID) {
		abs, rf = filepath.Dir(abs), parent
	}
	manifest := filepath.Join(abs, "realm.json")
	root, err := gitRoot(abs)
	if err != nil {
		return "", false
	}
	committed, err := gitOutput(root, "show", "HEAD:"+relSlash(resolvedPath(root), manifest))
	if err != nil {
		return manifest, len(rf.Realm.Contributors) > 0
	}
	base, err := entity.ParseRealm(committed)
	if err != nil {
		return "", false
	}
	return manifest, !slices.Equal(base.Realm.Contributors, rf.Realm.Contributors)
}

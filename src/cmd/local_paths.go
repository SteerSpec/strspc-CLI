package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/remote"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
)

// isLocalSource reports whether source, a rule source or a dependency's
// source, names a directory rather than a download.
func isLocalSource(source string) bool {
	return strings.TrimSpace(source) != "" && !strings.HasPrefix(source, remote.Scheme) && !strings.Contains(source, "://")
}

// errBackslashSource refuses a local dependency source holding a backslash:
// a separator on Windows only, so the directory it names would depend on the
// system, as strspc-manager refuses it (RR001).
var errBackslashSource = errors.New(`source holds a backslash: use / to separate directories`)

// checkLocalSources refuses each local source of entries that
// localRuleSourceDir refuses, before anything opens it: project content
// chooses them.
func checkLocalSources(cwd string, entries []ruleresolve.SourceEntry) error {
	for _, e := range entries {
		if !isLocalSource(e.Source) {
			continue
		}
		if _, err := localRuleSourceDir(cwd, e.Source); err != nil {
			return fmt.Errorf("rule source: %w", err)
		}
	}
	return nil
}

// checkDependencySources walks rf, the manifest of the realm in dir, the
// manifests of the sub-realms it lists and those of the local dependencies
// they reach, and refuses each local dependency source that projectPath
// refuses, or that resolves outside the repository holding dir (sourceRoot),
// before the realm resolver opens any of them. seen holds the directories
// already walked.
func checkDependencySources(dir string, rf *entity.RealmFile, seen *dirSet) error {
	return walkDependencySources(dir, rf, seen, nil)
}

// checkCachedDependencySources is checkDependencySources for a realm
// downloaded into the cache, which is in no repository of the project: its
// local sources name paths of the repository it was downloaded from, which
// the resolver resolves there (realmresolve.WithOrigin).
func checkCachedDependencySources(dir string, rf *entity.RealmFile, seen *dirSet) error {
	return walkDependencySourcesIn("", dir, rf, seen, nil)
}

// walkDependencySources is checkDependencySources, calling probe, when not
// nil, with the path of each realm.json the walk looks for (loadRealmIfAny)
// and the realm.json naming it, before the walk reads it. strspc sources
// --local lists those paths through here.
func walkDependencySources(dir string, rf *entity.RealmFile, seen *dirSet, probe func(manifest, origin string)) error {
	root, err := sourceRoot(dir, "")
	if err != nil {
		return fmt.Errorf("realm %s: %w", rf.Realm.ID, err)
	}
	return walkDependencySourcesIn(root, dir, rf, seen, probe)
}

// errRealmOutsideRepo refuses a realm a walk reaches whose directory resolves
// outside the repository the walk is held to.
var errRealmOutsideRepo = errors.New("its directory resolves outside the repository")

// resolveDir is realPath, for declarerRoot. Package-level so tests can make
// it fail.
var resolveDir = realPath

// declarerRoot returns the root that the local sources of the realm in dir,
// reached by a walk held to root, must resolve inside: the innermost
// repository holding dir (repoTop), such as a submodule, when that is inside
// root, and root otherwise. The root only narrows: a dir that resolves outside
// root is refused, as is one that can't be resolved. A walk held to no root
// ("") stays so.
func declarerRoot(root, dir string) (string, error) {
	if root == "" {
		return "", nil
	}
	d, err := resolveDir(dir)
	if err != nil {
		return "", fmt.Errorf("resolving its directory: %w", err)
	}
	if !pathWithin(root, d) {
		return "", errRealmOutsideRepo
	}
	// Before the repository of d is looked for: d is the path as written
	// where a junction isn't evaluated.
	if err := refuseLinksBelow(root, dir); err != nil {
		return "", fmt.Errorf("checking its directory: %w", err)
	}
	if top := repoTop(d); top != "" && pathWithin(root, top) {
		return top, nil
	}
	return root, nil
}

// walkDependencySourcesIn is walkDependencySources with each local
// dependency source required to resolve inside root, or inside the
// innermost repository holding the realm that declares it (declarerRoot);
// an empty root requires nothing.
func walkDependencySourcesIn(root, dir string, rf *entity.RealmFile, seen *dirSet, probe func(manifest, origin string)) error {
	type declarer struct {
		dir, root string
		deps      []entity.RealmDep
	}
	var decls []declarer
	// The realm and all its sub-realms, although the resolver refuses a
	// sub-realm that lists more (RR010). No depth limit: seen bounds the walk,
	// and a directory cut off at a limit would be skipped when reached again.
	var walk func(d string, r *entity.RealmFile) error
	walk = func(d string, r *entity.RealmFile) error {
		if !seen.enter(root, d) {
			return nil
		}
		declRoot, err := declarerRoot(root, d)
		if err != nil {
			return fmt.Errorf("realm %s: %w", printableRealmID(r.Realm.ID), err)
		}
		decls = append(decls, declarer{d, declRoot, r.Dependencies})
		for _, sub := range r.SubRealms {
			if !isSubRealmName(sub) {
				continue // RM008, which the resolver reports
			}
			subDir, err := projectPath(d, sub)
			if err != nil {
				return fmt.Errorf("sub-realm of %s: %w", r.Realm.ID, err)
			}
			// Before its manifest is read.
			if _, err := declarerRoot(root, subDir); err != nil {
				return fmt.Errorf("sub-realm of %s: %q: %w", r.Realm.ID, sub, err)
			}
			if probe != nil {
				probe(filepath.Join(subDir, "realm.json"), filepath.Join(d, "realm.json"))
			}
			srf, err := loadRealmIfAny(subDir)
			if err != nil {
				return fmt.Errorf("sub-realm of %s: %w", r.Realm.ID, err)
			}
			if srf != nil {
				if err := walk(subDir, srf); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(dir, rf); err != nil {
		return err
	}
	for _, d := range decls {
		declRoot := d.root
		for _, dep := range d.deps {
			if !isLocalSource(dep.Source) {
				continue
			}
			p, err := "", errBackslashSource
			if !strings.Contains(dep.Source, `\`) {
				p, err = projectPath(d.dir, dep.Source)
			}
			if err == nil {
				err = checkSourceInRoot(declRoot, dep.Source, p)
			}
			if err == nil {
				if probe != nil {
					probe(filepath.Join(p, "realm.json"), filepath.Join(d.dir, "realm.json"))
				}
				var drf *entity.RealmFile
				if drf, err = loadRealmIfAny(p); err == nil && drf != nil {
					err = walkDependencySourcesIn(root, p, drf, seen, probe)
				}
			}
			if err != nil {
				return fmt.Errorf("dependency %s of %s: %w", dep.RealmID, rf.Realm.ID, err)
			}
		}
	}
	return nil
}

// dirSet holds the directories a walk has entered, by identity rather than
// by path: links leading back give a new path at every level, so only
// identity keeps a walk over sub-realms and dependencies finite. A directory
// is entered once per root its sources must resolve inside: entered by a walk
// held to no root, or to another, it is still checked against this one.
type dirSet struct{ entered []enteredDir }

// enteredDir is a directory a walk held to root entered.
type enteredDir struct {
	root string
	fi   os.FileInfo
}

// enter reports whether dir is new to s for root, and adds it. A directory
// that can't be read isn't entered: there is nothing to walk in it.
func (s *dirSet) enter(root, dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || slices.ContainsFunc(s.entered, func(e enteredDir) bool { return e.root == root && os.SameFile(e.fi, fi) }) {
		return false
	}
	s.entered = append(s.entered, enteredDir{root, fi})
	return true
}

// loadRealmIfAny loads dir/realm.json. It returns an error only when
// projectPath refuses the manifest, and no manifest when there is none or it
// doesn't load, which the resolver reports.
func loadRealmIfAny(dir string) (*entity.RealmFile, error) {
	manifest, err := projectPath(dir, "realm.json")
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(manifest); err != nil {
		return nil, nil //nolint:nilerr // none: nothing to check
	}
	rf, err := entity.LoadRealm(manifest)
	if err != nil {
		return nil, nil //nolint:nilerr // left to the resolver
	}
	return rf, nil
}

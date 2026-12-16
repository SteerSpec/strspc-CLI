package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/SteerSpec/strspc-manager/src/realmresolve"
)

// managerSourceRoot returns the option that passes the per-realm source root
// to the manager, for the local realm in dir: the root the CLI holds the
// realm's local dependency sources to (sourceRoot, with project as the
// project directory). Where a git repository holds the realm, it returns
// none, and the manager's default, that repository, applies. Outside any
// repository it keeps sibling dependency sources working: the manager's
// default there is the realm's own directory. When the root can't be worked
// out, it returns none too, leaving the manager's default.
func managerSourceRoot(dir, project string) []realmresolve.Option {
	d, err := realPath(dir)
	if err != nil || repoTop(d) != "" {
		return nil
	}
	root, err := sourceRoot(dir, project)
	if err != nil {
		return nil
	}
	return []realmresolve.Option{realmresolve.WithSourceRoot(root)}
}

// errSourceOutsideRepo refuses a local dependency source that resolves outside
// the repository holding the realm that declares it.
var errSourceOutsideRepo = errors.New("resolves outside the repository: local dependency sources must be inside it")

// sourceRoot returns the directory that the local dependency sources of the
// realm in dir must resolve inside: the top level of the git repository
// holding dir (repoTop). Outside a repository it is project, a project
// directory the user named, when that holds dir, and dir itself otherwise.
// The result is absolute, with its links evaluated. Where the system needs
// it, a link or junction in dir below the result is refused (refuseLinksBelow).
func sourceRoot(dir, project string) (string, error) {
	root, err := sourceRootOf(dir, project)
	if err != nil {
		return "", err
	}
	if err := refuseLinksBelow(root, dir); err != nil {
		return "", fmt.Errorf("realm directory %s: %w", dir, err)
	}
	return root, nil
}

// sourceRootOf is sourceRoot without the refusal of links.
func sourceRootOf(dir, project string) (string, error) {
	d, err := realPath(dir)
	if err != nil {
		return "", fmt.Errorf("resolving the repository of %s: %w", dir, err)
	}
	if top := repoTop(d); top != "" {
		return top, nil
	}
	if project != "" {
		if p, err := realPath(project); err == nil && pathWithin(p, d) {
			return p, nil
		}
	}
	return d, nil
}

// refuseLinksBelow refuses, where the system needs it (refuseProjectLinks,
// as projectPath does), a link or junction among the components of dir from
// dir itself up to root, both included: Windows doesn't evaluate a junction,
// so the repository found from a path through one could be another than the
// one it leads to. It walks dir up until a component resolves to root;
// reaching the top of the volume first means dir isn't below root, which is
// refused too. An empty root checks nothing.
func refuseLinksBelow(root, dir string) error {
	if !refuseProjectLinks || root == "" {
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}
	for cur := abs; ; {
		// The link check comes first, so that neither dir nor the component
		// that is the root is taken as the boundary while being a link.
		if fi, err := os.Lstat(cur); err == nil && isLinkOrJunction(cur, fi.Mode()) {
			return fmt.Errorf("%s %w", cur, errProjectLink)
		}
		if r, err := realPath(cur); err == nil && r == root {
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return errRealmOutsideRepo
		}
		cur = parent
	}
}

// repoTop returns the top level of the git repository holding d, absolute and
// with its links evaluated, or "" when there is none: the first directory from
// d up that holds a repository (isRepoDir). For a realm under the user's home
// directory the search stops below it, so neither it nor a directory above it
// is taken for the realm's repository.
func repoTop(d string) string {
	home := ""
	if h, err := os.UserHomeDir(); err == nil {
		if h, err = realPath(h); err == nil && pathWithin(h, d) {
			home = h
		}
	}
	for cur := d; ; {
		if home != "" && pathWithin(cur, home) {
			return "" // home or above it
		}
		if isRepoDir(cur) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

// isRepoDir reports whether dir is the top level of a git repository: its
// .git is a directory holding HEAD, or a file naming in a gitdir: line a
// directory that exists, as a worktree's or a submodule's does.
func isRepoDir(dir string) bool {
	dotGit := filepath.Join(dir, ".git")
	fi, err := os.Lstat(dotGit)
	if err != nil {
		return false
	}
	if fi.IsDir() {
		head, err := os.Lstat(filepath.Join(dotGit, "HEAD"))
		return err == nil && head.Mode().IsRegular()
	}
	if !fi.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return false
	}
	line, _, _ := strings.Cut(string(data), "\n")
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	if gitDir = strings.TrimSpace(gitDir); !ok || gitDir == "" {
		return false
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	gi, err := os.Stat(gitDir)
	return err == nil && gi.IsDir()
}

// errLinkHops is the error of a path whose links don't end within
// maxLinkHops, such as a loop.
var errLinkHops = errors.New("too many links")

// realPath returns p made absolute and cleaned, with every link on it
// followed: each component is looked at in turn, and one that is a link is
// replaced by its target, whether that target exists or not, which is then
// looked at the same way. A target is walked as written, never cleaned, so
// each .. in it is taken after the component before it, a link perhaps, was
// looked at. Only a component with no entry at all, and what follows it, is
// joined on as written, since nothing there can be opened yet. The part that
// exists is spelled as the system spells it (EvalSymlinks).
//
// p itself is cleaned first: callers open the cleaned path (projectPath and
// filepath.Join clean what they return), so that is the path judged.
func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", p, err)
	}
	vol := filepath.VolumeName(abs)
	cur := vol + string(filepath.Separator)
	queue := splitPath(abs[len(vol):])
	hops := 0
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, name)
		fi, err := os.Lstat(next)
		if err != nil {
			// No entry: nothing below it can be opened, so the rest is as
			// written. The part that exists is spelled as the system does.
			return filepath.Join(append([]string{systemSpelling(cur), name}, queue...)...), nil
		}
		raw, isLink, err := readLinkEntry(next, fi.Mode())
		if err != nil {
			return "", fmt.Errorf("resolving %s: %w", p, err)
		}
		if !isLink {
			cur = next
			continue
		}
		hops++
		if hops > maxLinkHops {
			return "", fmt.Errorf("resolving %s: %w", p, errLinkHops)
		}
		// resolveLinkTarget refuses a target that depends on more than the
		// link, as strspc sources does. Its result is cleaned, so only its
		// refusal is used: the target is walked as written, each .. after
		// the component before it was looked at, as the system takes it.
		if _, err := resolveLinkTarget(next, raw, runtime.GOOS == "windows"); err != nil {
			return "", fmt.Errorf("resolving %s: the link %s: %w", p, next, err)
		}
		if vol, rest, abs := absLinkTarget(raw); abs {
			cur = vol + string(filepath.Separator)
			queue = append(splitPath(rest), queue...)
			continue
		}
		// Relative to the link's directory, which is cur.
		queue = append(splitPath(raw), queue...)
	}
	return systemSpelling(cur), nil
}

// absLinkTarget splits raw, a link target resolveLinkTarget accepts, into its
// volume and the rest, as written, when it is absolute: from / elsewhere, and
// on Windows a drive-absolute path, after the \??\ prefix a junction stores.
func absLinkTarget(raw string) (vol, rest string, abs bool) {
	if runtime.GOOS != "windows" {
		if strings.HasPrefix(raw, "/") {
			return "", raw, true
		}
		return "", "", false
	}
	raw = strings.TrimPrefix(raw, `\??\`)
	if !isDriveAbsolute(raw) {
		return "", "", false
	}
	vol = filepath.VolumeName(raw)
	return vol, raw[len(vol):], true
}

// splitPath splits p at its separators, both / and the system's.
func splitPath(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator })
}

// readLinkEntry returns the target path, an entry of the given mode, names
// when it is a link: a symbolic link, or on Windows a junction, which reads
// as an irregular entry. An irregular entry whose target can't be read, such
// as a cloud drive's placeholder, is not a link.
func readLinkEntry(path string, mode os.FileMode) (target string, isLink bool, err error) {
	switch {
	case mode&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return "", false, fmt.Errorf("reading the link %s: %w", path, err)
		}
		return target, true, nil
	case mode&os.ModeIrregular != 0:
		if target, err := os.Readlink(path); err == nil {
			return target, true, nil
		}
	}
	return "", false, nil
}

// systemSpelling returns dir, an existing directory with no link on it, as
// the system spells it (EvalSymlinks: a short name expanded, for example),
// or dir as given when that fails.
func systemSpelling(dir string) string {
	if s, err := filepath.EvalSymlinks(dir); err == nil {
		return s
	}
	return dir
}

// pathWithin reports whether p is root or below it. Both are absolute and
// cleaned.
func pathWithin(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkSourceInRoot refuses source, a local dependency source that names the
// path p, unless p resolves inside root. An empty root checks nothing.
func checkSourceInRoot(root, source, p string) error {
	inside, err := pathInRoot(root, p)
	if err != nil {
		return fmt.Errorf("source %q: %w", source, err)
	}
	if !inside {
		return fmt.Errorf("source %q %w", source, errSourceOutsideRepo)
	}
	return nil
}

// pathInRoot reports whether p resolves inside root. An empty root holds
// every path.
func pathInRoot(root, p string) (bool, error) {
	if root == "" {
		return true, nil
	}
	resolved, err := realPath(p)
	if err != nil {
		return false, fmt.Errorf("resolving %s: %w", p, err)
	}
	return pathWithin(root, resolved), nil
}

// errRuleSourceOutsideRepo refuses a local rule source of the config that
// resolves outside the repository holding the project.
var errRuleSourceOutsideRepo = errors.New("resolves outside the repository: local rule sources must be inside it")

// errSubRealmOutsideRepo refuses a sub-realm whose directory resolves outside
// the repository holding the realm that declares it.
var errSubRealmOutsideRepo = errors.New("resolves outside the repository: sub-realms must be inside it")

// localRuleSourceDir returns the directory that source, a local rule source
// of the config in the project at cwd, names. It is refused, as projectPath
// refuses it or when it resolves outside the repository holding the project
// (sourceRoot, with cwd as the project directory).
func localRuleSourceDir(cwd, source string) (string, error) {
	p, err := projectPath(cwd, source)
	if err != nil {
		return "", fmt.Errorf("source %q: %w", source, err)
	}
	root, err := sourceRoot(cwd, cwd)
	if err != nil {
		return "", fmt.Errorf("source %q: %w", source, err)
	}
	inside, err := pathInRoot(root, p)
	if err != nil {
		return "", fmt.Errorf("source %q: %w", source, err)
	}
	if !inside {
		return "", fmt.Errorf("source %q %w", source, errRuleSourceOutsideRepo)
	}
	return p, nil
}

// subRealmDir returns the directory of the sub-realm name that the realm in
// dir declares. It is refused as projectPath refuses it, which includes a
// link or junction where the system needs it, or when it resolves outside the
// repository holding dir (sourceRoot): a link there may not lead out of it.
func subRealmDir(dir, name string) (string, error) {
	p, err := projectPath(dir, name)
	if err != nil {
		return "", fmt.Errorf("sub-realm %q: %w", name, err)
	}
	root, err := sourceRoot(dir, "")
	if err != nil {
		return "", fmt.Errorf("sub-realm %q: %w", name, err)
	}
	inside, err := pathInRoot(root, p)
	if err != nil {
		return "", fmt.Errorf("sub-realm %q: %w", name, err)
	}
	if !inside {
		return "", fmt.Errorf("sub-realm %q %w", name, errSubRealmOutsideRepo)
	}
	// The same directory as p, spelled as dir is: callers key on that form.
	return filepath.Join(dir, name), nil
}

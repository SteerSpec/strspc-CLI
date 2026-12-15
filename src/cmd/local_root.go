package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// errSourceOutsideRepo refuses a local dependency source that resolves outside
// the repository holding the realm that declares it.
var errSourceOutsideRepo = errors.New("resolves outside the repository: local dependency sources must be inside it")

// workingDir returns the working directory, the project directory of the
// commands given none. Package-level so tests can set it.
var workingDir = os.Getwd

// sourceRoot returns the directory that the local dependency sources of the
// realm in dir must resolve inside: the top level of the git repository
// holding dir, the first directory up from it holding .git. Outside a
// repository it is the project directory when that holds dir, and dir itself
// otherwise. The project directory is project, or the working directory when
// project is "". The result is absolute, with its links evaluated.
func sourceRoot(dir, project string) (string, error) {
	d, err := realPath(dir)
	if err != nil {
		return "", err
	}
	for cur := d; ; {
		if _, err := os.Lstat(filepath.Join(cur, ".git")); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if project == "" {
		if project, err = workingDir(); err != nil {
			return d, nil //nolint:nilerr // no working directory: dir alone
		}
	}
	if p, err := realPath(project); err == nil && pathWithin(p, d) {
		return p, nil
	}
	return d, nil
}

// realPath returns p made absolute and cleaned, with the links of the part of
// it that exists evaluated; the rest, which can't be opened yet, is joined on
// as written.
func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	var rest []string
	for cur := abs; ; {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(append([]string{resolved}, rest...)...), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
		cur = parent
	}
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
	if root == "" {
		return nil
	}
	resolved, err := realPath(p)
	if err != nil {
		return fmt.Errorf("source %q: %w", source, err)
	}
	if !pathWithin(root, resolved) {
		return fmt.Errorf("source %q %w", source, errSourceOutsideRepo)
	}
	return nil
}

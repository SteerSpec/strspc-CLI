package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// writeBelow writes data to rel, a path below root, the way init, ci init
// and skill write their files: no directory on the way below root, nor the
// file itself, may be a symbolic link (checkNoLinkBelow), missing
// directories are created inside root, and the file is replaced through a
// temporary file and a rename (replaceFileIn), so an existing regular file is
// replaced and never written through.
func writeBelow(root *os.Root, rel string, data []byte, what string) error {
	rel = filepath.Clean(rel)
	if err := checkNoLinkBelow(root, rel); err != nil {
		return fmt.Errorf("writing %s: %w", what, err)
	}
	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("writing %s: %w", what, err)
		}
	}
	return replaceFileIn(root, rel, data, what)
}

// writeBelowDir is writeBelow for the directory dir, which is created if
// missing. dir is what the user gave, so it is followed like any path typed
// on the command line; only what lies below it is checked.
func writeBelowDir(dir, rel string, data []byte, what string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("opening %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	return writeBelow(root, rel, data, what)
}

// isLinkMode reports whether an entry of mode, as Lstat or a directory
// listing gives it, leads somewhere else: a symbolic link, or on Windows a
// junction or other reparse point, which Lstat reports as ModeIrregular since
// Go 1.23. Nothing is written through either.
func isLinkMode(mode fs.FileMode) bool {
	return mode&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// checkNoLinkBelow refuses rel when a path element below root, the last one
// included, is a symbolic link. Elements that don't exist yet are fine.
func checkNoLinkBelow(root *os.Root, rel string) error {
	cur := ""
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		cur = filepath.Join(cur, part)
		fi, err := root.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("looking at %s: %w", cur, err)
		}
		if isLinkMode(fi.Mode()) {
			return fmt.Errorf("%s is a symlink — refusing to write through it", cur)
		}
	}
	return nil
}

// makeSchemaDir creates the _schema/ directory of the realm in realmDir,
// which must not be a symbolic link, before its schemas are written there.
func makeSchemaDir(realmDir string) error {
	root, err := os.OpenRoot(realmDir)
	if err != nil {
		return fmt.Errorf("creating _schema/: %w", err)
	}
	defer func() { _ = root.Close() }()
	if err := checkNoLinkBelow(root, "_schema"); err != nil {
		return fmt.Errorf("creating _schema/: %w", err)
	}
	if err := root.MkdirAll("_schema", 0o755); err != nil {
		return fmt.Errorf("creating _schema/: %w", err)
	}
	return nil
}

// checkProjectCache refuses the project cache below project, .strspc/cache,
// before a fetcher writes into it, when .strspc, .strspc/cache or anything
// already inside it is a symbolic link, as writeBelow refuses one. A cache
// that doesn't exist yet passes; the fetcher creates it.
func checkProjectCache(project string) error {
	root, err := os.OpenRoot(project)
	if err != nil {
		return fmt.Errorf("opening %s: %w", project, err)
	}
	defer func() { _ = root.Close() }()
	cache := filepath.Join(".strspc", "cache")
	if err := checkNoLinkBelow(root, cache); err != nil {
		return fmt.Errorf("rule cache: %w", err)
	}
	err = fs.WalkDir(root.FS(), filepath.ToSlash(cache), func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if p == filepath.ToSlash(cache) && errors.Is(walkErr, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return walkErr
		}
		if isLinkMode(d.Type()) {
			return fmt.Errorf("%s is a symlink — refusing to write through it", p)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("rule cache: %w", err)
	}
	return nil
}

// checkEvalCache refuses the evaluation cache below project when .strspc or
// one of the files it keeps there (evalCacheFiles: the database, and its
// lock and replacement while it recovers a corrupt one) is a symbolic link.
func checkEvalCache(project string) error {
	root, err := os.OpenRoot(project)
	if err != nil {
		return fmt.Errorf("opening %s: %w", project, err)
	}
	defer func() { _ = root.Close() }()
	for _, name := range evalCacheFiles {
		if name == "cache" {
			continue // the rule cache: checkProjectCache
		}
		if err := checkNoLinkBelow(root, filepath.Join(".strspc", name)); err != nil {
			return err
		}
	}
	return nil
}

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

// isLinkEntry reports whether the entry at path, of mode as Lstat or a
// directory listing gives it, may lead somewhere else, and so is not written
// through. A symbolic link does. Since Go 1.23, Lstat on Windows reports a
// junction, and any other reparse point that isn't a symbolic link, as
// ModeIrregular: such an entry counts as a link unless its reparse tag,
// read without following it, is known to be a placeholder that names no
// other path (reparseTagIsLink). Failing to read the tag, an unknown path
// (""), and an irregular entry on another system all count as a link.
func isLinkEntry(path string, mode fs.FileMode) bool {
	if mode&fs.ModeSymlink != 0 {
		return true
	}
	if mode&fs.ModeIrregular == 0 {
		return false
	}
	if path == "" {
		return true
	}
	tag, err := readReparseTag(path)
	if err != nil {
		return true
	}
	return reparseTagIsLink(tag)
}

// Windows reparse tags that reparseTagIsLink knows.
const (
	reparseTagNameSurrogate   = 0x20000000 // the tag names another path
	reparseTagCloud           = 0x9000001A // IO_REPARSE_TAG_CLOUD; CLOUD_1 to CLOUD_F set bits 12 to 15
	reparseTagCloudMask       = 0xFFFF0FFF
	reparseTagFilePlaceholder = 0x80000015 // IO_REPARSE_TAG_FILE_PLACEHOLDER
)

// reparseTagIsLink reports whether a reparse point of tag counts as a link:
// every tag does, a name surrogate (a symbolic link, a mount point) first of
// all, except the placeholder tags of cloud files, which name no path.
func reparseTagIsLink(tag uint32) bool {
	if tag&reparseTagNameSurrogate != 0 {
		return true
	}
	switch {
	case tag&reparseTagCloudMask == reparseTagCloud, tag == reparseTagFilePlaceholder:
		return false
	}
	return true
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
		if isLinkEntry(filepath.Join(root.Name(), cur), fi.Mode()) {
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
	if err := checkTreeNoLinks(root.FS(), root.Name(), filepath.ToSlash(cache)); err != nil {
		return fmt.Errorf("rule cache: %w", err)
	}
	return nil
}

// checkTreeNoLinks refuses the tree at start in fsys, whose root is the
// directory base ("" when it has none on disk), when an entry in it is a
// link (isLinkEntry). Each entry's mode comes from its Info, not from the
// type its directory listing gives, which some filesystems leave unknown; an
// entry whose Info can't be read is refused too. A start that doesn't exist
// passes.
func checkTreeNoLinks(fsys fs.FS, base, start string) error {
	return fs.WalkDir(fsys, start, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if p == start && errors.Is(walkErr, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return walkErr
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("looking at %s: %w", p, err)
		}
		path := ""
		if base != "" {
			path = filepath.Join(base, filepath.FromSlash(p))
		}
		if isLinkEntry(path, info.Mode()) {
			return fmt.Errorf("%s is a symlink — refusing to write through it", p)
		}
		return nil
	})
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

// physicalPath returns the absolute path p names with every link resolved.
// For a path that doesn't exist yet, the nearest existing parent is resolved
// and the rest joined to it, as it will be created there.
func physicalPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rest := ""
	for cur := abs; ; {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

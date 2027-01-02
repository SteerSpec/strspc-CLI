package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/SteerSpec/strspc-manager/src/ruleeval"
)

// skippedFile is a tracked file that an audit does not read, with why.
type skippedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Reasons a tracked file is not read.
const (
	skipDeleted = "deleted"
	skipSymlink = "symlink"
	skipNotFile = "not a regular file"
	skipBinary  = "binary"
	// skipUnreadable is a file that cannot be inspected. The error itself is
	// not reported: it names the absolute path and varies by OS.
	skipUnreadable = "unreadable"
)

// skipReasons lists the kinds of skipped file, for messages.
const skipReasons = "deleted, symlinked, binary, unreadable or not a regular file"

// collectTreeFiles reads every tracked file under pathspecs (minus the
// excludes and the generated directories) from the working tree, so that
// uncommitted edits count; untracked files do not. Paths are
// repository-relative with forward slashes, in git's order.
//
// What git would not show as text is skipped and reported: a file deleted
// from the working tree, a symlink or a file reached through one (git
// tracks a link's target text, never what it points at), a submodule, and
// a binary file: one that is not valid UTF-8 and that git calls binary, a
// NUL byte in its first 8000 bytes (reportedBinary, as check applies it to a
// diff). Any other file is read as auditText gives it.
func collectTreeFiles(ctx context.Context, repoDir, subDir string, pathspecs []string) (files []ruleeval.File, skipped []skippedFile, err error) {
	args := append([]string{"ls-files", "-z", "--cached", "--"}, pathspecs...)
	args = append(args, diffExcludeSpecs(subDir)...)
	out, err := git(ctx, repoDir, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("listing tracked files: %w", err)
	}
	seen := map[string]bool{}
	links := map[string]bool{} // directory → whether it, or a parent, is a symlink
	for _, p := range strings.Split(out, "\x00") {
		if p == "" || seen[p] {
			continue // an unmerged path is listed once per stage
		}
		seen[p] = true
		if reason := treeFileSkip(repoDir, p, links); reason != "" {
			skipped = append(skipped, skippedFile{Path: p, Reason: reason})
			continue
		}
		data, err := os.ReadFile(filepath.Join(repoDir, filepath.FromSlash(p)))
		if err != nil {
			return nil, nil, fmt.Errorf("reading %s: %w", p, err)
		}
		if reportedBinary(utf8.Valid(data), func() bool { return gitCallsContentBinary(data) }) {
			skipped = append(skipped, skippedFile{Path: p, Reason: skipBinary})
			continue
		}
		files = append(files, ruleeval.File{Path: p, Content: auditText(data)})
	}
	return files, skipped, nil
}

// auditText is a file's content as an audit sends it. Valid UTF-8 is sent as
// it is, but for each NUL byte, written as \0 as check writes one in a diff.
// Each byte that isn't UTF-8 is written as \xNN, where a JSON request would
// turn it into U+FFFD without a trace; the model can then quote the line as
// the files sent hold it, for relocateEvidence to find. No newline changes,
// so the lines keep their numbers. A file with neither is sent unchanged,
// so its hashes and cache keys stay the same.
func auditText(data []byte) string {
	if utf8.Valid(data) {
		return visibleNUL(string(data))
	}
	var b strings.Builder
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, data[0])
		case r == 0:
			b.WriteString(`\0`)
		default:
			b.Write(data[:size])
		}
		data = data[size:]
	}
	return b.String()
}

// treeFileSkip returns why the tracked path p is not read, or "" to read it.
// links memoizes the symlink check of each directory.
func treeFileSkip(repoDir, p string, links map[string]bool) string {
	if dir := path.Dir(p); dir != "." && underSymlink(repoDir, dir, links) {
		return skipSymlink
	}
	info, err := os.Lstat(filepath.Join(repoDir, filepath.FromSlash(p)))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return skipDeleted
	case err != nil:
		return skipUnreadable
	case info.Mode()&fs.ModeSymlink != 0:
		return skipSymlink
	case !info.Mode().IsRegular():
		return skipNotFile
	}
	return ""
}

// underSymlink reports whether the repository-relative directory dir, or
// one of its parents, is a symlink. A missing directory is not (its files
// are then reported deleted); one that cannot be inspected counts as one,
// so that nothing is read through it.
func underSymlink(repoDir, dir string, links map[string]bool) bool {
	if v, ok := links[dir]; ok {
		return v
	}
	v := false
	if parent := path.Dir(dir); parent != "." && underSymlink(repoDir, parent, links) {
		v = true
	} else {
		info, err := os.Lstat(filepath.Join(repoDir, filepath.FromSlash(dir)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			v = true
		default:
			v = info.Mode()&fs.ModeSymlink != 0
		}
	}
	links[dir] = v
	return v
}

package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// setAfterOpen makes f run between opening a destination and checking it.
func setAfterOpen(t *testing.T, f func(string)) {
	t.Helper()
	orig := afterOpen
	t.Cleanup(func() { afterOpen = orig })
	afterOpen = f
}

func openTestRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// The shared write path checks the file it opened, not an earlier look at
// the path: a link inside the directory is not written through, and a file
// swapped in while the destination was opened is refused.
func TestWriteCIFileChecksTheOpenedFile(t *testing.T) {
	t.Run("a link inside the directory", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, "other"), "kept\n")
		linkTo(t, "other", filepath.Join(dir, "dest"))
		err := writeCIFile(openTestRoot(t, dir), "dest", "new\n", true)
		if !errors.Is(err, errNotOpenedPath) {
			t.Fatalf("got %v, want errNotOpenedPath", err)
		}
		if got := readBytes(t, filepath.Join(dir, "other")); got != "kept\n" {
			t.Errorf("the linked file changed: %q", got)
		}
	})
	t.Run("replaced while opened", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, "dest"), "old\n")
		writeInitTestFile(t, filepath.Join(dir, "swap"), "swapped\n")
		setAfterOpen(t, func(string) {
			if err := os.Rename(filepath.Join(dir, "swap"), filepath.Join(dir, "dest")); err != nil {
				t.Skipf("can't replace an open file here: %v", err)
			}
		})
		err := writeCIFile(openTestRoot(t, dir), "dest", "new\n", true)
		if !errors.Is(err, errNotOpenedPath) {
			t.Fatalf("got %v, want errNotOpenedPath", err)
		}
		if got := readBytes(t, filepath.Join(dir, "dest")); got != "swapped\n" {
			t.Errorf("the file put in place changed: %q", got)
		}
	})
	t.Run("made a link while opened", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, "other"), "kept\n")
		setAfterOpen(t, func(string) {
			if err := os.Remove(filepath.Join(dir, "dest")); err != nil {
				t.Skipf("can't remove an open file here: %v", err)
			}
			linkTo(t, "other", filepath.Join(dir, "dest"))
		})
		err := writeCIFile(openTestRoot(t, dir), "dest", "new\n", false)
		if !errors.Is(err, errNotOpenedPath) {
			t.Fatalf("got %v, want errNotOpenedPath", err)
		}
		if got := readBytes(t, filepath.Join(dir, "other")); got != "kept\n" {
			t.Errorf("the linked file changed: %q", got)
		}
	})
	t.Run("a regular file is written", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, "dest"), "old content\n")
		if err := writeCIFile(openTestRoot(t, dir), "dest", "new\n", true); err != nil {
			t.Fatal(err)
		}
		if got := readBytes(t, filepath.Join(dir, "dest")); got != "new\n" {
			t.Errorf("dest = %q", got)
		}
	})
}

// The .gitignore append checks the opened file too: a .gitignore replaced by
// a link once init looked at it is not appended to.
func TestInitGitignoreAppendChecksTheOpenedFile(t *testing.T) {
	dir := t.TempDir()
	writeInitTestFile(t, filepath.Join(dir, ".gitignore"), "node_modules/\n")
	writeInitTestFile(t, filepath.Join(dir, "other"), "kept\n")
	setAfterOpen(t, func(string) {
		if err := os.Rename(filepath.Join(dir, ".gitignore"), filepath.Join(dir, "moved")); err != nil {
			t.Skipf("can't move an open file here: %v", err)
		}
		linkTo(t, "other", filepath.Join(dir, ".gitignore"))
	})
	err := appendGitignore(dir)
	if !errors.Is(err, errNotOpenedPath) {
		t.Fatalf("got %v, want errNotOpenedPath", err)
	}
	if got := readBytes(t, filepath.Join(dir, "other")); got != "kept\n" {
		t.Errorf("the linked file changed: %q", got)
	}
	if got := readBytes(t, filepath.Join(dir, "moved")); got != "node_modules/\n" {
		t.Errorf("the opened file changed: %q", got)
	}
}

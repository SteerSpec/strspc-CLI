package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// A symbolic link is a link whatever readlink says; an irregular entry is
// one only when readlink reads a target (a Windows junction), so a cloud
// drive's placeholder is not; a directory, a regular file and other special
// files never are.
func TestIsLinkEntry(t *testing.T) {
	reads := func(string) (string, error) { return `C:\target`, nil }
	fails := func(string) (string, error) { return "", errors.New("not a reparse point") }
	for _, tt := range []struct {
		mode     fs.FileMode
		readlink func(string) (string, error)
		want     bool
	}{
		{0, reads, false},
		{fs.ModeDir, reads, false},
		{fs.ModeSymlink, fails, true},
		{fs.ModeSymlink | 0o777, reads, true},
		{fs.ModeIrregular, reads, true},
		{fs.ModeDir | fs.ModeIrregular, reads, true},
		{fs.ModeIrregular, fails, false},
		{fs.ModeNamedPipe, reads, false},
		{fs.ModeDevice | fs.ModeCharDevice, reads, false},
	} {
		if got := isLinkEntry("x", tt.mode, tt.readlink); got != tt.want {
			t.Errorf("isLinkEntry(%v) = %v, want %v", tt.mode, got, tt.want)
		}
	}
}

// openOnlyFS is a filesystem that can only open files: it can't read links.
type openOnlyFS struct{ inner fs.FS }

func (f openOnlyFS) Open(name string) (fs.File, error) { return f.inner.Open(name) }

// An irregular entry in the cache that isn't a link passes when the
// filesystem can say so, and is refused when it can't (fail closed).
func TestCheckTreeNoLinksIrregularEntries(t *testing.T) {
	files := fstest.MapFS{
		"cache/a/placeholder.json": {Mode: fs.ModeIrregular},
		"cache/a/E.json":           {Data: []byte("{}")},
	}
	// fstest.MapFS reads links, and an irregular entry in it has no target.
	if err := checkTreeNoLinks(typelessFS{files}, "cache"); err != nil {
		t.Errorf("an irregular entry that isn't a link: %v", err)
	}
	err := checkTreeNoLinks(openOnlyFS{files}, "cache")
	if err == nil || !strings.Contains(err.Error(), "placeholder.json") {
		t.Errorf("got %v, want the irregular entry refused where links can't be read", err)
	}
}

// The checks report the errors they meet rather than passing over them.
func TestGuardedWriteErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	writeInitTestFile(t, file, "x")
	t.Run("checkProjectCache, project is a file", func(t *testing.T) {
		if err := checkProjectCache(file); err == nil {
			t.Error("accepted a file as the project")
		}
	})
	t.Run("checkEvalCache, project is a file", func(t *testing.T) {
		if err := checkEvalCache(file); err == nil {
			t.Error("accepted a file as the project")
		}
	})
	t.Run("writeBelowDir under a file", func(t *testing.T) {
		if err := writeBelowDir(filepath.Join(file, "out"), "f.txt", []byte("x"), "f"); err == nil {
			t.Error("created a directory under a file")
		}
	})
	t.Run("makeSchemaDir in a missing realm", func(t *testing.T) {
		if err := makeSchemaDir(filepath.Join(t.TempDir(), "missing")); err == nil {
			t.Error("made _schema/ in a missing realm")
		}
	})
	t.Run("makeSchemaDir, _schema is a link", func(t *testing.T) {
		dir := t.TempDir()
		linkTo(t, t.TempDir(), filepath.Join(dir, "_schema"))
		if err := makeSchemaDir(dir); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Errorf("got %v, want a refusal", err)
		}
	})
	t.Run("writeBelow, a directory on the way is a file", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, "a"), "x")
		if err := writeBelow(openTestRoot(t, dir), filepath.Join("a", "b", "f.txt"), []byte("x"), "f"); err == nil {
			t.Error("wrote below a file")
		}
	})
	t.Run("replaceFileBelow, missing base", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "missing")
		if err := replaceFileBelow(base, filepath.Join(base, "E.json"), []byte("x"), "entity file"); err == nil {
			t.Error("wrote in a missing base")
		}
	})
	t.Run("openedIsPath, a directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
			t.Fatal(err)
		}
		root := openTestRoot(t, dir)
		f, err := root.Open("d")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := openedIsPath(root, "d", f); !errors.Is(err, errNotRegularWorkflow) {
			t.Errorf("got %v, want errNotRegularWorkflow", err)
		}
	})
	t.Run("openedIsPath, the path is gone", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, "f"), "x")
		root := openTestRoot(t, dir)
		f, err := root.Open("f")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		setAfterOpen(t, func(string) {
			if err := os.Remove(filepath.Join(dir, "f")); err != nil {
				t.Skipf("can't remove an open file here: %v", err)
			}
		})
		if err := openedIsPath(root, "f", f); err == nil {
			t.Error("accepted a path that no longer names the file")
		}
	})
	t.Run("init into a file", func(t *testing.T) {
		if err := writeInitFiles(filepath.Join(file, "project"), defaultEvalProvider, false); err == nil {
			t.Error("wrote below a file")
		}
	})
	t.Run("realm rehash, linked realm.json", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		writeRealmManifest(t, other, "dev.other")
		linkTo(t, filepath.Join(other, "realm.json"), filepath.Join(dir, "realm.json"))
		before := readBytes(t, filepath.Join(other, "realm.json"))
		_, _, _ = executeSplit("realm", "rehash", "--dir", dir)
		if got := readBytes(t, filepath.Join(other, "realm.json")); got != before {
			t.Error("the linked realm.json changed")
		}
	})
	t.Run("checkTreeNoLinks, start is a file", func(t *testing.T) {
		if err := checkTreeNoLinks(os.DirFS(filepath.Dir(file)), "file"); err != nil {
			t.Errorf("a single regular file: %v", err)
		}
	})
}

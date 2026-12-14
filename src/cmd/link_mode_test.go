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

// A symbolic link is a link; a directory, a regular file and other special
// files are not; an irregular entry is one unless its reparse tag says it is
// a placeholder, and an irregular entry whose tag can't be read (no path, or
// a system with no reparse tags) is one too.
func TestIsLinkEntry(t *testing.T) {
	for mode, want := range map[fs.FileMode]bool{
		0:                                 false,
		fs.ModeDir:                        false,
		fs.ModeSymlink:                    true,
		fs.ModeSymlink | 0o777:            true,
		fs.ModeIrregular:                  true,
		fs.ModeDir | fs.ModeIrregular:     true,
		fs.ModeNamedPipe:                  false,
		fs.ModeDevice | fs.ModeCharDevice: false,
	} {
		if got := isLinkEntry("", mode); got != want {
			t.Errorf("isLinkEntry(%v) = %v, want %v", mode, got, want)
		}
	}
	if !isLinkEntry(filepath.Join(t.TempDir(), "missing"), fs.ModeIrregular) {
		t.Error("an irregular entry whose tag can't be read passed")
	}
}

// Every reparse tag counts as a link but the cloud-file placeholders; a name
// surrogate always does.
func TestReparseTagIsLink(t *testing.T) {
	for tag, want := range map[uint32]bool{
		0xA000000C: true,  // IO_REPARSE_TAG_SYMLINK
		0xA0000003: true,  // IO_REPARSE_TAG_MOUNT_POINT
		0xA000001B: true,  // IO_REPARSE_TAG_APPEXECLINK
		0x80000017: true,  // IO_REPARSE_TAG_WOF, not a placeholder
		0x8000001B: true,  // an unknown tag
		0:          true,  // no tag
		0x9000001A: false, // IO_REPARSE_TAG_CLOUD
		0x9000101A: false, // IO_REPARSE_TAG_CLOUD_1
		0x9000F01A: false, // IO_REPARSE_TAG_CLOUD_F
		0x80000015: false, // IO_REPARSE_TAG_FILE_PLACEHOLDER
		0xB000001A: true,  // the cloud tag with the name-surrogate bit
	} {
		if got := reparseTagIsLink(tag); got != want {
			t.Errorf("reparseTagIsLink(%#x) = %v, want %v", tag, got, want)
		}
	}
}

// An irregular entry in a tree with no path on disk can't have its tag
// read, so it is refused (fail closed).
func TestCheckTreeNoLinksIrregularEntries(t *testing.T) {
	files := fstest.MapFS{
		"cache/a/placeholder.json": {Mode: fs.ModeIrregular},
		"cache/a/E.json":           {Data: []byte("{}")},
	}
	err := checkTreeNoLinks(typelessFS{files}, "", "cache")
	if err == nil || !strings.Contains(err.Error(), "placeholder.json") {
		t.Errorf("got %v, want the irregular entry refused", err)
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
		if err := checkTreeNoLinks(os.DirFS(filepath.Dir(file)), filepath.Dir(file), "file"); err != nil {
			t.Errorf("a single regular file: %v", err)
		}
	})
}

package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// junctionTo makes path a directory junction to target with makeJunction,
// through the reparse point API and no shell, creating path's parent first.
// It never skips: a junction that can't be made fails the test, in CI too.
func junctionTo(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		t.Fatal(err)
	}
	makeJunction(t, path, abs)
	if fi, err := os.Lstat(path); err != nil || !isLinkEntry(path, fi.Mode()) {
		t.Fatalf("%s isn't reported as a junction: %v %v", path, fi, err)
	}
	if tag, err := readReparseTag(path); err != nil || tag != 0xA0000003 {
		t.Fatalf("reparse tag of %s = %#x, %v; want IO_REPARSE_TAG_MOUNT_POINT", path, tag, err)
	}
}

// A junction below the directory given is refused like a symbolic link, by
// every write that checks the way: writeBelow, replaceFileBelow,
// checkProjectCache and checkEvalCache. What it points at is left alone.
func TestWritesRefuseAJunction(t *testing.T) {
	t.Run("writeBelow", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		junctionTo(t, other, filepath.Join(dir, "sub"))
		if err := writeBelow(openTestRoot(t, dir), filepath.Join("sub", "f.txt"), []byte("new\n"), "f"); err == nil {
			t.Fatal("wrote through a junction")
		}
		if entries, _ := os.ReadDir(other); len(entries) != 0 {
			t.Errorf("wrote into the junction's target: %v", entries)
		}
	})
	t.Run("replaceFileBelow", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		junctionTo(t, other, filepath.Join(dir, "sub"))
		if err := replaceFileBelow(dir, filepath.Join(dir, "sub", "E.json"), []byte("new\n"), "entity file"); err == nil {
			t.Fatal("wrote through a junction")
		}
		if entries, _ := os.ReadDir(other); len(entries) != 0 {
			t.Errorf("wrote into the junction's target: %v", entries)
		}
	})
	t.Run("checkProjectCache", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		junctionTo(t, other, filepath.Join(dir, ".strspc", "cache"))
		if err := checkProjectCache(dir); err == nil {
			t.Error("accepted a junction at .strspc/cache")
		}
	})
	t.Run("checkProjectCache, inside the cache", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		junctionTo(t, other, filepath.Join(dir, ".strspc", "cache", "github"))
		if err := checkProjectCache(dir); err == nil {
			t.Error("accepted a junction inside the cache")
		}
	})
	t.Run("checkEvalCache", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		junctionTo(t, other, filepath.Join(dir, ".strspc"))
		if err := checkEvalCache(dir); err == nil {
			t.Error("accepted a junction at .strspc")
		}
	})
}

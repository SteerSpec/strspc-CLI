package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// junctionTo makes path a directory junction to target, or skips t when the
// system can't make one.
func junctionTo(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
		t.Skipf("can't make a junction here: %v: %s", err, out)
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

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// writeBelow replaces a regular file, creates missing directories inside the
// root, and refuses a link anywhere below the root, leaving its target alone.
func TestWriteBelowStaysOnRealFiles(t *testing.T) {
	t.Run("replaces a regular file", func(t *testing.T) {
		dir := t.TempDir()
		writeInitTestFile(t, filepath.Join(dir, "a", "f.txt"), "old\n")
		if err := writeBelow(openTestRoot(t, dir), filepath.Join("a", "f.txt"), []byte("new\n"), "f"); err != nil {
			t.Fatal(err)
		}
		if got := readBytes(t, filepath.Join(dir, "a", "f.txt")); got != "new\n" {
			t.Errorf("f.txt = %q", got)
		}
	})
	t.Run("creates directories", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeBelowDir(filepath.Join(dir, "out"), filepath.Join("x", "y", "f.txt"), []byte("new\n"), "f"); err != nil {
			t.Fatal(err)
		}
		if got := readBytes(t, filepath.Join(dir, "out", "x", "y", "f.txt")); got != "new\n" {
			t.Errorf("f.txt = %q", got)
		}
	})
	for name, setup := range map[string]func(t *testing.T, dir, other string) string{
		"the file is a link": func(t *testing.T, dir, other string) string {
			linkTo(t, filepath.Join(other, "kept.txt"), filepath.Join(dir, "f.txt"))
			return "f.txt"
		},
		"a directory on the way is a link": func(t *testing.T, dir, other string) string {
			linkTo(t, other, filepath.Join(dir, "sub"))
			return filepath.Join("sub", "kept.txt")
		},
		"a link to a file inside the directory": func(t *testing.T, dir, _ string) string {
			writeInitTestFile(t, filepath.Join(dir, "inside.txt"), "kept\n")
			linkTo(t, "inside.txt", filepath.Join(dir, "f.txt"))
			return "f.txt"
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, other := t.TempDir(), t.TempDir()
			writeInitTestFile(t, filepath.Join(other, "kept.txt"), "kept\n")
			rel := setup(t, dir, other)
			err := writeBelow(openTestRoot(t, dir), rel, []byte("new\n"), "f")
			if err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("got %v, want a refusal", err)
			}
			if got := readBytes(t, filepath.Join(other, "kept.txt")); got != "kept\n" {
				t.Errorf("the linked file changed: %q", got)
			}
			if inside := filepath.Join(dir, "inside.txt"); fileExists(inside) {
				if got := readBytes(t, inside); got != "kept\n" {
					t.Errorf("the linked file inside changed: %q", got)
				}
			}
		})
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// render --output writes its files as init and ci init do: it replaces its
// own regular output, and writes through no link below the output directory.
func TestRenderOutputStaysOnRealFiles(t *testing.T) {
	t.Run("replaces its own output", func(t *testing.T) {
		out := t.TempDir()
		writeInitTestFile(t, filepath.Join(out, "basic.md"), "old\n")
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "render", "testdata/basic.json", "-o", out); err != nil {
			t.Fatal(err)
		}
		if got := readBytes(t, filepath.Join(out, "basic.md")); got == "old\n" {
			t.Error("basic.md not replaced")
		}
	})
	for _, args := range [][]string{{}, {"--json"}} {
		t.Run("a linked output file "+strings.Join(args, ""), func(t *testing.T) {
			out, other := t.TempDir(), t.TempDir()
			writeInitTestFile(t, filepath.Join(other, "kept"), "kept\n")
			ext := ".md"
			if len(args) > 0 {
				ext = ".json"
			}
			linkTo(t, filepath.Join(other, "kept"), filepath.Join(out, "basic"+ext))
			_, err := testutil.ExecuteCommand(NewRootCmd(), append([]string{"render", "testdata/basic.json", "-o", out}, args...)...)
			if err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("got %v, want a refusal", err)
			}
			if got := readBytes(t, filepath.Join(other, "kept")); got != "kept\n" {
				t.Errorf("the linked file changed: %q", got)
			}
		})
	}
	t.Run("a linked directory in the output tree", func(t *testing.T) {
		in := renderTree(t, map[string]string{"sub/": "/"})
		copyEntity(t, filepath.Join(in, "sub"))
		out, other := t.TempDir(), t.TempDir()
		linkTo(t, other, filepath.Join(out, "sub"))
		_, err := testutil.ExecuteCommand(NewRootCmd(), "render", in, "-o", out)
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("got %v, want a refusal", err)
		}
		if entries, _ := os.ReadDir(other); len(entries) != 0 {
			t.Errorf("wrote into the linked directory: %v", entries)
		}
	})
}

// realm init and realm add-subrealm write _schema/ below the directory they
// are given, never through a link.
func TestRealmSchemaDirStaysOnRealFiles(t *testing.T) {
	setupSchemaServer(t)
	t.Run("realm init, _schema is a link", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		linkTo(t, other, filepath.Join(dir, "_schema"))
		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", dir, "--id", "dev.test.spec", "--core-version", "1.0.0")
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("got %v, want a refusal", err)
		}
		if entries, _ := os.ReadDir(other); len(entries) != 0 {
			t.Errorf("wrote into the linked directory: %v", entries)
		}
	})
	t.Run("realm init, a schema file is a link", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		writeInitTestFile(t, filepath.Join(other, "kept"), "kept\n")
		linkTo(t, filepath.Join(other, "kept"), filepath.Join(dir, "_schema", "entity.v1.schema.json"))
		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", dir, "--id", "dev.test.spec", "--core-version", "1.0.0")
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("got %v, want a refusal", err)
		}
		if got := readBytes(t, filepath.Join(other, "kept")); got != "kept\n" {
			t.Errorf("the linked file changed: %q", got)
		}
	})
	t.Run("realm add-subrealm, _schema is a link", func(t *testing.T) {
		parentDir := makeParentRealm(t, "com.test.parent", nil)
		child, other := filepath.Join(t.TempDir(), "child"), t.TempDir()
		linkTo(t, other, filepath.Join(child, "_schema"))
		err := runAddSubrealm(t, parentDir, child)
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("got %v, want a refusal", err)
		}
		if entries, _ := os.ReadDir(other); len(entries) != 0 {
			t.Errorf("wrote into the linked directory: %v", entries)
		}
	})
}

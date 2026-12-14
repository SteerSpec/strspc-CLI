package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
)

// The authoring writes are rooted at the directory the command was given: a
// directory between it and the file that is a link is refused, and what it
// points at is left alone. A link at the file itself is replaced, never
// written through.
func TestAuthoringWritesStayBelowTheGivenDirectory(t *testing.T) {
	t.Run("a linked entity directory", func(t *testing.T) {
		base, other := t.TempDir(), t.TempDir()
		writeInitTestFile(t, filepath.Join(other, "E.json"), "kept\n")
		linkTo(t, other, filepath.Join(base, "sub"))
		err := replaceFileBelow(base, filepath.Join(base, "sub", "E.json"), []byte("new\n"), "entity file")
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("got %v, want a refusal", err)
		}
		if got := readBytes(t, filepath.Join(other, "E.json")); got != "kept\n" {
			t.Errorf("the file outside changed: %q", got)
		}
	})
	t.Run("a linked sub-realm directory, through an entity edit", func(t *testing.T) {
		base, other := t.TempDir(), t.TempDir()
		writeInheritEntity(t, other, "SUB", "", inheritRule{id: "SUB-001", state: "D"})
		before := readBytes(t, filepath.Join(other, "SUB.json"))
		linkTo(t, other, filepath.Join(base, "web"))
		target := entityTarget{path: filepath.Join(base, "web", "SUB.json"), base: base}
		err := modifyEntity(t.Context(), target, func(*entity.File) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("got %v, want a refusal of the linked directory", err)
		}
		if got := readBytes(t, filepath.Join(other, "SUB.json")); got != before {
			t.Error("the entity file outside changed")
		}
	})
	t.Run("rehash --all over a linked directory", func(t *testing.T) {
		base, other := t.TempDir(), t.TempDir()
		writeInheritEntity(t, base, "TOP", "", inheritRule{id: "TOP-001", state: "D"})
		writeInheritEntity(t, other, "OUT", "", inheritRule{id: "OUT-001", state: "D"})
		before := readBytes(t, filepath.Join(other, "OUT.json"))
		linkTo(t, other, filepath.Join(base, "sub"))
		_, _ = testutil.ExecuteCommand(NewRootCmd(), "entity", "rehash", "--all", "--dir", base)
		if got := readBytes(t, filepath.Join(other, "OUT.json")); got != before {
			t.Error("the entity file outside changed")
		}
	})
	t.Run("a link at the file is replaced, not written through", func(t *testing.T) {
		base, other := t.TempDir(), t.TempDir()
		writeInitTestFile(t, filepath.Join(other, "kept"), "kept\n")
		linkTo(t, filepath.Join(other, "kept"), filepath.Join(base, "E.json"))
		if err := replaceFileBelow(base, filepath.Join(base, "E.json"), []byte("new\n"), "entity file"); err != nil {
			t.Fatal(err)
		}
		if got := readBytes(t, filepath.Join(other, "kept")); got != "kept\n" {
			t.Errorf("the linked file changed: %q", got)
		}
		if got := readBytes(t, filepath.Join(base, "E.json")); got != "new\n" {
			t.Errorf("E.json = %q", got)
		}
	})
	t.Run("a path outside the base is refused", func(t *testing.T) {
		base := t.TempDir()
		err := replaceFileBelow(base, filepath.Join(t.TempDir(), "E.json"), []byte("new\n"), "entity file")
		if err == nil || !strings.Contains(err.Error(), "is not below") {
			t.Errorf("got %v, want a refusal", err)
		}
	})
}

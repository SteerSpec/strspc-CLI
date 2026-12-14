package cmd

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// typelessFS lists its entries with an unknown type, as some filesystems
// do, leaving only Info to tell what they are.
type typelessFS struct{ fstest.MapFS }

type typelessEntry struct{ fs.DirEntry }

func (typelessEntry) Type() fs.FileMode { return 0 }

func (f typelessFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := f.MapFS.ReadDir(name)
	for i := range entries {
		entries[i] = typelessEntry{entries[i]}
	}
	return entries, err
}

// checkTreeNoLinks judges each entry by its Info, so a link a directory
// listing doesn't type is still refused.
func TestCheckTreeNoLinksReadsInfo(t *testing.T) {
	fsys := typelessFS{fstest.MapFS{
		"cache/github/acme/E.json": {Data: []byte("{}")},
		"cache/github/other":       {Mode: fs.ModeSymlink},
	}}
	err := checkTreeNoLinks(fsys, "", "cache")
	if err == nil || !strings.Contains(err.Error(), "cache/github/other") {
		t.Errorf("got %v, want the untyped link refused", err)
	}
	if err := checkTreeNoLinks(typelessFS{fstest.MapFS{"cache/a/E.json": {Data: []byte("{}")}}}, "", "cache"); err != nil {
		t.Errorf("a tree of real entries: %v", err)
	}
	if err := checkTreeNoLinks(fstest.MapFS{}, "", "cache"); err != nil {
		t.Errorf("no tree: %v", err)
	}
}

// physicalPath resolves links, and for a path not created yet resolves its
// nearest existing parent.
func TestPhysicalPath(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	linkTo(t, target, link)
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	for in, out := range map[string]string{
		link:                                want,
		filepath.Join(link, "a", "b"):       filepath.Join(want, "a", "b"),
		filepath.Join(target, "new", "dir"): filepath.Join(want, "new", "dir"),
	} {
		got, err := physicalPath(in)
		if err != nil || got != out {
			t.Errorf("physicalPath(%s) = %q, %v; want %q", in, got, err, out)
		}
	}
}

// render --json refuses an output directory that is, or lies below, the
// input directory once links are resolved, and leaves the input files alone.
func TestRenderJSONOutputOutsideTheInput(t *testing.T) {
	for name, out := range map[string]func(t *testing.T, in string) string{
		"a link to the input": func(t *testing.T, in string) string {
			out := filepath.Join(t.TempDir(), "out")
			linkTo(t, in, out)
			return out
		},
		"below a link to the input": func(t *testing.T, in string) string {
			link := filepath.Join(t.TempDir(), "in")
			linkTo(t, in, link)
			return filepath.Join(link, "new", "out")
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := renderTree(t, nil)
			before := readBytes(t, filepath.Join(in, "basic.json"))
			_, err := testutil.ExecuteCommand(NewRootCmd(), "render", in, "--json", "-o", out(t, in))
			if err == nil || !strings.Contains(err.Error(), "must not be inside input directory") {
				t.Fatalf("got %v, want a refusal", err)
			}
			if got := readBytes(t, filepath.Join(in, "basic.json")); got != before {
				t.Error("an input file changed")
			}
		})
	}
	t.Run("a new directory elsewhere", func(t *testing.T) {
		in := renderTree(t, nil)
		out := filepath.Join(t.TempDir(), "new", "out")
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "render", in, "--json", "-o", out); err != nil {
			t.Fatal(err)
		}
		readBytes(t, filepath.Join(out, "basic.json"))
	})
}

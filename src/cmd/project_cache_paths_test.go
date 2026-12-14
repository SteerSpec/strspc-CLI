package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// cacheProject writes a project whose only source is a github:// one, and
// returns it.
func cacheProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeRawCheckConfig(t, dir, "rules:\n  - source: github://acme/rules@v1.0.0/rules\n    scope: global\nevaluator:\n  provider: null\n")
	return dir
}

// check and sync hand .strspc/cache to the fetcher only when no link is on
// the way to it or inside it; what a link points at is left alone.
func TestProjectCacheStaysInTheProject(t *testing.T) {
	cases := map[string]func(t *testing.T, dir, other string){
		".strspc/cache is a link": func(t *testing.T, dir, other string) {
			linkTo(t, other, filepath.Join(dir, ".strspc", "cache"))
		},
		"a directory inside the cache is a link": func(t *testing.T, dir, other string) {
			if err := os.MkdirAll(filepath.Join(dir, ".strspc", "cache", "github"), 0o755); err != nil {
				t.Fatal(err)
			}
			linkTo(t, other, filepath.Join(dir, ".strspc", "cache", "github", "acme"))
		},
	}
	for name, setup := range cases {
		for _, command := range [][]string{{"check", "--static-only"}, {"sync"}} {
			t.Run(name+" "+command[0], func(t *testing.T) {
				dir, other := cacheProject(t), t.TempDir()
				setup(t, dir, other)
				t.Chdir(dir)
				_, err := testutil.ExecuteCommand(NewRootCmd(), command...)
				if err == nil || !strings.Contains(err.Error(), "symlink") {
					t.Fatalf("got %v, want a refusal", err)
				}
				if entries, _ := os.ReadDir(other); len(entries) != 0 {
					t.Errorf("wrote into the linked directory: %v", entries)
				}
			})
		}
	}
	t.Run("no cache yet", func(t *testing.T) {
		if err := checkProjectCache(cacheProject(t)); err != nil {
			t.Error(err)
		}
	})
	t.Run("a real cache", func(t *testing.T) {
		dir := cacheProject(t)
		writeInitTestFile(t, filepath.Join(dir, ".strspc", "cache", "github", "acme", "rules", "v1.0.0", "x", "E.json"), "{}\n")
		if err := checkProjectCache(dir); err != nil {
			t.Error(err)
		}
	})
}

// check opens .strspc/cache.db only when it, and the files the evaluation
// cache keeps next to it, aren't links: otherwise it goes on without the
// cache, and the linked file is left alone.
func TestEvalCacheStaysInTheProject(t *testing.T) {
	for _, name := range []string{"cache.db", "cache.db.recover.tmp"} {
		t.Run(name, func(t *testing.T) {
			dir, other := t.TempDir(), t.TempDir()
			writeInitTestFile(t, filepath.Join(other, "kept"), "kept\n")
			linkTo(t, filepath.Join(other, "kept"), filepath.Join(dir, ".strspc", name))
			var errOut bytes.Buffer
			r := &checkRun{cwd: dir, errOut: &errOut}
			store, closeStore := r.openEvalCache(t.Context())
			if store != nil {
				closeStore()
				t.Fatal("opened the cache through a link")
			}
			testutil.AssertContains(t, errOut.String(), "symlink")
			if got := readBytes(t, filepath.Join(other, "kept")); got != "kept\n" {
				t.Errorf("the linked file changed: %q", got)
			}
		})
	}
	t.Run("a regular cache opens", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".strspc"), 0o755); err != nil {
			t.Fatal(err)
		}
		r := &checkRun{cwd: dir, errOut: &bytes.Buffer{}}
		store, closeStore := r.openEvalCache(t.Context())
		if store == nil {
			t.Fatal("cache not opened")
		}
		closeStore()
	})
}

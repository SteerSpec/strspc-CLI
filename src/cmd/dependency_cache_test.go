package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// libTarball is the GitHub tarball of acme/lib: the realm dev.lib at rules/,
// with LIB-001.
func libTarball(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := map[string]string{
		"acme-lib-abc123/rules/realm.json": `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}, "dependencies": []}`,
		"acme-lib-abc123/rules/LIB.json":   inheritEntityJSON("LIB", "", "", inheritRule{id: "LIB-001", state: "P"}),
	}
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// dependentProject writes a new project whose realm dev.app depends on
// github://acme/lib@<ref>/rules and cites LIB-001 in SPEC.md.
func dependentProject(t *testing.T, ref string) string {
	t.Helper()
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules")
	writeRealmManifest(t, rules, "dev.app", `{"realm_id": "dev.lib", "version": "1.0.0", "source": "github://acme/lib@`+ref+`/rules"}`)
	writeInheritEntity(t, rules, "APP", "", inheritRule{id: "APP-001", state: "P"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: null\n")
	writeRefsFile(t, dir, "SPEC.md", "See dev.lib:LIB-001.\n")
	return dir
}

// tarballServer serves acme/lib's tarball at any ref, and counts the
// requests; it is closed with the test.
func tarballServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	tarball := libTarball(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !strings.HasPrefix(r.URL.Path, "/repos/acme/lib/tarball/") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(tarball)
	}))
	t.Cleanup(srv.Close)
	orig := remoteBaseURL
	t.Cleanup(func() { remoteBaseURL = orig })
	remoteBaseURL = srv.URL
	cache := t.TempDir()
	origCache := userCacheDir
	t.Cleanup(func() { userCacheDir = origCache })
	userCacheDir = func() (string, error) { return cache, nil }
	return srv, &requests
}

// A dependency pinned to a release or a commit, fetched once, is read from
// the user cache by check and refs in a new project afterwards, with no
// network.
func TestPinnedDependencyServedFromTheUserCache(t *testing.T) {
	for _, ref := range []string{"v1.0.0", "0123456789abcdef0123456789abcdef01234567"} {
		t.Run(ref, func(t *testing.T) {
			srv, requests := tarballServer(t)
			t.Chdir(dependentProject(t, ref))
			if out, err := testutil.ExecuteCommand(NewRootCmd(), "check", "--static-only"); err != nil {
				t.Fatalf("online: %v\n%s", err, out)
			}
			if requests.Load() != 1 {
				t.Fatalf("%d request(s) online, want 1", requests.Load())
			}
			srv.Close() // offline from here on

			for _, command := range [][]string{{"check", "--static-only"}, {"refs", "SPEC.md"}} {
				t.Chdir(dependentProject(t, ref))
				out, err := testutil.ExecuteCommand(NewRootCmd(), command...)
				if err != nil {
					t.Fatalf("%s offline, in a new project: %v\n%s", command[0], err, out)
				}
				testutil.AssertNotContains(t, out, "RR012")
			}
		})
	}
}

// A ref that moves, a branch, is fetched again in a new project: only a
// pinned ref is kept in the user cache.
func TestBranchDependencyNotKeptInTheUserCache(t *testing.T) {
	_, requests := tarballServer(t)
	for range 2 {
		t.Chdir(dependentProject(t, "main"))
		if out, err := testutil.ExecuteCommand(NewRootCmd(), "check", "--static-only"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if requests.Load() != 2 {
		t.Errorf("%d request(s), want one per project for a branch", requests.Load())
	}
}

// A cached tarball reached through a link is not read; the tarball is
// fetched instead.
func TestUserCacheTarballReadOnlyFromRealFiles(t *testing.T) {
	_, requests := tarballServer(t)
	base, _ := userCacheDir()
	other := t.TempDir()
	writeInitTestFile(t, filepath.Join(other, "v1.0.0.tar.gz"), "not a tarball")
	host := hostSegment(strings.TrimPrefix(remoteBaseURL, "http://"))
	if err := os.MkdirAll(filepath.Join(base, "strspc", "tarballs", host, "acme"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkTo(t, other, filepath.Join(base, "strspc", "tarballs", host, "acme", "lib"))
	t.Chdir(dependentProject(t, "v1.0.0"))
	if out, err := testutil.ExecuteCommand(NewRootCmd(), "check", "--static-only"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if requests.Load() != 1 {
		t.Errorf("%d request(s), want the tarball fetched", requests.Load())
	}
	if got := readBytes(t, filepath.Join(other, "v1.0.0.tar.gz")); got != "not a tarball" {
		t.Error("wrote through the linked directory")
	}
}

func TestPinnedRef(t *testing.T) {
	for ref, want := range map[string]bool{
		"v1.0.0":      true,
		"v1.2.3-rc.1": true,
		"abc1234":     true,
		"latest":      false,
		"main":        false,
		"v1":          false,
	} {
		if got := pinnedRef(ref); got != want {
			t.Errorf("pinnedRef(%q) = %v, want %v", ref, got, want)
		}
	}
}

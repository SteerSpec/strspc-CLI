package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// gzipTar returns a gzip tar stream holding one file, name, with body.
func gzipTar(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tw, body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// getTarball asks cache for acme/lib's tarball at ref from srv, and returns
// the body it serves.
func getTarball(t *testing.T, cache *tarballCache, srv *httptest.Server, ref string) ([]byte, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/repos/acme/lib/tarball/"+ref, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := cache.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// cachedTarball is where cache keeps acme/lib's tarball at ref from srv.
func cachedTarball(cache *tarballCache, srv *httptest.Server, ref string) string {
	return filepath.Join(cache.base, "strspc", "tarballs", hostSegment(strings.TrimPrefix(srv.URL, "http://")), "acme", "lib", ref+".tar.gz")
}

func TestSafeScheme(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://codeload.github.com/x": true,
		"http://127.0.0.1:8080/x":       true,
		"http://[::1]/x":                true,
		"http://localhost/x":            true,
		"http://example.com/x":          false,
		"ftp://127.0.0.1/x":             false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := safeScheme(&http.Request{URL: u}); got != want {
			t.Errorf("safeScheme(%s) = %v, want %v", raw, got, want)
		}
	}
}

// The cache follows GitHub's redirect to codeload, refuses one to plain http
// elsewhere, and passes a failed or other request through untouched.
func TestTarballCacheRoundTrip(t *testing.T) {
	body := gzipTar(t, "acme-lib/rules/x.json", "{}")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/lib/tarball/v1.0.0":
			http.Redirect(w, r, "/codeload/acme/lib/v1.0.0", http.StatusFound)
		case "/codeload/acme/lib/v1.0.0":
			_, _ = w.Write(body)
		case "/repos/acme/lib/tarball/v2.0.0":
			http.Redirect(w, r, "http://example.com/x", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	cache := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}

	got, err := getTarball(t, cache, srv, "v1.0.0")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("redirected tarball: %v", err)
	}
	if _, err := getTarball(t, cache, srv, "v2.0.0"); err == nil || !strings.Contains(err.Error(), "refusing redirect") {
		t.Errorf("got %v, want the plain-http redirect refused", err)
	}
	if _, err := getTarball(t, cache, srv, "v3.0.0"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("got %v, want the 404 passed through", err)
	}
	srv.Close()
	if got, err := getTarball(t, cache, srv, "v1.0.0"); err != nil || !bytes.Equal(got, body) {
		t.Errorf("served again offline: %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/repos/acme/lib/releases/latest", http.NoBody)
	if _, err := cache.RoundTrip(req); err == nil {
		t.Error("another request was answered from the cache")
	}
}

// Each API host keeps its own tarballs: two servers serving different
// content for the same owner, repo and ref each get theirs.
func TestTarballCacheKeyedByHost(t *testing.T) {
	serve := func(body []byte) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(body)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	oneBody, twoBody := gzipTar(t, "a/x", "one"), gzipTar(t, "a/x", "two")
	one, two := serve(oneBody), serve(twoBody)
	cache := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
	for _, round := range []int{1, 2} {
		for srv, want := range map[*httptest.Server][]byte{one: oneBody, two: twoBody} {
			got, err := getTarball(t, cache, srv, "v1.0.0")
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("round %d, %s: %v, wrong body", round, srv.URL, err)
			}
		}
	}
}

// A tarball over maxCachedTarball is refused and not kept.
func TestTarballCacheOversized(t *testing.T) {
	body := gzipTar(t, "a/x", strings.Repeat("x", 4096))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(srv.Close)
	orig := maxCachedTarball
	t.Cleanup(func() { maxCachedTarball = orig })
	maxCachedTarball = int64(len(body) - 1)
	cache := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
	if _, err := getTarball(t, cache, srv, "v1.0.0"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("got %v, want the oversized tarball refused", err)
	}
	if _, err := os.Stat(cachedTarball(cache, srv, "v1.0.0")); err == nil {
		t.Error("the oversized tarball was kept")
	}
}

// A truncated download, or a 200 that isn't a gzip tar stream, is refused
// and not kept, so the next request fetches it again; a kept entry that no
// longer reads to its end is dropped and fetched again too.
func TestTarballCacheKeepsOnlyCompleteTarballs(t *testing.T) {
	full := gzipTar(t, "a/x", strings.Repeat("y", 2048))
	var served atomic.Int32
	responses := [][]byte{full[:len(full)/2], []byte("<html>sign in</html>"), full, full}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := served.Add(1)
		_, _ = w.Write(responses[min(int(n), len(responses))-1])
	}))
	t.Cleanup(srv.Close)
	cache := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
	kept := cachedTarball(cache, srv, "v1.0.0")

	for _, what := range []string{"truncated", "not gzip"} {
		if _, err := getTarball(t, cache, srv, "v1.0.0"); err == nil || !strings.Contains(err.Error(), "incomplete") {
			t.Errorf("%s: got %v, want it refused", what, err)
		}
		if _, err := os.Stat(kept); err == nil {
			t.Errorf("%s: kept", what)
		}
	}
	if got, err := getTarball(t, cache, srv, "v1.0.0"); err != nil || !bytes.Equal(got, full) {
		t.Fatalf("fetched again: %v", err)
	}
	if served.Load() != 3 {
		t.Errorf("%d request(s), want 3", served.Load())
	}

	if err := os.WriteFile(kept, full[:10], 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := getTarball(t, cache, srv, "v1.0.0"); err != nil || !bytes.Equal(got, full) {
		t.Fatalf("a damaged entry: %v", err)
	}
	if served.Load() != 4 {
		t.Errorf("%d request(s), want the damaged entry fetched again", served.Load())
	}
}

// When the cache can't take the tarball, the response is used uncached; an
// entry that isn't a regular file is a miss.
func TestTarballCacheUnusable(t *testing.T) {
	body := gzipTar(t, "a/x", "z")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(srv.Close)

	file := filepath.Join(t.TempDir(), "file")
	writeInitTestFile(t, file, "x")
	cache := &tarballCache{base: file, next: http.DefaultTransport}
	if got, err := getTarball(t, cache, srv, "v1.0.0"); err != nil || !bytes.Equal(got, body) {
		t.Errorf("a cache under a file: %v", err)
	}

	cache = &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
	if err := os.MkdirAll(cachedTarball(cache, srv, "v1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := cache.open(filepath.Join("strspc", "tarballs", hostSegment(strings.TrimPrefix(srv.URL, "http://")), "acme", "lib", "v1.0.0.tar.gz")); ok {
		t.Error("a directory was served as a tarball")
	}
}

// validTarball reads to the end: a damaged tar inside a good gzip, and a
// gzip stream cut short, are both refused.
func TestValidTarball(t *testing.T) {
	good := gzipTar(t, "a/x", strings.Repeat("q", 1024))
	if err := validTarball(bytes.NewReader(good)); err != nil {
		t.Errorf("a complete tarball: %v", err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write([]byte("not a tar archive, but long enough to be read as a header block....................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................."))
	_ = gz.Close()
	if err := validTarball(bytes.NewReader(buf.Bytes())); err == nil {
		t.Error("a gzip stream that holds no tar archive passed")
	}
	if err := validTarball(bytes.NewReader(good[:len(good)-4])); err == nil {
		t.Error("a gzip stream without its trailer passed")
	}
}

// A small tarball that expands past the budget, in an entry or after the
// archive, is refused, and the cache keeps nothing.
func TestTarballExpansionBounded(t *testing.T) {
	orig := maxTarballExpanded
	t.Cleanup(func() { maxTarballExpanded = orig })
	maxTarballExpanded = 1 << 16

	bomb := gzipTar(t, "a/x", strings.Repeat("\x00", 1<<18)) // one entry over the budget
	if err := validTarball(bytes.NewReader(bomb)); err == nil || !strings.Contains(err.Error(), "once extracted") {
		t.Errorf("an entry over the budget: %v", err)
	}

	// A small archive followed by zeros past twice the budget.
	var tail bytes.Buffer
	gz := gzip.NewWriter(&tail)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "a/x", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	_, _ = gz.Write(make([]byte, 3*maxTarballExpanded))
	_ = gz.Close()
	if len(tail.Bytes()) > 4096 {
		t.Fatalf("the test stream isn't small: %d bytes", len(tail.Bytes()))
	}
	if err := validTarball(bytes.NewReader(tail.Bytes())); err == nil || !strings.Contains(err.Error(), "once decompressed") {
		t.Errorf("a stream past twice the budget: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(bomb) }))
	t.Cleanup(srv.Close)
	cache := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
	if _, err := getTarball(t, cache, srv, "v1.0.0"); err == nil {
		t.Error("the expanding tarball was served")
	}
	if _, err := os.Stat(cachedTarball(cache, srv, "v1.0.0")); err == nil {
		t.Error("the expanding tarball was kept")
	}
}

// check's fetcher client refuses a redirect to plain http elsewhere also for
// a request the cache passes through, and stops after 10 redirects.
func TestTarballCacheClientRedirectPolicy(t *testing.T) {
	hops := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/lib/releases/latest":
			http.Redirect(w, r, "http://example.com/latest", http.StatusFound)
		case "/loop":
			hops++
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := newTarballCacheClient()
	if client == nil {
		t.Fatal("no client")
	}
	if _, err := client.Get(srv.URL + "/repos/acme/lib/releases/latest"); err == nil || !strings.Contains(err.Error(), "refusing redirect") {
		t.Errorf("got %v, want the plain-http redirect refused", err)
	}
	if _, err := client.Get(srv.URL + "/loop"); err == nil || !strings.Contains(err.Error(), "stopped after") {
		t.Errorf("got %v, want the redirects stopped", err)
	}
}

// http on a loopback host is followed only from a loopback origin: from
// GitHub, a redirect stays on https.
func TestSafeRedirect(t *testing.T) {
	req := func(raw string) *http.Request {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Request{URL: u}
	}
	for _, tc := range []struct {
		from, to string
		ok       bool
	}{
		{"https://api.github.com/repos/a/b/tarball/v1.0.0", "https://codeload.github.com/a/b", true},
		{"https://api.github.com/repos/a/b/tarball/v1.0.0", "http://127.0.0.1:8080/x", false},
		{"https://api.github.com/repos/a/b/tarball/v1.0.0", "http://example.com/x", false},
		{"http://127.0.0.1:9/repos/a/b/tarball/v1.0.0", "http://127.0.0.1:9/codeload", true},
		{"http://127.0.0.1:9/repos/a/b/tarball/v1.0.0", "http://example.com/x", false},
	} {
		err := safeRedirect(req(tc.to), []*http.Request{req(tc.from)})
		if (err == nil) != tc.ok {
			t.Errorf("%s -> %s: %v, want ok=%v", tc.from, tc.to, err, tc.ok)
		}
	}
}

// When another process keeps the same pinned tarball between validation
// and the rename, and the rename fails as it does on Windows, the request
// is served all the same: from the entry now there, or, when that isn't a
// tarball, from the download, which isn't kept.
func TestTarballCacheConcurrentKeep(t *testing.T) {
	body := gzipTar(t, "a/x", "same content")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(srv.Close)
	orig := renameTarball
	t.Cleanup(func() { renameTarball = orig })

	for name, other := range map[string][]byte{"a tarball there": body, "something else there": []byte("not a tarball")} {
		t.Run(name, func(t *testing.T) {
			cache := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
			dest := cachedTarball(cache, srv, "v1.0.0")
			renameTarball = func(*os.Root, string, string) error {
				if err := os.WriteFile(dest, other, 0o644); err != nil {
					t.Fatal(err)
				}
				return errors.New("Access is denied.")
			}
			got, err := getTarball(t, cache, srv, "v1.0.0")
			if err != nil || !bytes.Equal(got, body) {
				t.Fatalf("got %v, want the tarball served", err)
			}
			entries, err := os.ReadDir(filepath.Dir(dest))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".tmp") {
					t.Errorf("the temporary file %s was left", e.Name())
				}
			}
		})
	}
}

// The shared cache removes files only through its os.Root, never by a path
// built outside it.
func TestTarballCacheRemovesOnlyThroughTheRoot(t *testing.T) {
	src, err := os.ReadFile("tarball_cache.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"os.Remove(", "os.RemoveAll(", "os.Rename("} {
		if strings.Contains(string(src), call) {
			t.Errorf("tarball_cache.go calls %s", call)
		}
	}
}

func TestNewTarballCacheClientWithoutUserCache(t *testing.T) {
	orig := userCacheDir
	t.Cleanup(func() { userCacheDir = orig })
	userCacheDir = func() (string, error) { return "", errors.New("no home") }
	if c := newTarballCacheClient(); c != nil {
		t.Error("a client without a user cache")
	}
}

func TestHostSegment(t *testing.T) {
	for host, want := range map[string]string{
		"api.github.com":  "api.github.com",
		"127.0.0.1:8080":  "127.0.0.1_8080",
		"[::1]:443":       "___1__443",
		"GHE.Example.com": "ghe.example.com",
		"":                "",
		"..":              "",
		"a/b":             "",
	} {
		if got := hostSegment(host); got != want {
			t.Errorf("hostSegment(%q) = %q, want %q", host, got, want)
		}
	}
}

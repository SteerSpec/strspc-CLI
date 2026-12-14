package cmd

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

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
// elsewhere, passes a failed or other request through untouched, and keeps
// nothing it couldn't use.
func TestTarballCacheRoundTrip(t *testing.T) {
	body := "tarball"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/lib/tarball/v1.0.0":
			http.Redirect(w, r, "/codeload/acme/lib/v1.0.0", http.StatusFound)
		case "/codeload/acme/lib/v1.0.0":
			_, _ = io.WriteString(w, body)
		case "/repos/acme/lib/tarball/v2.0.0":
			http.Redirect(w, r, "http://example.com/x", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	cache := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
	get := func(path string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		return cache.RoundTrip(req)
	}

	resp, err := get("/repos/acme/lib/tarball/v1.0.0")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("redirected tarball: %v %v", resp, err)
	}
	got, _ := io.ReadAll(resp.Body)
	if string(got) != body {
		t.Errorf("body %q", got)
	}
	srv.Close()
	resp, err = get("/repos/acme/lib/tarball/v1.0.0")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("served again offline: %v %v", resp, err)
	}

	cache2 := &tarballCache{base: t.TempDir(), next: http.DefaultTransport}
	srv2 := httptest.NewServer(srv.Config.Handler)
	t.Cleanup(srv2.Close)
	req, _ := http.NewRequest(http.MethodGet, srv2.URL+"/repos/acme/lib/tarball/v2.0.0", http.NoBody)
	if _, err := cache2.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "refusing redirect") {
		t.Errorf("got %v, want the plain-http redirect refused", err)
	}
	req, _ = http.NewRequest(http.MethodGet, srv2.URL+"/repos/acme/lib/tarball/v3.0.0", http.NoBody)
	if resp, err := cache2.RoundTrip(req); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("a missing tarball: %v %v, want its 404 passed through", resp, err)
	}
	req, _ = http.NewRequest(http.MethodGet, srv2.URL+"/repos/acme/lib/releases/latest", http.NoBody)
	if resp, err := cache2.RoundTrip(req); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("another request: %v %v, want it passed through", resp, err)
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

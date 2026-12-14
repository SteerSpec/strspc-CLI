package cmd

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// userCacheDir returns the user's cache directory. Package-level so tests
// keep the shared cache in a temporary directory.
var userCacheDir = os.UserCacheDir

// maxCachedTarball bounds a tarball kept in, or read from, the shared cache.
const maxCachedTarball = 256 << 20

// tarballRequest matches the request a GitHub fetcher makes for the tarball
// of a ref: /repos/<owner>/<repo>/tarball/<ref>, below the API root.
var tarballRequest = regexp.MustCompile(`/repos/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/tarball/([A-Za-z0-9_.+-]+)$`)

// commitRef matches a commit SHA: 7 to 40 hex digits, or 64 for SHA-256.
var commitRef = regexp.MustCompile(`^([0-9a-fA-F]{7,40}|[0-9a-fA-F]{64})$`)

// pinnedRef reports whether ref names content that never changes: a
// release tag (isReleaseRef) or a commit SHA. latest and a branch move.
func pinnedRef(ref string) bool {
	return isReleaseRef(ref) || commitRef.MatchString(ref)
}

// tarballCache is the transport of check's GitHub fetcher. The tarball of a
// pinned ref is kept in the user cache shared by every project
// (<UserCacheDir>/strspc/tarballs), and served from there once it holds it,
// with no request. So a pinned source or dependency fetched once by any
// project is extracted into a new project's cache offline too. Every other
// request, latest and branches included, goes to next as before, and the
// project cache keeps its TTL for them.
type tarballCache struct {
	base    string // the user cache directory
	next    http.RoundTripper
	timeout time.Duration
}

// newTarballCacheClient returns the HTTP client of check's fetcher: a
// tarballCache in the user cache directory, or nil (the fetcher's default
// client) when there is none.
func newTarballCacheClient() *http.Client {
	base, err := userCacheDir()
	if err != nil || base == "" {
		return nil
	}
	return &http.Client{
		Timeout:   60 * time.Second,
		Transport: &tarballCache{base: base, next: http.DefaultTransport, timeout: 60 * time.Second},
	}
}

func (c *tarballCache) RoundTrip(req *http.Request) (*http.Response, error) {
	m := tarballRequest.FindStringSubmatch(req.URL.Path)
	if req.Method != http.MethodGet || m == nil || !pinnedRef(m[3]) || m[1] == "." || m[1] == ".." || m[2] == "." || m[2] == ".." {
		return c.next.RoundTrip(req)
	}
	rel := filepath.Join("strspc", "tarballs", "github", strings.ToLower(m[1]), strings.ToLower(m[2]), m[3]+".tar.gz")
	if data, ok := c.read(rel); ok {
		return tarballResponse(req, data), nil
	}
	resp, err := c.fetch(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCachedTarball+1))
	_ = resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("reading the tarball: %w", err)
	}
	if len(data) > maxCachedTarball {
		return nil, fmt.Errorf("tarball larger than %d bytes", maxCachedTarball)
	}
	// Best effort: a tarball that can't be kept is still used for this run.
	_ = writeBelowDir(c.base, rel, data, "cached tarball")
	return tarballResponse(req, data), nil
}

// read returns the tarball kept at rel below the user cache, if one is
// there and reached through no link (checkNoLinkBelow).
func (c *tarballCache) read(rel string) ([]byte, bool) {
	root, err := os.OpenRoot(c.base)
	if err != nil {
		return nil, false
	}
	defer func() { _ = root.Close() }()
	if checkNoLinkBelow(root, rel) != nil {
		return nil, false
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCachedTarball+1))
	if err != nil || len(data) > maxCachedTarball {
		return nil, false
	}
	return data, true
}

// fetch sends req through next, following its redirects (GitHub redirects a
// tarball to codeload) only to https, or http on a loopback host.
func (c *tarballCache) fetch(req *http.Request) (*http.Response, error) {
	client := &http.Client{
		Transport: c.next,
		Timeout:   c.timeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if !safeScheme(r) {
				return fmt.Errorf("refusing redirect to %s", r.URL.Redacted())
			}
			if len(via) >= 10 {
				return fmt.Errorf("stopped after %d redirects", len(via))
			}
			return nil
		},
	}
	out := req.Clone(req.Context())
	out.RequestURI = ""
	return client.Do(out)
}

// safeScheme reports whether r goes over https, or http to a loopback host.
func safeScheme(r *http.Request) bool {
	switch strings.ToLower(r.URL.Scheme) {
	case "https":
		return true
	case "http":
		host := r.URL.Hostname()
		if strings.EqualFold(host, "localhost") {
			return true
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	}
	return false
}

func tarballResponse(req *http.Request, data []byte) *http.Response {
	return &http.Response{
		Status:        "200 OK",
		StatusCode:    http.StatusOK,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"application/x-gzip"}},
		Body:          io.NopCloser(bytes.NewReader(data)),
		ContentLength: int64(len(data)),
		Request:       req,
	}
}

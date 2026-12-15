package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SteerSpec/strspc-manager/src/remote"
)

// userCacheDir returns the user's cache directory. Package-level so tests
// keep the shared cache in a temporary directory.
var userCacheDir = os.UserCacheDir

// maxCachedTarball bounds a tarball fetched through, or kept in, the shared
// cache: the manager's limit on what it extracts from one tarball, which a
// tarball's compressed size doesn't usefully exceed. Package-level so tests
// can lower it.
var maxCachedTarball = remote.MaxExtractBytes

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
// (<UserCacheDir>/strspc/tarballs/<host>), and served from there once it holds it,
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
		Timeout:       60 * time.Second,
		Transport:     &tarballCache{base: base, next: http.DefaultTransport, timeout: 60 * time.Second},
		CheckRedirect: safeRedirect,
	}
}

// safeRedirect follows a redirect only to https, and stops after 10, for
// every request check's fetcher sends, whether the cache answers it or
// passes it on. http to a loopback host is followed only when the request
// started on a loopback host, a local server such as a test's: from GitHub,
// a redirect is followed over https only.
func safeRedirect(r *http.Request, via []*http.Request) error {
	if !safeScheme(r) || (strings.EqualFold(r.URL.Scheme, "http") && (len(via) == 0 || !isLoopbackHost(via[0].URL.Hostname()))) {
		return fmt.Errorf("refusing redirect to %s", r.URL.Redacted())
	}
	if len(via) >= 10 {
		return fmt.Errorf("stopped after %d redirects", len(via))
	}
	return nil
}

func (c *tarballCache) RoundTrip(req *http.Request) (*http.Response, error) {
	m := tarballRequest.FindStringSubmatch(req.URL.Path)
	if req.Method != http.MethodGet || m == nil || !pinnedRef(m[3]) || m[1] == "." || m[1] == ".." || m[2] == "." || m[2] == ".." {
		return c.next.RoundTrip(req)
	}
	host := hostSegment(req.URL.Host)
	if host == "" {
		return c.next.RoundTrip(req)
	}
	rel := filepath.Join("strspc", "tarballs", host, strings.ToLower(m[1]), strings.ToLower(m[2]), m[3]+".tar.gz")
	if f, size, ok := c.open(rel); ok {
		return tarballResponse(req, f, size), nil
	}
	resp, err := c.fetch(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	return c.keep(req, rel, resp)
}

// keep writes the tarball resp carries to rel below the user cache, by way
// of a temporary file next to it, and serves it from there. The body is
// streamed, never held in memory, and kept only when it is no larger than
// maxCachedTarball and a complete gzip and tar stream (validTarball): one
// that isn't is removed and refused. When the cache can't take a file
// there, a link on the way included, resp is passed on uncached.
func (c *tarballCache) keep(req *http.Request, rel string, resp *http.Response) (*http.Response, error) {
	if err := os.MkdirAll(c.base, 0o755); err != nil {
		return resp, nil //nolint:nilerr // no cache: the tarball is used uncached
	}
	root, err := os.OpenRoot(c.base)
	if err != nil {
		return resp, nil //nolint:nilerr // as above
	}
	defer func() { _ = root.Close() }()
	if checkNoLinkBelow(root, rel) != nil || root.MkdirAll(filepath.Dir(rel), 0o755) != nil {
		return resp, nil
	}
	tmp, tmpName, err := createTempIn(root, rel)
	if err != nil {
		return resp, nil //nolint:nilerr // as above
	}
	defer func() { _ = resp.Body.Close() }()
	drop := func(err error) (*http.Response, error) {
		_ = tmp.Close()
		_ = root.Remove(tmpName)
		return nil, err
	}
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxCachedTarball+1))
	if err != nil {
		return drop(fmt.Errorf("reading the tarball: %w", err))
	}
	if n > maxCachedTarball {
		return drop(fmt.Errorf("tarball larger than %d bytes", maxCachedTarball))
	}
	if err := tmp.Close(); err != nil {
		_ = root.Remove(tmpName)
		return nil, fmt.Errorf("writing the tarball: %w", err)
	}
	if err := validTarballAt(root, tmpName); err != nil {
		_ = root.Remove(tmpName)
		return nil, fmt.Errorf("the tarball is incomplete or not a gzip tar stream: %w", err)
	}
	if err := renameTarball(root, tmpName, rel); err != nil {
		// Another process may have kept the same pinned tarball first, and
		// Windows refuses to rename onto it: serve the one there when it
		// reads as a tarball (the same content), else this one, uncached.
		if f, size, ok := c.open(rel); ok {
			_ = root.Remove(tmpName)
			return tarballResponse(req, f, size), nil
		}
		return c.serveTemp(req, root, tmpName)
	}
	if f, size, ok := c.open(rel); ok {
		return tarballResponse(req, f, size), nil
	}
	return nil, fmt.Errorf("reading the kept tarball %s", rel)
}

// renameTarball moves a validated tarball into its entry. Package-level so
// tests can have another process keep it first.
var renameTarball = func(root *os.Root, from, to string) error { return root.Rename(from, to) }

// serveTemp serves the validated tarball at tmpName below root without
// keeping it: it is read into memory (no larger than maxCachedTarball) and
// removed through root, while root is open, before it is served.
func (c *tarballCache) serveTemp(req *http.Request, root *os.Root, tmpName string) (*http.Response, error) {
	data, err := readBelow(root, tmpName, maxCachedTarball)
	_ = root.Remove(tmpName)
	if err != nil {
		return nil, fmt.Errorf("reading the tarball: %w", err)
	}
	return tarballResponse(req, io.NopCloser(bytes.NewReader(data)), int64(len(data))), nil
}

// readBelow reads the regular file name below root, refusing one larger
// than limit.
func readBelow(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return data, nil
}

// hostSegment turns host, the host[:port] a tarball is fetched from, into
// one path segment of the cache, so each API host keeps its own tarballs:
// lower case, ':' as '_', and "" for anything but letters, digits, '.', '-'
// and the IPv6 brackets.
func hostSegment(host string) string {
	host = strings.ToLower(host)
	if host == "" || host == "." || host == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
			b.WriteRune(r)
		case r == ':', r == '[', r == ']':
			b.WriteByte('_')
		default:
			return ""
		}
	}
	return b.String()
}

// open returns the tarball kept at rel below the user cache, at its start,
// and its size, when one is there, reached through no link
// (checkNoLinkBelow), a regular file no larger than maxCachedTarball and a
// complete gzip and tar stream. An entry that isn't is removed, so the
// tarball is fetched again.
func (c *tarballCache) open(rel string) (*os.File, int64, bool) {
	root, err := os.OpenRoot(c.base)
	if err != nil {
		return nil, 0, false
	}
	defer func() { _ = root.Close() }()
	if checkNoLinkBelow(root, rel) != nil {
		return nil, 0, false
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, 0, false
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, false
	}
	if fi.Size() > maxCachedTarball || validTarball(f) != nil {
		_ = f.Close()
		_ = root.Remove(rel)
		return nil, 0, false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, 0, false
	}
	return f, fi.Size(), true
}

// validTarballAt is validTarball for the file name below root.
func validTarballAt(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return validTarball(f)
}

// maxTarballExpanded is the budget validTarball holds a tarball to once
// decompressed: the manager's limit on the bytes it extracts from one
// tarball (remote.MaxExtractBytes), summed over the entries' sizes as its
// extractor sums them. The whole decompressed stream, tar headers and what
// follows the archive included, may take twice that, so an archive of many
// empty entries is bounded too. Package-level so tests can lower it.
var maxTarballExpanded = remote.MaxExtractBytes

// validTarball reads r to its end as a gzip stream holding a tar archive,
// every entry and the gzip trailer included, and reports the first error.
// What it decompresses is bounded (maxTarballExpanded), so a small stream
// that expands without end is refused rather than read for ever.
func validTarball(r io.Reader) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("gzip: %w", err)
	}
	streamLimit := 2 * maxTarballExpanded
	stream := &io.LimitedReader{R: gz, N: streamLimit + 1}
	tr := tar.NewReader(stream)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("tar: %w", err)
		}
		// Compared before adding, as a crafted size could wrap the total.
		if hdr.Size < 0 || hdr.Size > maxTarballExpanded-total {
			return fmt.Errorf("tar: more than %d bytes once extracted", maxTarballExpanded)
		}
		total += hdr.Size
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return fmt.Errorf("tar: %w", err)
		}
		if stream.N <= 0 {
			return fmt.Errorf("gzip: more than %d bytes once decompressed", streamLimit)
		}
	}
	// What follows the archive, to the gzip trailer and its checksum.
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return fmt.Errorf("gzip: %w", err)
	}
	if stream.N <= 0 {
		return fmt.Errorf("gzip: more than %d bytes once decompressed", streamLimit)
	}
	return nil
}

// fetch sends req through next, following its redirects (GitHub redirects a
// tarball to codeload) only to https, or http on a loopback host.
func (c *tarballCache) fetch(req *http.Request) (*http.Response, error) {
	client := &http.Client{
		Transport:     c.next,
		Timeout:       c.timeout,
		CheckRedirect: safeRedirect,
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
		return isLoopbackHost(r.URL.Hostname())
	}
	return false
}

func tarballResponse(req *http.Request, body io.ReadCloser, size int64) *http.Response {
	return &http.Response{
		Status:        "200 OK",
		StatusCode:    http.StatusOK,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"application/x-gzip"}},
		Body:          body,
		ContentLength: size,
		Request:       req,
	}
}

package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hostlessNext answers every request with 204 and counts them.
type hostlessNext struct{ n int }

func (c *hostlessNext) RoundTrip(req *http.Request) (*http.Response, error) {
	c.n++
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
}

// A tarball request with no host it can name a cache entry after is passed
// on, not cached.
func TestTarballCachePassesOnHostless(t *testing.T) {
	next := &hostlessNext{}
	cache := &tarballCache{base: t.TempDir(), next: next}
	req, err := http.NewRequest(http.MethodGet, "/repos/acme/lib/tarball/"+strings.Repeat("a", 40), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := cache.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if next.n != 1 {
		t.Errorf("next transport called %d times, want 1", next.n)
	}
}

// An entry that is a directory is not served.
func TestTarballCacheOpenSkipsDirectory(t *testing.T) {
	base := t.TempDir()
	rel := filepath.Join("strspc", "tarballs", "x.tar.gz")
	if err := os.MkdirAll(filepath.Join(base, rel), 0o700); err != nil {
		t.Fatal(err)
	}
	cache := &tarballCache{base: base}
	if f, _, ok := cache.open(rel); ok {
		_ = f.Close()
		t.Error("a directory was served as a tarball")
	}
}

func TestValidTarballAtMissing(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := validTarballAt(root, "missing.tar.gz"); err == nil {
		t.Error("a missing tarball was valid")
	}
}

func TestValidTarballRefusesBadArchive(t *testing.T) {
	var notTar bytes.Buffer
	gz := gzip.NewWriter(&notTar)
	if _, err := gz.Write(bytes.Repeat([]byte("x"), 1024)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := validTarball(bytes.NewReader(notTar.Bytes())); err == nil || !strings.Contains(err.Error(), "tar:") {
		t.Errorf("gzip of no tar archive: %v", err)
	}

	// An entry cut short: its header promises more than the stream holds.
	var short bytes.Buffer
	gz = gzip.NewWriter(&short)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "f", Mode: 0o644, Size: 1000, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("only a little")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Flush(); err == nil {
		t.Fatal("flushing a short entry succeeded")
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := validTarball(bytes.NewReader(short.Bytes())); err == nil || !strings.Contains(err.Error(), "tar:") {
		t.Errorf("a short entry: %v", err)
	}
}

// Entries whose sizes stay within the budget are still bounded by the
// decompressed stream, headers included.
func TestValidTarballBoundsStream(t *testing.T) {
	old := maxTarballExpanded
	maxTarballExpanded = 1024
	t.Cleanup(func() { maxTarballExpanded = old })

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	// Two empty entries and one of 513 bytes: 2*512+512+513 bytes read,
	// one past the 2*1024 the stream may take, with 513 of the 1024 budget.
	for i, size := range []int{0, 0, 513} {
		if err := tw.WriteHeader(&tar.Header{Name: fmt.Sprintf("f%d", i), Mode: 0o644, Size: int64(size), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(bytes.Repeat([]byte("x"), size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := validTarball(bytes.NewReader(buf.Bytes())); err == nil || !strings.Contains(err.Error(), "decompressed") {
		t.Errorf("error = %v, want the decompressed bound", err)
	}
}

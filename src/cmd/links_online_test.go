//go:build online

package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// The online link check: every URL strspc prints (printedURLs) answers 2xx,
// and the anchor of each GitHub README link names a heading of that README.
// Run with `make test-online`; `make test` leaves it out.
func TestOnlinePrintedURLsResolve(t *testing.T) {
	client := &http.Client{Timeout: 30 * time.Second}
	urls := printedURLs()
	sem := make(chan struct{}, 8)
	var mu sync.Mutex
	var failed []string
	var wg sync.WaitGroup
	for _, u := range urls {
		wg.Add(1)
		go func(u printedURL) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := checkPrintedURL(t.Context(), client, u.url); err != nil {
				mu.Lock()
				failed = append(failed, fmt.Sprintf("%s (%s): %v", u.url, u.from, err))
				mu.Unlock()
			}
		}(u)
	}
	wg.Wait()
	for _, f := range failed {
		t.Error(f)
	}
	t.Logf("%d URL(s) checked, %d failed", len(urls), len(failed))
}

// The check catches a dead page and a missing anchor, so a pass means
// something.
func TestOnlineLinkCheckCatchesDeadLinks(t *testing.T) {
	client := &http.Client{Timeout: 30 * time.Second}
	for _, dead := range []string{
		diagnosticsDocsURL + "ZZ999/",
		"https://github.com/SteerSpec/strspc-CLI#no-such-heading-here",
	} {
		if err := checkPrintedURL(t.Context(), client, dead); err == nil {
			t.Errorf("%s passed the check", dead)
		}
	}
}

// checkPrintedURL fetches raw and expects a 2xx. A fragment on a GitHub
// repository page must be an anchor of its README, read from the raw file.
func checkPrintedURL(ctx context.Context, client *http.Client, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parsing %s: %w", raw, err)
	}
	frag := u.Fragment
	u.Fragment = ""
	if _, err := fetchOK(ctx, client, u.String()); err != nil {
		return fmt.Errorf("checking %s: %w", raw, err)
	}
	if frag == "" {
		return nil
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if u.Host != "github.com" || len(parts) != 2 {
		return fmt.Errorf("can't check anchor #%s on %s", frag, u.Host)
	}
	readme, err := fetchOK(ctx, client, "https://raw.githubusercontent.com/"+parts[0]+"/"+parts[1]+"/HEAD/README.md")
	if err != nil {
		return fmt.Errorf("reading the README for #%s: %w", frag, err)
	}
	if !readmeAnchors(readme)[frag] {
		return fmt.Errorf("the README has no heading #%s", frag)
	}
	return nil
}

func fetchOK(ctx context.Context, client *http.Client, raw string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, http.NoBody)
	if err != nil {
		return "", fmt.Errorf("building the request for %s: %w", raw, err)
	}
	req.Header.Set("User-Agent", "strspc-link-check")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching %s: %w", raw, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", raw, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return string(body), nil
}

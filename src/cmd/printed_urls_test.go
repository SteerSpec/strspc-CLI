package cmd

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// printedURL is a URL strspc can print, which the online link check
// (links_online_test.go, `make test-online`) fetches.
type printedURL struct {
	url  string
	from string // where it is printed
}

// printedURLs lists every URL strspc prints, with each URL builder expanded
// (builderURLs).
func printedURLs() []printedURL {
	urls := []printedURL{
		{websiteURL, "--version, version and root help"},
		{readmeURL, "init next steps, help"},
		{strings.TrimPrefix(doctorInstallRemedy, "install a release: see "), "doctor remedy"},
		{gateSetupURL, "ci init and ci gate hints"},
		{"https://www.rfc-editor.org/rfc/rfc2119", "entity standards add example"},
		{"https://owasp.org/www-project-application-security-verification-standard/", "realm standards add example"},
		{"https://owasp.org/", "realm init --kind standard example"},
	}
	for _, b := range builderURLs() {
		urls = append(urls, b.urls...)
	}
	return urls
}

// urlBuilder is a URL prefix strspc completes at run time, with every URL it
// completes it to.
type urlBuilder struct {
	prefix string
	urls   []printedURL
}

// builderURLs expands each URL builder: the explain docs URL for every known
// diagnostic code, and the URL of every schema realm init fetches
// (schemaFiles) for the core release init pins.
func builderURLs() []urlBuilder {
	// defaultCoreSource is github://SteerSpec/strspc-rules@<tag>/rules/core.
	_, tag, _ := strings.Cut(defaultCoreSource, "@")
	tag, _, _ = strings.Cut(tag, "/")
	docs := urlBuilder{prefix: diagnosticsDocsURL}
	codes := allDiagnosticCodes()
	for i := range codes {
		docs.urls = append(docs.urls, printedURL{newExplanation(&codes[i]).Docs, "explain and --explain docs URL"})
	}
	schemas := urlBuilder{prefix: schemaBaseURL}
	for _, sf := range schemaFiles {
		schemas.urls = append(schemas.urls, printedURL{schemaBaseURL + "/" + tag + "/" + schemaPath + "/" + sf.local, "realm init: a failed schema download names it"})
	}
	return []urlBuilder{docs, schemas}
}

// urlBuilders are the URL prefixes that printedURLs expands, and the URL
// literals that are never printed, each with why.
var (
	notPrinted = map[string]string{
		"https://github": "the start of a pattern ci gate matches a git remote against (githubRemote)",
	}
)

var urlLiteral = regexp.MustCompile(`https?://[^\s"'` + "`" + `)\\]*[^\s"'` + "`" + `).,\\]`)

// Every URL in strspc's Go sources, and in each config init can write, is
// one the online link check fetches, or a builder it expands, or one listed
// as never printed. A new URL fails here until it is added to printedURLs.
func TestEveryPrintedURLIsChecked(t *testing.T) {
	listed := map[string]bool{}
	for _, u := range printedURLs() {
		listed[u.url] = true
	}
	builders := builderURLs()
	covered := func(u string) bool {
		if listed[u] || notPrinted[u] != "" {
			return true
		}
		return slices.ContainsFunc(builders, func(b urlBuilder) bool { return b.prefix == u })
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			for _, u := range urlLiteral.FindAllString(s, -1) {
				found++
				if !covered(u) {
					t.Errorf("%s: %q is printed but not in printedURLs (printed_urls_test.go)", fset.Position(lit.Pos()), u)
				}
			}
			return true
		})
	}
	if found == 0 {
		t.Fatal("no URL found in the sources: the scan is broken")
	}

	for _, provider := range initProviders {
		for _, u := range urlLiteral.FindAllString(renderDefaultConfig(provider), -1) {
			if !covered(u) {
				t.Errorf("init --provider %s writes %q, not in printedURLs", provider, u)
			}
		}
	}
	if _, err := os.Stat("links_online_test.go"); err != nil {
		t.Errorf("the online link check is missing: %v", err)
	}
}

// Each builder expands to one URL for each value it can be completed with:
// one docs URL per diagnostic code, one schema URL per file realm init
// fetches. A builder that misses one fails here.
func TestPrintedURLsExpandEveryBuilder(t *testing.T) {
	listed := map[string]bool{}
	for _, u := range printedURLs() {
		listed[u.url] = true
	}
	want := map[string]int{diagnosticsDocsURL: len(allDiagnosticCodes()), schemaBaseURL: len(schemaFiles)}
	for _, b := range builderURLs() {
		n := 0
		for _, u := range b.urls {
			if !strings.HasPrefix(u.url, b.prefix) || !listed[u.url] {
				t.Errorf("%s: %q isn't a listed URL under the prefix", b.prefix, u.url)
			}
			n++
		}
		if n == 0 || n != want[b.prefix] {
			t.Errorf("%s expands to %d URL(s), want %d", b.prefix, n, want[b.prefix])
		}
	}
	for _, sf := range schemaFiles {
		if !slices.ContainsFunc(printedURLs(), func(u printedURL) bool { return strings.HasSuffix(u.url, "/"+sf.local) }) {
			t.Errorf("no listed URL for the schema %s realm init fetches", sf.local)
		}
	}
}

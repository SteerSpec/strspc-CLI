package cmd

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleresolve"
)

type sourcesOut struct {
	For   string       `json:"for"`
	Paths []sourcePath `json:"paths"`
}

func runSources(t *testing.T, args ...string) (sourcesOut, string, error) {
	t.Helper()
	out, err := testutil.ExecuteCommand(NewRootCmd(), append([]string{"sources", "--local"}, args...)...)
	var got sourcesOut
	if err == nil {
		if jerr := json.Unmarshal([]byte(out), &got); jerr != nil {
			t.Fatalf("output isn't JSON: %v\n%s", jerr, out)
		}
	}
	return got, out, err
}

// has reports whether paths lists path with kind.
func listsPath(paths []sourcePath, path, kind string) bool {
	return slices.ContainsFunc(paths, func(p sourcePath) bool { return p.Path == path && p.Kind == kind })
}

func writeText(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setupSourcesProject writes a project whose local source rules/ is the realm
// dev.app with the sub-realm web, depending on dev.lib in lib/. APP inherits
// lib's ACCT, which inherits BASE of dev.base in base/, a dependency of lib
// only: check reaches it through the inherits, not through a manifest of the
// source. extra adds dependencies to rules/realm.json.
func setupSourcesProject(t *testing.T, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	deps := append([]string{`{"realm_id": "dev.lib", "version": "1.0.0", "source": "../lib/"}`}, extra...)
	writeText(t, filepath.Join(dir, "rules", "realm.json"), `{"$schema": "./_schema/realm.v1.schema.json",
  "realm": {"id": "dev.app", "title": "t", "version": "1.0.0"},
  "sub_realms": ["web"], "dependencies": [`+strings.Join(deps, ",")+`]}`)
	writeInheritEntity(t, filepath.Join(dir, "rules"), "APP", "dev.lib:ACCT", inheritRule{id: "APP-001", state: "P"})
	writeText(t, filepath.Join(dir, "rules", "web", "realm.json"), `{"$schema": "../_schema/realm.v1.schema.json",
  "realm": {"id": "dev.app.web", "title": "t", "version": "1.0.0"}}`)
	writeInheritEntity(t, filepath.Join(dir, "rules", "web"), "WEB", "", inheritRule{id: "WEB-001", state: "P"})
	writeRealmManifest(t, filepath.Join(dir, "lib"), "dev.lib", `{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}`)
	writeInheritEntity(t, filepath.Join(dir, "lib"), "ACCT", "dev.base:BASE", inheritRule{id: "ACCT-001", state: "P"})
	writeRealmManifest(t, filepath.Join(dir, "base"), "dev.base")
	writeInheritEntity(t, filepath.Join(dir, "base"), "BASE", "", inheritRule{id: "BASE-001", state: "P"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: static-only\n")
	return dir
}

func TestSourcesLocalProject(t *testing.T) {
	dir := setupSourcesProject(t)
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.For != "check" {
		t.Errorf("for = %q", got.For)
	}
	for _, want := range []struct{ path, kind, origin string }{
		{".strspc/config.yaml", sourceKindConfig, ""},
		{".strspc/cache", sourceKindCache, ".strspc/config.yaml"},
		{"rules", sourceKindRuleSource, ".strspc/config.yaml"},
		{"rules/realm.json", sourceKindManifest, ".strspc/config.yaml"},
		{"rules/web", sourceKindSubRealm, "rules/realm.json"},
		{"rules/web/realm.json", sourceKindManifest, "rules/realm.json"},
		{"lib", sourceKindDependency, "rules/realm.json"},
		{"lib/realm.json", sourceKindManifest, "lib"},
		// Reached through ACCT's inherits only.
		{"base", sourceKindDependency, "lib/realm.json"},
		{"realm.json", sourceKindParent, "rules/realm.json"},
	} {
		i := slices.IndexFunc(got.Paths, func(p sourcePath) bool { return p.Path == want.path && p.Kind == want.kind })
		if i < 0 {
			t.Errorf("missing %s %s in %+v", want.kind, want.path, got.Paths)
			continue
		}
		if got.Paths[i].Origin != want.origin {
			t.Errorf("%s: origin %q, want %q", want.path, got.Paths[i].Origin, want.origin)
		}
	}
	if p := got.Paths[slices.IndexFunc(got.Paths, func(p sourcePath) bool { return p.Kind == sourceKindParent })]; p.Exists {
		t.Errorf("parent manifest %+v exists", p)
	}
	if listsPath(got.Paths, ".strspc/cache", sourceKindCache) && got.Paths[1].Exists {
		t.Error("the cache is said to exist")
	}

	// refs reads the same, but no evaluation cache.
	refs, _, err := runSources(t, "--from", dir, "--for", "refs")
	if err != nil {
		t.Fatal(err)
	}
	want := slices.DeleteFunc(slices.Clone(got.Paths), func(p sourcePath) bool { return strings.HasPrefix(p.Path, ".strspc/cache.db") })
	if refs.For != "refs" || !slices.Equal(refs.Paths, want) {
		t.Errorf("refs lists %+v", refs.Paths)
	}
}

// The drift guard: check and refs read nothing outside what sources --local
// lists. Every other file of the tree is made unreadable as JSON, and both
// must give what they gave before.
func TestSourcesLocalCoversWhatCheckReads(t *testing.T) {
	for name, extra := range map[string]func(t *testing.T, dir string){
		"sub-realm, local deps, inherits": func(*testing.T, string) {},
		"extends": func(t *testing.T, dir string) {
			body := withNote(inheritEntityJSON("EXT", "", "", inheritRule{id: "EXT-001", state: "P"}), "EXT-001", "extends", "dev.lib:ACCT-001")
			writeInheritFile(t, filepath.Join(dir, "rules"), "EXT", body)
		},
		"dependency sub-realm": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "lib", "realm.json"), `{"$schema": "./_schema/realm.v1.schema.json",
  "realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}, "sub_realms": ["core"],
  "dependencies": [{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}]}`)
			writeText(t, filepath.Join(dir, "lib", "core", "realm.json"), `{"$schema": "../_schema/realm.v1.schema.json",
  "realm": {"id": "dev.lib.core", "title": "t", "version": "1.0.0"}}`)
			writeInheritEntity(t, filepath.Join(dir, "lib", "core"), "LCORE", "", inheritRule{id: "LCORE-001", state: "P"})
		},
		"config through a chain of links": func(t *testing.T, dir string) {
			if runtime.GOOS == "windows" {
				t.Skip("symbolic links need privileges on Windows")
			}
			cfg := filepath.Join(dir, ".strspc", "config.yaml")
			data, err := os.ReadFile(cfg)
			if err != nil {
				t.Fatal(err)
			}
			writeText(t, filepath.Join(dir, "ci", "real.yaml"), string(data))
			if err := os.Symlink("real.yaml", filepath.Join(dir, "ci", "hop.yaml")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(cfg); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join("..", "ci", "hop.yaml"), cfg); err != nil {
				t.Fatal(err)
			}
		},
		"source through a directory link": func(t *testing.T, dir string) {
			if runtime.GOOS == "windows" {
				t.Skip("symbolic links need privileges on Windows")
			}
			if err := os.Symlink("rules", filepath.Join(dir, "rules-link")); err != nil {
				t.Fatal(err)
			}
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules-link/\n    scope: local\nevaluator:\n  provider: static-only\n")
		},
		"unused local dependency of a dependency": func(t *testing.T, dir string) {
			writeRealmManifest(t, filepath.Join(dir, "lib"), "dev.lib",
				`{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}`,
				`{"realm_id": "dev.extra", "version": "1.0.0", "source": "../extra/"}`)
			writeRealmManifest(t, filepath.Join(dir, "extra"), "dev.extra")
		},
		"parent manifest": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "realm.json"), `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.top", "title": "t", "version": "1.0.0"}, "sub_realms": ["rules"]}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setupSourcesProject(t)
			extra(t, dir)
			writeText(t, filepath.Join(dir, "README.md"), "See APP-001 and dev.lib:ACCT-001.\n")
			writeText(t, filepath.Join(dir, "decoy", "realm.json"), `{"realm": {"id": "dev.decoy"}}`)
			writeText(t, filepath.Join(dir, "decoy", "DEC.json"), `{}`)

			got, _, err := runSources(t, "--from", dir)
			if err != nil {
				t.Fatal(err)
			}
			listed := func(rel string) bool {
				for _, p := range got.Paths {
					if p.Kind == sourceKindRemote {
						continue
					}
					if rel == p.Path || strings.HasPrefix(rel, p.Path+"/") {
						return true
					}
				}
				return false
			}

			// check tolerates a parent manifest that doesn't load, so
			// corrupting one proves nothing: it must be listed.
			if _, err := os.Stat(filepath.Join(dir, "realm.json")); err == nil {
				if i := slices.IndexFunc(got.Paths, func(p sourcePath) bool { return p.Path == "realm.json" }); i < 0 || got.Paths[i].Kind != sourceKindParent || !got.Paths[i].Exists {
					t.Errorf("the parent manifest isn't listed: %+v", got.Paths)
				}
			}

			before := runCheckAndRefs(t, dir)
			var corrupted []string
			err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(dir, p)
				rel = filepath.ToSlash(rel)
				if rel == "README.md" || listed(rel) {
					return nil
				}
				corrupted = append(corrupted, rel)
				// A link is replaced, not written through: writing through
				// it would change its target, which may be listed.
				if d.Type()&fs.ModeSymlink != 0 {
					if err := os.Remove(p); err != nil {
						return err
					}
				}
				return os.WriteFile(p, []byte("{not json"), 0o644)
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(corrupted, "decoy/realm.json") {
				t.Fatalf("corrupted %v", corrupted)
			}
			if after := runCheckAndRefs(t, dir); after != before {
				t.Errorf("check or refs read a file sources --local doesn't list (corrupted %v):\nbefore %s\nafter  %s", corrupted, before, after)
			}
		})
	}
}

// runCheckAndRefs returns what check --static-only and refs print, and their
// errors.
func runCheckAndRefs(t *testing.T, dir string) string {
	t.Helper()
	check, cerr := runCheckCmd(t, dir, "--static-only", "--format", "json", "--no-cache")
	if cerr != nil {
		t.Fatalf("check: %v\n%s", cerr, check)
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	refs, rerr := testutil.ExecuteCommand(NewRootCmd(), "refs", "README.md")
	_ = os.Chdir(wd)
	if rerr != nil {
		t.Fatalf("refs: %v\n%s", rerr, refs)
	}
	return check + "\x00" + refs
}

// sourcesCountingTransport counts the requests it is asked to make, and fails them.
type sourcesCountingTransport struct{ n atomic.Int32 }

func (c *sourcesCountingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.n.Add(1)
	return nil, errors.New("no network in this test")
}

// github:// sources and dependencies are listed as remote, and nothing is
// fetched, even for an inherits that goes through a remote realm.
func TestSourcesLocalNoNetwork(t *testing.T) {
	ct := &sourcesCountingTransport{}
	orig := http.DefaultTransport
	http.DefaultTransport = ct
	t.Cleanup(func() { http.DefaultTransport = orig })

	dir := setupSourcesProject(t, `{"realm_id": "dev.remote", "version": "1.0.0", "source": "github://acme/specs@v1.0.0/rules"}`)
	writeInheritEntity(t, filepath.Join(dir, "rules"), "RMT", "dev.remote:RACC", inheritRule{id: "RMT-001", state: "P"})
	writeRawCheckConfig(t, dir, "rules:\n  - source: github://acme/core@v2.0.0/rules\n    scope: global\n  - source: ./rules/\n    scope: local\n")
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := ct.n.Load(); n != 0 {
		t.Errorf("%d request(s) made", n)
	}
	if !listsPath(got.Paths, "github://acme/core@v2.0.0/rules", sourceKindRemote) || !listsPath(got.Paths, "github://acme/specs@v1.0.0/rules", sourceKindRemote) {
		t.Errorf("remote sources missing: %+v", got.Paths)
	}
	if !listsPath(got.Paths, "lib", sourceKindDependency) {
		t.Error("the local dependency is missing")
	}
}

// Every failure prints nothing on stdout and exits 2.
func TestSourcesLocalFailsClosed(t *testing.T) {
	cases := map[string]func(t *testing.T, dir string){
		"missing source": func(t *testing.T, dir string) {
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./nowhere/\n    scope: local\n")
		},
		"source outside the root through ..": func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(filepath.Dir(dir), "outside"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeRawCheckConfig(t, dir, "rules:\n  - source: ../outside/\n    scope: local\n")
		},
		"absolute source outside the root": func(t *testing.T, dir string) {
			writeRawCheckConfig(t, dir, "rules:\n  - source: "+filepath.ToSlash(t.TempDir())+"\n    scope: local\n")
		},
		"dependency escaping the root": func(t *testing.T, dir string) {
			out := filepath.Join(filepath.Dir(dir), "escaped")
			writeRealmManifest(t, out, "dev.out")
			writeRealmManifest(t, filepath.Join(dir, "rules"), "dev.app", `{"realm_id": "dev.out", "version": "1.0.0", "source": "../../escaped/"}`)
		},
		"missing dependency": func(t *testing.T, dir string) {
			if err := os.RemoveAll(filepath.Join(dir, "lib")); err != nil {
				t.Fatal(err)
			}
		},
		"missing transitive dependency": func(t *testing.T, dir string) {
			if err := os.RemoveAll(filepath.Join(dir, "base")); err != nil {
				t.Fatal(err)
			}
		},
		"duplicate key": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "lib", "realm.json"), `{"realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}, "realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}}`)
		},
		"Kelvin sign": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "rules", "web", "realm.json"), `{"realm": {"id": "dev.app.web", "title": "t", "version": "1.0.0", "Kind": "standard"}}`)
		},
		"long s": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "lib", "realm.json"), `{"realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}, "dependencieſ": []}`)
		},
		"upper case": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "lib", "realm.json"), `{"Realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}}`)
		},
		"keys that fold together": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "realm.json"), `{"realm": {"id": "dev.top"}, "sub_realms": [], "sub_realms ": [], "sub_Realms": ["rules"]}`)
		},
		"no config": func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, ".strspc", "config.yaml")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			dir := setupSourcesProject(t)
			setup(t, dir)
			_, out, err := runSources(t, "--from", dir)
			if err == nil {
				t.Fatalf("listed:\n%s", out)
			}
			if exitCodeOf(err) != exitConfig {
				t.Errorf("exit %d: %v", exitCodeOf(err), err)
			}
			if out != "" {
				t.Errorf("printed on failure:\n%s", out)
			}
		})
	}
}

func TestSourcesLocalLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	// A config that is a link inside the root: both are listed.
	dir := setupSourcesProject(t)
	cfg := filepath.Join(dir, ".strspc", "config.yaml")
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(dir, "ci", "strspc.yaml"), string(data))
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "ci", "strspc.yaml"), cfg); err != nil {
		t.Fatal(err)
	}
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !listsPath(got.Paths, ".strspc/config.yaml", sourceKindLink) || !listsPath(got.Paths, "ci/strspc.yaml", sourceKindLink+"_target") {
		t.Errorf("link not listed with its target: %+v", got.Paths)
	}

	// One that leads out of the root fails.
	outside := filepath.Join(t.TempDir(), "strspc.yaml")
	writeText(t, outside, string(data))
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, cfg); err != nil {
		t.Fatal(err)
	}
	if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
		t.Errorf("a link out of the root was accepted: %v\n%s", err, out)
	}

	// A rule source that is a link inside the root: check reads through it
	// here, so the link and its target are listed.
	dir = setupSourcesProject(t)
	if err := os.Symlink(filepath.Join(dir, "rules"), filepath.Join(dir, "rules-link")); err != nil {
		t.Fatal(err)
	}
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules-link/\n    scope: local\n")
	got, _, err = runSources(t, "--from", dir)
	if err != nil || !listsPath(got.Paths, "rules-link", sourceKindLink) || !listsPath(got.Paths, "rules", sourceKindLink+"_target") {
		t.Errorf("a linked source: %v %+v", err, got.Paths)
	}
	// A linked source that leads out of the root fails.
	dir = setupSourcesProject(t)
	elsewhere := filepath.Join(t.TempDir(), "rules")
	if err := os.Rename(filepath.Join(dir, "rules"), elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "rules")); err != nil {
		t.Fatal(err)
	}
	if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
		t.Errorf("a source linked out of the root was accepted: %v\n%s", err, out)
	}

	// The root itself may be reached through a link: paths stay relative.
	link := filepath.Join(t.TempDir(), "proj")
	dir = setupSourcesProject(t)
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	got, _, err = runSources(t, "--from", link)
	if err != nil || !listsPath(got.Paths, "rules", sourceKindRuleSource) {
		t.Errorf("through a linked root: %v %+v", err, got.Paths)
	}
}

// An absolute source inside the root is listed relative to it, and a path
// with a control character is written intact in both formats.
func TestSourcesLocalPathForms(t *testing.T) {
	dir := setupSourcesProject(t)
	writeRawCheckConfig(t, dir, "rules:\n  - source: "+filepath.ToSlash(filepath.Join(dir, "rules"))+"\n    scope: local\n")
	got, _, err := runSources(t, "--from", dir)
	if err != nil || !listsPath(got.Paths, "rules", sourceKindRuleSource) {
		t.Errorf("absolute source inside the root: %v %+v", err, got.Paths)
	}

	if runtime.GOOS == "windows" {
		return // no control characters in Windows file names
	}
	dir = setupSourcesProject(t)
	odd := "ru\tl\nes"
	if err := os.Rename(filepath.Join(dir, "rules"), filepath.Join(dir, odd)); err != nil {
		t.Fatal(err)
	}
	writeRawCheckConfig(t, dir, "rules:\n  - source: \"./ru\\tl\\nes/\"\n    scope: local\n")
	got, _, err = runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !listsPath(got.Paths, odd, sourceKindRuleSource) {
		t.Errorf("JSON lost the name: %+v", got.Paths)
	}
	out, err := testutil.ExecuteCommand(NewRootCmd(), "sources", "--local", "--from", dir, "--format", "nul")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields)%4 != 0 || !slices.Contains(fields, odd) {
		t.Errorf("NUL output: %q", out)
	}
}

func TestSourcesArgs(t *testing.T) {
	dir := setupSourcesProject(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"sources", "--from", dir}, "only --local"},
		{[]string{"sources", "--local", "--from", dir, "--for", "lint"}, "invalid --for"},
		{[]string{"sources", "--local", "--from", dir, "--format", "lines"}, "invalid --format"},
		{[]string{"sources", "--local", "--from", filepath.Join(dir, "nope")}, "resolving"},
	} {
		out, err := testutil.ExecuteCommand(NewRootCmd(), tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: %v", tc.args, err)
		}
		if out != "" {
			t.Errorf("%v printed %q", tc.args, out)
		}
	}
}

func TestCheckJSONKeys(t *testing.T) {
	for doc, ok := range map[string]bool{
		`{"a": {"b": [1, {"c": 2}]}, "d": "X"}`: true,
		`{"a": 1, "a": 2}`:                      false,
		`[{"a": 1}, {"A": 1}]`:                  false,
		`{"K": 1}`:                              false,
		`{"été": 1}`:                            true, // folds to no ASCII letter
		`{"a": `:                                false,
	} {
		if err := checkJSONKeys([]byte(doc)); (err == nil) != ok {
			t.Errorf("%s: %v", doc, err)
		}
	}
}

// A source with no realm.json takes its schemas from the nearest manifest
// above it: that one is listed, and none above it.
func TestSourcesLocalGoverningManifest(t *testing.T) {
	dir := setupSourcesProject(t)
	flat := filepath.Join(dir, "specs", "flat")
	writeInheritEntity(t, flat, "FLAT", "", inheritRule{id: "FLAT-001", state: "P"})
	writeText(t, filepath.Join(dir, "specs", "realm.json"), `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.specs", "title": "t", "version": "1.0.0"}}`)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./specs/flat/\n    scope: local\n")
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got.Paths, func(p sourcePath) bool { return p.Path == "specs/realm.json" })
	if i < 0 || got.Paths[i].Kind != sourceKindParent || !got.Paths[i].Exists {
		t.Errorf("the governing manifest isn't listed: %+v", got.Paths)
	}
	if listsPath(got.Paths, "realm.json", sourceKindParent) {
		t.Errorf("listed a probe above the governing manifest: %+v", got.Paths)
	}
	// check validates FLAT against it: corrupting anything else changes nothing.
	before := runCheckAndRefsQuiet(t, dir)
	writeText(t, filepath.Join(dir, "rules", "APP.json"), "{not json")
	if after := runCheckAndRefsQuiet(t, dir); after != before {
		t.Errorf("check read an unlisted file:\n%s\n%s", before, after)
	}

	// Without one, every realm.json up to the root is looked for.
	if err := os.Remove(filepath.Join(dir, "specs", "realm.json")); err != nil {
		t.Fatal(err)
	}
	got, _, err = runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"specs/realm.json", "realm.json"} {
		i := slices.IndexFunc(got.Paths, func(x sourcePath) bool { return x.Path == p })
		if i < 0 || got.Paths[i].Exists {
			t.Errorf("%s: %+v", p, got.Paths)
		}
	}
}

// runCheckAndRefsQuiet is runCheckAndRefs for check only.
func runCheckAndRefsQuiet(t *testing.T, dir string) string {
	t.Helper()
	out, err := runCheckCmd(t, dir, "--static-only", "--format", "json", "--no-cache")
	if err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	return out
}

// A remote dependency of a local dependency, reached through an inherits, is
// listed as remote and the listing succeeds.
func TestSourcesLocalRemoteBehindLocal(t *testing.T) {
	dir := setupSourcesProject(t)
	writeRealmManifest(t, filepath.Join(dir, "lib"), "dev.lib",
		`{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}`,
		`{"realm_id": "dev.far", "version": "1.0.0", "source": "github://acme/far@v1.0.0/rules"}`)
	writeInheritEntity(t, filepath.Join(dir, "lib"), "LIBX", "dev.far:FAR", inheritRule{id: "LIBX-001", state: "P"})
	writeInheritEntity(t, filepath.Join(dir, "rules"), "APPX", "dev.lib:LIBX", inheritRule{id: "APPX-001", state: "P"})
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got.Paths, func(p sourcePath) bool { return p.Path == "github://acme/far@v1.0.0/rules" })
	if i < 0 || got.Paths[i].Kind != sourceKindRemote || got.Paths[i].Origin != "lib/realm.json" {
		t.Errorf("the remote dependency of lib: %+v", got.Paths)
	}
}

// The resolver refuses a link in a realm tree, inside the root or out of it,
// so the listing fails as check does.
func TestSourcesLocalLinksUnderDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	for name, link := range map[string]func(t *testing.T, dir string){
		"inside the root, in the source": func(t *testing.T, dir string) {
			writeInheritEntity(t, filepath.Join(dir, "shared"), "SHR", "", inheritRule{id: "SHR-001", state: "P"})
			if err := os.Symlink(filepath.Join("..", "shared", "SHR.json"), filepath.Join(dir, "rules", "SHR.json")); err != nil {
				t.Fatal(err)
			}
		},
		"out of the root, in a dependency": func(t *testing.T, dir string) {
			out := filepath.Join(t.TempDir(), "X.json")
			writeText(t, out, "{}")
			if err := os.Symlink(out, filepath.Join(dir, "lib", "X.json")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setupSourcesProject(t)
			link(t, dir)
			if _, stdout, err := runSources(t, "--from", dir); err == nil || stdout != "" {
				t.Errorf("accepted: %v\n%s", err, stdout)
			}
			if _, err := runCheckCmd(t, dir, "--static-only", "--no-cache"); err == nil {
				t.Error("check accepts it: the listing should too")
			}
		})
	}
}

// A link under a listed directory that the resolver doesn't read, such as
// one to a directory of notes, is listed with its target when inside the
// root, and refused when out of it.
func TestSourcesLocalSweepsLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	dir := setupSourcesProject(t)
	l := &sourceLister{root: dir, given: dir, seen: map[string]bool{}}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		l.root = resolved
	}
	writeText(t, filepath.Join(dir, "notes", "n.md"), "x")
	if err := os.Symlink(filepath.Join("..", "notes"), filepath.Join(dir, "rules", "notes")); err != nil {
		t.Fatal(err)
	}
	if err := l.addLinksUnder(filepath.Join(dir, "rules")); err != nil {
		t.Fatal(err)
	}
	if !listsPath(l.paths, "rules/notes", sourceKindLink) || !listsPath(l.paths, "notes", sourceKindLink+"_target") {
		t.Errorf("%+v", l.paths)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "rules", "away")); err != nil {
		t.Fatal(err)
	}
	if err := l.addLinksUnder(filepath.Join(dir, "rules")); err == nil {
		t.Error("a link out of the root was accepted")
	}
}

// A config that gives a key twice is refused, as check refuses it.
func TestSourcesLocalDuplicateConfigKey(t *testing.T) {
	dir := setupSourcesProject(t)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nrules:\n  - source: ./lib/\n    scope: local\n")
	if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
		t.Errorf("a duplicate rules: key was accepted: %v\n%s", err, out)
	}
}

// Without --from, the working directory is the root, as for check.
func TestSourcesLocalWorkingDirectory(t *testing.T) {
	dir := setupSourcesProject(t)
	want, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	got, _, err := runSources(t)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Paths, want.Paths) {
		t.Errorf("from the working directory:\n%+v\nwant %+v", got.Paths, want.Paths)
	}
	// From a directory below the root there is no config, as for check.
	if err := os.Chdir(filepath.Join(dir, "rules")); err != nil {
		t.Fatal(err)
	}
	if _, out, err := runSources(t); err == nil || out != "" {
		t.Errorf("below the root: %v\n%s", err, out)
	}
}

// The evaluation cache decides what check reports for a rule it has a verdict
// for: .strspc/cache.db is listed, absent or not, with the files its store
// makes next to it. The drift guard of check --static-only can't see it, as
// only an evaluating run opens it; this one evaluates.
func TestSourcesLocalCoversTheEvaluationCache(t *testing.T) {
	dir := setupSourcesProject(t)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: global\nevaluator:\n  provider: claude\n  effort: low\nevaluate_on: [D, P, I]\n")
	diff := filepath.Join(dir, "change.diff")
	writeText(t, diff, checkDiff)
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{}}
	stubEvalProvider(t, p, nil)

	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".strspc/cache", ".strspc/cache.db", ".strspc/cache.db.recover.lock", ".strspc/cache.db.recover.tmp"} {
		i := slices.IndexFunc(got.Paths, func(x sourcePath) bool { return x.Path == name })
		if i < 0 || got.Paths[i].Kind != sourceKindCache || got.Paths[i].Exists {
			t.Errorf("%s: %+v", name, got.Paths)
		}
	}

	run := func() string {
		t.Helper()
		out, err := runCheckCmd(t, dir, "--diff-file", diff, "--format", "json")
		if err != nil {
			t.Fatalf("check: %v\n%s", err, out)
		}
		return out
	}
	_ = run()
	calls := p.callCount()
	if calls == 0 {
		t.Fatal("nothing was evaluated")
	}
	got, _, err = runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got.Paths, func(x sourcePath) bool { return x.Path == ".strspc/cache.db" })
	if i < 0 || !got.Paths[i].Exists {
		t.Fatalf("the evaluation cache isn't listed as there: %+v", got.Paths)
	}
	// Served from the cache: check read it.
	_ = run()
	if p.callCount() != calls {
		t.Fatalf("the second run evaluated again (%d calls, then %d)", calls, p.callCount())
	}
	// What a tree holds there changes the run: replacing it makes check
	// evaluate again, so leaving it unlisted would let a tree decide.
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "cache.db"), []byte("not a store"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = run()
	if p.callCount() == calls {
		t.Error("check didn't read the evaluation cache")
	}
}

// A Windows junction under a listed directory is judged as a link: listed
// with its real target inside the root, refused out of it. A junction whose
// target can't be told for certain is refused, never listed as inside.
func TestSourcesLocalJunctions(t *testing.T) {
	dir := setupSourcesProject(t)
	l := &sourceLister{root: dir, given: dir, seen: map[string]bool{}}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		l.root = resolved
	}
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeJunction(t, filepath.Join(dir, "rules", "notes"), filepath.Join(l.root, "notes"))
	if err := l.addLinksUnder(filepath.Join(dir, "rules")); err == nil {
		if !listsPath(l.paths, "rules/notes", sourceKindLink) || !listsPath(l.paths, "notes", sourceKindLink+"_target") {
			t.Errorf("the junction's target isn't its real one: %+v", l.paths)
		}
	} else {
		t.Logf("refused: %v", err)
	}
	if listsPath(l.paths, "rules/notes", sourceKindLink+"_target") {
		t.Errorf("the junction is listed as its own target: %+v", l.paths)
	}

	makeJunction(t, filepath.Join(dir, "rules", "away"), t.TempDir())
	if err := l.addLinksUnder(filepath.Join(dir, "rules")); err == nil {
		t.Errorf("a junction out of the root was accepted: %+v", l.paths)
	}
}

// The target of a link is resolved, and one that leads to itself refused.
func TestLinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(dir, "rel")); err != nil {
		t.Fatal(err)
	}
	if got, err := linkTarget(filepath.Join(dir, "rel")); err != nil || got != filepath.Join(dir, "a") {
		t.Errorf("relative link: %q, %v", got, err)
	}
	if _, err := linkTarget(filepath.Join(dir, "a")); err == nil {
		t.Error("a directory was read as a link")
	}
	if err := os.Symlink("loop", filepath.Join(dir, "loop")); err != nil {
		t.Fatal(err)
	}
	if _, err := linkTarget(filepath.Join(dir, "loop")); err == nil {
		t.Error("a link to itself was resolved")
	}
}

// The target a link names is taken as it is only when it says all there is
// to say: on Windows a drive-absolute path, after a junction's \??\ prefix.
func TestResolveLinkTarget(t *testing.T) {
	link := filepath.Join("base", "dir", "link")
	for _, tc := range []struct {
		target  string
		windows bool
		want    string // "" for refused
	}{
		{`\??\C:\repo\notes`, true, filepath.Clean(`C:\repo\notes`)},
		{`C:\repo\notes`, true, filepath.Clean(`C:\repo\notes`)},
		{`notes`, true, filepath.Join(filepath.Dir(link), "notes")},
		{`\notes`, true, ""},
		{`/notes`, true, ""},
		{`C:notes`, true, ""},
		{`\??\Volume{0a1b2c3d-0000-0000-0000-000000000000}\x`, true, ""},
		{`\\?\Volume{0a1b2c3d-0000-0000-0000-000000000000}\x`, true, ""},
		{`\??\UNC\server\share\x`, true, ""},
		{`\\server\share\x`, true, ""},
		{`/abs/notes`, false, filepath.Clean("/abs/notes")},
		{`notes`, false, filepath.Join(filepath.Dir(link), "notes")},
	} {
		got, err := resolveLinkTarget(link, tc.target, tc.windows)
		switch {
		case tc.want == "" && err == nil:
			t.Errorf("%q (windows %v): accepted as %q", tc.target, tc.windows, got)
		case tc.want != "" && (err != nil || got != tc.want):
			t.Errorf("%q (windows %v): %q, %v; want %q", tc.target, tc.windows, got, err, tc.want)
		}
	}
}

// SEC-006: a manifest or config its schema refuses is refused, as check
// refuses it, when the schema is at hand without the network.
func TestSourcesLocalValidatesAgainstSchemas(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, dir string){
		"dependency manifest": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "lib", "realm.json"), `{"realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}, "dependencies": [{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}]}`)
		},
		"sub-realm manifest": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "rules", "web", "realm.json"), `{"realm": {"id": "dev.app.web", "title": "t", "version": "1.0.0"}}`)
		},
		"parent manifest": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "realm.json"), `{"realm": {"id": "dev.top"}}`)
		},
		"config": func(t *testing.T, dir string) {
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: sideways\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setupSourcesProject(t)
			setup(t, dir)
			_, out, err := runSources(t, "--from", dir)
			if err == nil || out != "" {
				t.Fatalf("accepted: %v\n%s", err, out)
			}
			if !strings.Contains(err.Error(), "validating") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// A source or dependency that isn't local must be a github:// reference
// check would fetch: another scheme or a malformed one is refused, as check
// refuses it.
func TestSourcesLocalRefusesBadRemotes(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, dir string){
		"config, another scheme": func(t *testing.T, dir string) {
			writeRawCheckConfig(t, dir, "rules:\n  - source: https://example.com/rules\n    scope: global\n  - source: ./rules/\n    scope: local\n")
		},
		"config, malformed github": func(t *testing.T, dir string) {
			writeRawCheckConfig(t, dir, "rules:\n  - source: github://acme\n    scope: global\n  - source: ./rules/\n    scope: local\n")
		},
		"manifest, malformed github": func(t *testing.T, dir string) {
			writeText(t, filepath.Join(dir, "rules", "realm.json"), `{"$schema": "./_schema/realm.v1.schema.json",
  "realm": {"id": "dev.app", "title": "t", "version": "1.0.0"}, "sub_realms": ["web"],
  "dependencies": [{"realm_id": "dev.lib", "version": "1.0.0", "source": "../lib/"}, {"realm_id": "dev.x", "version": "1.0.0", "source": "github://acme"}]}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setupSourcesProject(t)
			setup(t, dir)
			if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
				t.Errorf("accepted: %v\n%s", err, out)
			}
		})
	}
	if isUnfetchedRemote(&result.Diagnostic{Code: "RR012", Path: "github://acme"}) {
		t.Error("a malformed reference passes for an unfetched remote")
	}
	if !isUnfetchedRemote(&result.Diagnostic{Code: "RR012", Path: "github://acme/specs@v1.0.0/rules"}) {
		t.Error("a valid reference isn't an unfetched remote")
	}
}

// Every hop of a chain of links is listed.
func TestSourcesLocalLinkChain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	dir := setupSourcesProject(t)
	cfg := filepath.Join(dir, ".strspc", "config.yaml")
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(dir, "ci", "real.yaml"), string(data))
	if err := os.Symlink("real.yaml", filepath.Join(dir, "ci", "hop.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "ci", "hop.yaml"), cfg); err != nil {
		t.Fatal(err)
	}
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ path, kind string }{
		{".strspc/config.yaml", sourceKindLink},
		{"ci/hop.yaml", sourceKindLink},
		{"ci/real.yaml", sourceKindLink + "_target"},
	} {
		if !listsPath(got.Paths, want.path, want.kind) {
			t.Errorf("missing %s %s: %+v", want.kind, want.path, got.Paths)
		}
	}
	// A hop that leaves the root fails the listing.
	if err := os.Remove(filepath.Join(dir, "ci", "hop.yaml")); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "real.yaml")
	writeText(t, out, string(data))
	if err := os.Symlink(out, filepath.Join(dir, "ci", "hop.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, stdout, err := runSources(t, "--from", dir); err == nil || stdout != "" {
		t.Errorf("a chain leaving the root was accepted: %v\n%s", err, stdout)
	}
}

// A dependency's sub-realms are listed with their manifests, which are
// checked like the others.
func TestSourcesLocalDependencySubRealms(t *testing.T) {
	dir := setupSourcesProject(t)
	writeText(t, filepath.Join(dir, "lib", "realm.json"), `{"$schema": "./_schema/realm.v1.schema.json",
  "realm": {"id": "dev.lib", "title": "t", "version": "1.0.0"}, "sub_realms": ["core"],
  "dependencies": [{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}]}`)
	writeText(t, filepath.Join(dir, "lib", "core", "realm.json"), `{"$schema": "../_schema/realm.v1.schema.json",
  "realm": {"id": "dev.lib.core", "title": "t", "version": "1.0.0"}}`)
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !listsPath(got.Paths, "lib/core", sourceKindSubRealm) || !listsPath(got.Paths, "lib/core/realm.json", sourceKindManifest) {
		t.Errorf("%+v", got.Paths)
	}
	writeText(t, filepath.Join(dir, "lib", "core", "realm.json"), `{"$schema": "../_schema/realm.v1.schema.json",
  "realm": {"id": "dev.lib.core", "title": "t", "version": "1.0.0", "\u212aind": "standard"}}`)
	if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
		t.Errorf("a folded key in a dependency sub-realm was accepted: %v\n%s", err, out)
	}
	if err := os.RemoveAll(filepath.Join(dir, "lib", "core")); err != nil {
		t.Fatal(err)
	}
	if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
		t.Errorf("a missing dependency sub-realm was accepted: %v\n%s", err, out)
	}
}

// A diagnostic of resolving a dependency's own dependencies fails the
// listing, unless it only says a remote wasn't fetched.
func TestSourcesLocalDependencyDiagnostics(t *testing.T) {
	dir := setupSourcesProject(t)
	// base holds ACCT too: resolving lib's dependencies reports the clash.
	writeInheritEntity(t, filepath.Join(dir, "base"), "ACCT", "", inheritRule{id: "ACCT-009", state: "P"})
	if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
		t.Errorf("a dependency's resolution error was dropped: %v\n%s", err, out)
	}
}

// The offline resolution refuses a remote source check couldn't fetch on its
// own, whoever runs it: not only through the lister.
func TestOfflineResolutionRefusesBadRemotes(t *testing.T) {
	for _, source := range []string{"https://example.com/rules", "github://acme"} {
		dir := setupSourcesProject(t)
		r := &checkRun{
			ctx: t.Context(), out: io.Discard, errOut: io.Discard, cwd: dir, offline: true,
			entries: []ruleresolve.SourceEntry{{Source: source, Scope: ruleresolve.ScopeGlobal}, {Source: "./rules/", Scope: ruleresolve.ScopeLocal}},
		}
		err := r.resolveSources()
		if err == nil || exitCodeOf(err) != exitConfig {
			t.Errorf("%s: %v", source, err)
		}
	}
	// A valid reference is left out, not refused.
	dir := setupSourcesProject(t)
	r := &checkRun{
		ctx: t.Context(), out: io.Discard, errOut: io.Discard, cwd: dir, offline: true,
		entries: []ruleresolve.SourceEntry{{Source: "github://acme/specs@v1.0.0/rules", Scope: ruleresolve.ScopeGlobal}, {Source: "./rules/", Scope: ruleresolve.ScopeLocal}},
	}
	if err := r.resolveSources(); err != nil {
		t.Errorf("a valid remote: %v", err)
	}
}

// A dependency's dependency that no inherits or extends note names isn't read
// by check: a malformed or unsupported one is neither refused nor listed.
func TestSourcesLocalUnusedDependencyOfDependency(t *testing.T) {
	dir := setupSourcesProject(t)
	writeRealmManifest(t, filepath.Join(dir, "lib"), "dev.lib",
		`{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}`,
		`{"realm_id": "dev.unused", "version": "1.0.0", "source": "https://example.com/unused"}`,
		`{"realm_id": "dev.idle", "version": "1.0.0", "source": "github://acme/idle@v1.0.0/rules"}`)
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range got.Paths {
		if strings.Contains(p.Path, "example.com") || strings.Contains(p.Path, "acme/idle") {
			t.Errorf("listed a dependency check doesn't read: %+v", p)
		}
	}
	// check accepts the same tree.
	if out, err := runCheckCmd(t, dir, "--static-only", "--no-cache"); err != nil {
		t.Errorf("check refuses it: %v\n%s", err, out)
	}
	// Named by an inherits, the bad one is refused, as check refuses it.
	writeInheritEntity(t, filepath.Join(dir, "lib"), "LUSE", "dev.unused:X", inheritRule{id: "LUSE-001", state: "P"})
	writeInheritEntity(t, filepath.Join(dir, "rules"), "AUSE", "dev.lib:LUSE", inheritRule{id: "AUSE-001", state: "P"})
	if _, out, err := runSources(t, "--from", dir); err == nil || out != "" {
		t.Errorf("a needed bad dependency was accepted: %v\n%s", err, out)
	}
}

// Before resolving, check reads the realm.json of every local dependency,
// transitively, whatever names it (checkDependencySources): a dependency of
// a dependency that nothing inherits from is listed by its manifest, present
// or not, and what that manifest says changes check's outcome.
func TestSourcesLocalUnusedLocalDependencyOfDependency(t *testing.T) {
	dir := setupSourcesProject(t)
	writeRealmManifest(t, filepath.Join(dir, "lib"), "dev.lib",
		`{"realm_id": "dev.base", "version": "1.0.0", "source": "../base/"}`,
		`{"realm_id": "dev.extra", "version": "1.0.0", "source": "../extra/"}`)
	writeRealmManifest(t, filepath.Join(dir, "extra"), "dev.extra")
	got, _, err := runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got.Paths, func(p sourcePath) bool { return p.Path == "extra/realm.json" })
	if i < 0 || got.Paths[i].Kind != sourceKindDepProbe || !got.Paths[i].Exists || got.Paths[i].Origin != "lib/realm.json" {
		t.Fatalf("extra/realm.json: %+v", got.Paths)
	}
	if listsPath(got.Paths, "extra", sourceKindDependency) {
		t.Errorf("listed the whole of extra, of which check reads the manifest only: %+v", got.Paths)
	}
	if out, err := runCheckCmd(t, dir, "--static-only", "--no-cache"); err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	// check reads it: a source it refuses there fails check.
	writeRealmManifest(t, filepath.Join(dir, "extra"), "dev.extra", `{"realm_id": "dev.bad", "version": "1.0.0", "source": "..\\\\bad"}`)
	if _, err := runCheckCmd(t, dir, "--static-only", "--no-cache"); err == nil {
		t.Error("check doesn't read extra/realm.json: it shouldn't be listed")
	}

	// Absent, it is still listed, as check looks for it.
	if err := os.RemoveAll(filepath.Join(dir, "extra")); err != nil {
		t.Fatal(err)
	}
	got, _, err = runSources(t, "--from", dir)
	if err != nil {
		t.Fatal(err)
	}
	i = slices.IndexFunc(got.Paths, func(p sourcePath) bool { return p.Path == "extra/realm.json" })
	if i < 0 || got.Paths[i].Exists {
		t.Errorf("absent extra/realm.json: %+v", got.Paths)
	}
}

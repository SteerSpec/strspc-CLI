package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
)

// branches returns a branchExists that knows names.
func branches(names ...string) func(string) (bool, error) {
	return func(b string) (bool, error) { return slices.Contains(names, b), nil }
}

func writeConfig(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".strspc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "config.yaml"), []byte("rules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// wantsOf returns the variables a plan sets and those it reads, as
// name=value.
func wantsOf(t *testing.T, p *gatePlan) (set, used map[string]string) {
	t.Helper()
	set, used = map[string]string{}, map[string]string{}
	for _, w := range p.wants {
		if w.set != "" {
			set[w.name] = w.set
		}
		if w.used {
			used[w.name] = w.value
		}
	}
	return set, used
}

func TestDeriveGateKinds(t *testing.T) {
	cases := []struct {
		name     string
		realm    bool
		config   bool
		branches []string
		wantSet  map[string]string
		suggest  bool // develop promotes into main: suggested, never set
		wantKind string
	}{
		{
			name: "realm with config and develop", realm: true, config: true, branches: []string{"main", "develop"},
			wantSet: map[string]string{}, wantKind: ciKindRealm, suggest: true,
		},
		{
			name: "realm without config or develop", realm: true, branches: []string{"main"},
			wantSet: map[string]string{"STRSPC_CHECK": "false"}, wantKind: ciKindRealm,
		},
		{
			name: "consumer with develop", config: true, branches: []string{"main", "develop"},
			wantSet: map[string]string{"STRSPC_LINT": "false"}, wantKind: ciKindConsumer, suggest: true,
		},
		{
			name: "consumer, develop without main", config: true, branches: []string{"develop"},
			wantSet: map[string]string{"STRSPC_LINT": "false"}, wantKind: ciKindConsumer,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.realm {
				writeGateRealm(t, dir)
			}
			if tc.config {
				writeConfig(t, dir)
			}
			p, err := deriveGate(context.Background(), dir, branches(tc.branches...), "")
			if err != nil {
				t.Fatal(err)
			}
			if p.kind != tc.wantKind {
				t.Errorf("kind = %s, want %s", p.kind, tc.wantKind)
			}
			set, used := wantsOf(t, p)
			if fmt.Sprint(set) != fmt.Sprint(tc.wantSet) {
				t.Errorf("set = %v, want %v", set, tc.wantSet)
			}
			if _, ok := used["STRSPC_RULES_PATH"]; ok != tc.realm {
				t.Errorf("STRSPC_RULES_PATH used = %v in a realm=%v repository", ok, tc.realm)
			}
			// No caller says anything of refs, the CLI pin or the
			// evaluator: those are kept as an admin set them.
			for _, name := range []string{"STRSPC_REFS", "STRSPC_REFS_EXCLUDE", "STRSPC_CLI_VERSION", "STRSPC_REQUIRE_EVALUATOR"} {
				if !p.want(name).free {
					t.Errorf("%s isn't kept: %+v", name, *p.want(name))
				}
			}
			// The release branch is never derived: without
			// --release-branch it is kept, and develop is only suggested.
			if !p.want("STRSPC_RELEASE_BRANCH").free {
				t.Errorf("STRSPC_RELEASE_BRANCH = %+v", *p.want("STRSPC_RELEASE_BRANCH"))
			}
			if got := len(p.notes) == 1 && strings.Contains(p.notes[0], "--release-branch develop only if branch rules require a pull request"); got != tc.suggest {
				t.Errorf("notes = %v", p.notes)
			}
			if p.ungated {
				t.Error("ungated")
			}
		})
	}
}

// A repository with neither a realm nor a config isn't gated by anything.
func TestDeriveGateNothingToGate(t *testing.T) {
	p, err := deriveGate(context.Background(), t.TempDir(), branches(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !p.ungated || len(p.notes) != 1 || !strings.Contains(p.notes[0], "would check nothing") {
		t.Errorf("ungated %v, notes = %v", p.ungated, p.notes)
	}
}

const gateCallerYAML = `name: ci
on: [pull_request]
jobs:
  rules:
    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@v1
    with:
      path: specs/
      core: true
      refs: true
      refs-allow-state: ""
      refs-exclude: docs/old/**,CHANGELOG.md
      cli-version: 1.48.0
      diff: ${{ github.head_ref != 'develop' }}
  check:
    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1
    with:
      cli-version: ${{ vars.PIN }}
      require-evaluator: false
`

// The inputs of hand-written callers become variables.
func TestDeriveGateCallerInputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "specs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "specs", "realm.json"), []byte(validGateManifest("dev.example.app")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir)
	writeWorkflow(t, dir, "ci.yml", gateCallerYAML)
	p, err := deriveGate(context.Background(), dir, branches("main"), "")
	if err != nil {
		t.Fatal(err)
	}
	set, _ := wantsOf(t, p)
	want := map[string]string{
		"STRSPC_RULES_PATH": "specs/", "STRSPC_CORE": "true", "STRSPC_REFS": "true",
		"STRSPC_REFS_ALLOW_STATE": "none", "STRSPC_REFS_EXCLUDE": "docs/old/**,CHANGELOG.md",
		"STRSPC_CLI_VERSION": "1.48.0", "STRSPC_REQUIRE_EVALUATOR": "false",
	}
	if fmt.Sprint(set) != fmt.Sprint(want) {
		t.Errorf("set = %v\nwant  %v", set, want)
	}
}

// The core realm's manifest sets STRSPC_CORE without a core input.
func TestDeriveGateCoreRealm(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules", "realm.json"), []byte(`{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "`+coreRealmID+`", "title": "Core", "version": "1.29.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := deriveGate(context.Background(), dir, branches(), "")
	if err != nil {
		t.Fatal(err)
	}
	if w := p.want("STRSPC_CORE"); w.set != "true" {
		t.Errorf("STRSPC_CORE = %+v", w)
	}
}

func TestDeriveGateRefusals(t *testing.T) {
	cases := map[string]struct{ yaml, want string }{
		"different pins": {
			"jobs:\n  a:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@v1\n    with:\n      cli-version: 1.0.0\n" +
				"  b:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    with:\n      cli-version: 1.1.0\n",
			"pin different strspc releases",
		},
		"a pin that isn't a release": {
			"jobs:\n  a:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    with:\n      cli-version: v1.0.0\n",
			"STRSPC_CLI_VERSION would be",
		},
		"an exclude with a shell character": {
			"jobs:\n  a:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    with:\n      refs: true\n      refs-exclude: \"$(id)\"\n",
			"STRSPC_REFS_EXCLUDE would be",
		},
		"callers that disagree on refs": {
			"jobs:\n  a:\n    uses: SteerSpec/.github/.github/workflows/strspc-lint.yml@v1\n    with:\n      refs: true\n" +
				"  b:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    with:\n      refs: false\n      require-evaluator: ${{ vars.X }}\n",
			"different refs inputs",
		},
		"callers that disagree on the evaluator": {
			"jobs:\n  a:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    with:\n      require-evaluator: true\n" +
				"  b:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    with:\n      require-evaluator: false\n",
			"different require-evaluator inputs",
		},
		"an allow-state that isn't one": {
			"jobs:\n  a:\n    uses: SteerSpec/.github/.github/workflows/strspc-check.yml@v1\n    with:\n      refs: true\n      refs-allow-state: Q\n",
			"STRSPC_REFS_ALLOW_STATE would be",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeConfig(t, dir)
			writeWorkflow(t, dir, "ci.yml", tc.yaml)
			_, err := deriveGate(context.Background(), dir, branches(), "")
			if err == nil {
				t.Fatal("want an error")
			}
			testutil.AssertContains(t, err.Error(), tc.want)
		})
	}
}

func TestValidGatePath(t *testing.T) {
	for v, want := range map[string]bool{
		"rules/": true, "rules": true, "a/b/": true, "../rules": false, "a/../b": false,
		"/rules": false, "": false, "a b": false, ".": true,
	} {
		if got := validGatePath(v); got != want {
			t.Errorf("validGatePath(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestGitHubRemote(t *testing.T) {
	for u, want := range map[string]string{
		"https://github.com/acme/specs.git": "acme/specs",
		"https://github.com/acme/specs":     "acme/specs",
		"git@github.com:acme/specs.git":     "acme/specs",
		"ssh://git@github.com/acme/specs":   "acme/specs",
		"https://gitlab.com/acme/specs":     "",
		"https://github.com/acme/..":        "",
	} {
		dir := t.TempDir()
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", u}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		got, err := detectGitHubRepo(dir)
		if want == "" {
			if err == nil {
				t.Errorf("%s: want an error, got %s", u, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %s", u, got, err, want)
		}
	}
	if _, err := detectGitHubRepo(t.TempDir()); err == nil {
		t.Error("a directory without origin gave a repository")
	}
}

func TestCIGatePrint(t *testing.T) {
	dir := t.TempDir()
	writeGateRealm(t, dir)
	writeWorkflow(t, dir, "ci.yml", strings.Replace(gateCallerYAML, "path: specs/", "path: rules/", 1))
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "gate", dir, "--repo", "acme/specs")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"for acme/specs, a realm repository",
		"gh variable set STRSPC_CORE --repo acme/specs --body true",
		"gh variable set STRSPC_CHECK --repo acme/specs --body false",
		"gh variable set STRSPC_REFS_EXCLUDE --repo acme/specs --body 'docs/old/**,CHANGELOG.md'",
		"STRSPC_RELEASE_BRANCH     -          keep",
		"an org admin's step",
	} {
		testutil.AssertContains(t, out, want)
	}
	if strings.Contains(out, "STRSPC_RULES_PATH --repo") {
		t.Error("printed a command for a variable that keeps its default")
	}

	// A consumer with a config needs only STRSPC_LINT=false.
	dir = t.TempDir()
	writeConfig(t, dir)
	out, err = testutil.ExecuteCommand(NewRootCmd(), "ci", "gate", dir, "--repo", "acme/app")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "not read for this repository: STRSPC_RULES_PATH, STRSPC_CORE")
	testutil.AssertContains(t, out, "gh variable set STRSPC_LINT --repo acme/app --body false")

	// With no realm and no config, nothing is to be set: the plan would turn
	// the gate off.
	out, err = testutil.ExecuteCommand(NewRootCmd(), "ci", "gate", t.TempDir(), "--repo", "acme/app")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "Nothing to set: the gate would check nothing.")
	if strings.Contains(out, "gh variable set") {
		t.Errorf("printed commands that would ungate the repository:\n%s", out)
	}
}

func TestCIGateArgs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--apply", "--check", "--repo", "a/b"}, "exclude each other"},
		{[]string{"--repo", "a/b/c"}, "invalid --repo"},
		{[]string{"--repo", "-x/b"}, "invalid --repo"},
		{[]string{t.TempDir()}, "no origin remote"},
	} {
		_, err := testutil.ExecuteCommand(NewRootCmd(), append([]string{"ci", "gate"}, tc.args...)...)
		if err == nil {
			t.Errorf("%v: want an error", tc.args)
			continue
		}
		testutil.AssertContains(t, err.Error(), tc.want)
	}
}

// fakeVarsAPI serves the variables and branches of SteerSpec/demo.
type fakeVarsAPI struct {
	mu       sync.Mutex
	vars     map[string]string
	branches []string
	// prBranches are the branches a pull_request rule covers.
	prBranches  []string
	rulesStatus int // when set, the rules of a branch can't be read
	writes      []string
	status      int // when set, every request fails with it
}

func (f *fakeVarsAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status != 0 {
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
		return
	}
	if r.Header.Get("Authorization") != "Bearer test-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	const base = "/repos/SteerSpec/demo"
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == base+"/actions/variables":
		names := sortedKeys(f.vars)
		page := 1
		_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
		lo, hi := min((page-1)*30, len(names)), min(page*30, len(names))
		type v struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		body := struct {
			TotalCount int `json:"total_count"`
			Variables  []v `json:"variables"`
		}{TotalCount: len(names), Variables: []v{}}
		for _, n := range names[lo:hi] {
			body.Variables = append(body.Variables, v{n, f.vars[n]})
		}
		_ = json.NewEncoder(w).Encode(body)
	case r.Method == http.MethodGet && strings.HasPrefix(p, base+"/rules/branches/"):
		if f.rulesStatus != 0 {
			w.WriteHeader(f.rulesStatus)
			_, _ = io.WriteString(w, `{"message":"Server Error"}`)
			return
		}
		if slices.Contains(f.prBranches, strings.TrimPrefix(p, base+"/rules/branches/")) {
			_, _ = io.WriteString(w, `[{"type":"deletion"},{"type":"pull_request","parameters":{}}]`)
			return
		}
		_, _ = io.WriteString(w, `[{"type":"deletion"}]`)
	case r.Method == http.MethodGet && strings.HasPrefix(p, base+"/branches/"):
		if slices.Contains(f.branches, strings.TrimPrefix(p, base+"/branches/")) {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodPost && p == base+"/actions/variables":
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.vars[b["name"]] = b["value"]
		f.writes = append(f.writes, "POST "+b["name"]+"="+b["value"])
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPatch && strings.HasPrefix(p, base+"/actions/variables/"):
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		name := strings.TrimPrefix(p, base+"/actions/variables/")
		f.vars[name] = b["value"]
		f.writes = append(f.writes, "PATCH "+name+"="+b["value"])
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete && strings.HasPrefix(p, base+"/actions/variables/"):
		name := strings.TrimPrefix(p, base+"/actions/variables/")
		delete(f.vars, name)
		f.writes = append(f.writes, "DELETE "+name)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func startFakeVarsAPI(t *testing.T, f *fakeVarsAPI) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	old := githubAPIBase
	githubAPIBase = srv.URL
	t.Cleanup(func() { githubAPIBase = old })
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("GH_TOKEN", "")
}

func runGate(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	return testutil.ExecuteCommand(NewRootCmd(), append([]string{"ci", "gate", dir, "--repo", "SteerSpec/demo"}, args...)...)
}

func TestCIGateCheck(t *testing.T) {
	dir := t.TempDir()
	writeGateRealm(t, dir)
	writeConfig(t, dir)

	// Matching: develop promotes into main.
	f := &fakeVarsAPI{vars: map[string]string{"STRSPC_RELEASE_BRANCH": "develop", "STRSPC_CORE": "false", "OTHER": "x"}, branches: []string{"main", "develop"}, prBranches: []string{"develop"}}
	startFakeVarsAPI(t, f)
	out, err := runGate(t, dir, "--check")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "match the repository")

	// STRSPC_LINT=false in a realm repository is a mismatch and a
	// contradiction.
	f.vars["STRSPC_LINT"] = "false"
	out, err = runGate(t, dir, "--check")
	if err == nil || exitCodeOf(err) != exitViolations {
		t.Fatalf("want exit 1, got %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "mismatch: STRSPC_LINT is false (false), want true")
	testutil.AssertContains(t, out, "contradiction: STRSPC_LINT=false in a realm repository")
	testutil.AssertContains(t, err.Error(), "1 mismatch(es) and 1 contradiction(s)")
	if len(f.writes) != 0 {
		t.Errorf("--check wrote: %v", f.writes)
	}

	// A release branch that doesn't exist.
	delete(f.vars, "STRSPC_LINT")
	f.vars["STRSPC_RELEASE_BRANCH"] = "release"
	out, err = runGate(t, dir, "--check")
	if err == nil {
		t.Fatalf("want an error\n%s", out)
	}
	testutil.AssertContains(t, out, "STRSPC_RELEASE_BRANCH names release, which isn't a branch")

	// Both jobs off and no refs: ungated.
	f.vars = map[string]string{"STRSPC_LINT": "false", "STRSPC_CHECK": "false", "STRSPC_RELEASE_BRANCH": "develop"}
	out, _ = runGate(t, dir, "--check")
	testutil.AssertContains(t, out, "the gate checks nothing")
}

func TestCIGateApply(t *testing.T) {
	dir := t.TempDir()
	writeGateRealm(t, dir)
	// No config, so STRSPC_CHECK=false is wanted. STRSPC_LINT=false must go,
	// STRSPC_RELEASE_BRANCH=dev is patched, STRSPC_CORE=false already has
	// the default's effect and stays.
	f := &fakeVarsAPI{
		vars:       map[string]string{"STRSPC_LINT": "false", "STRSPC_RELEASE_BRANCH": "develop", "STRSPC_CORE": "false"},
		branches:   []string{"main", "develop"},
		prBranches: []string{"develop"},
	}
	for i := range 40 { // more than one page
		f.vars[fmt.Sprintf("OTHER_%02d", i)] = "x"
	}
	startFakeVarsAPI(t, f)
	out, err := runGate(t, dir, "--apply")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := []string{"DELETE STRSPC_LINT", "POST STRSPC_CHECK=false"}
	if fmt.Sprint(f.writes) != fmt.Sprint(want) {
		t.Errorf("writes = %v, want %v", f.writes, want)
	}
	testutil.AssertContains(t, out, "STRSPC_CHECK: (unset) → false")
	testutil.AssertContains(t, out, "STRSPC_LINT: false → (unset)")
	testutil.AssertContains(t, out, "2 variable(s) of SteerSpec/demo changed")

	// A second run finds nothing to change and writes nothing.
	f.writes = nil
	out, err = runGate(t, dir, "--apply")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.writes) != 0 {
		t.Errorf("unchanged variables were written: %v", f.writes)
	}
	testutil.AssertContains(t, out, "already match")
	if out, err := runGate(t, dir, "--check"); err != nil {
		t.Errorf("--check after --apply: %v\n%s", err, out)
	}
}

func TestCIGateAPIErrors(t *testing.T) {
	dir := t.TempDir()
	writeGateRealm(t, dir)
	f := &fakeVarsAPI{vars: map[string]string{}, status: http.StatusUnauthorized}
	startFakeVarsAPI(t, f)
	_, err := runGate(t, dir, "--check")
	if err == nil || exitCodeOf(err) != exitConfig {
		t.Fatalf("want exit 2, got %v", err)
	}
	testutil.AssertContains(t, err.Error(), "must be able to manage the Actions variables")

	// Without a token the hint says how to give one.
	f.status = 0
	t.Setenv("GITHUB_TOKEN", "")
	_, err = runGate(t, dir, "--apply")
	if err == nil {
		t.Fatal("want an error")
	}
	testutil.AssertContains(t, err.Error(), "set GITHUB_TOKEN or GH_TOKEN")

	// A write that fails stops --apply with exit 2.
	t.Setenv("GITHUB_TOKEN", "test-token")
	failWrites := &failingWrites{fakeVarsAPI: &fakeVarsAPI{vars: map[string]string{}, branches: []string{"main", "develop"}}}
	srv := httptest.NewServer(failWrites)
	t.Cleanup(srv.Close)
	githubAPIBase = srv.URL
	_, err = runGate(t, dir, "--apply")
	if err == nil || exitCodeOf(err) != exitConfig {
		t.Fatalf("want exit 2, got %v", err)
	}
	testutil.AssertContains(t, err.Error(), "setting STRSPC_CHECK")
}

// failingWrites refuses every write.
type failingWrites struct{ *fakeVarsAPI }

func (f *failingWrites) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"Resource not accessible by integration"}`)
		return
	}
	f.fakeVarsAPI.ServeHTTP(w, r)
}

// A workflow written by an earlier ci init, with the notice that doesn't
// name strspc-required.yml, is still one ci update rewrites, not a hand
// edit, and doctor reports the notice as outdated.
func TestCIUpdateReplacesOldNotice(t *testing.T) {
	for realm, wf := range map[bool]string{true: lintWF, false: checkWF} {
		dir := ciInitRepo(t, realm)
		path := filepath.Join(dir, filepath.FromSlash(wf))
		cur := readFile(t, path)
		old := strings.Replace(cur, prHeadNotice, prHeadNoticeV1, 1)
		if old == cur {
			t.Fatal("the notice wasn't replaced")
		}
		if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
			t.Fatal(err)
		}

		fakeDoctorHost(t)
		report, _ := runDoctorJSON(t, dir)
		c := assertDoctorStatus(t, report, "ci.notice", wf, doctorWarn)
		testutil.AssertContains(t, c.Message, "earlier notice")

		out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir)
		if err != nil {
			t.Fatalf("ci update refused the old notice: %v\n%s", err, out)
		}
		if got := readFile(t, path); got != cur {
			t.Errorf("ci update wrote:\n%s\nwant:\n%s", got, cur)
		}

		// The old notice with a line of it changed is a hand edit.
		edited := strings.Replace(old, "#   - code-owner review of .github/\n", "#   - code-owner review of docs/\n", 1)
		if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "update", dir); err == nil {
			t.Error("ci update rewrote an edited old notice")
		}
	}
}

// Variables the repository's files say nothing about are the admins': a
// silent caller neither fails --check nor makes --apply touch them.
func TestCIGateKeepsWhatCallersDontSay(t *testing.T) {
	dir := t.TempDir()
	writeGateRealm(t, dir)
	writeConfig(t, dir)
	f := &fakeVarsAPI{
		vars:       map[string]string{"STRSPC_REFS": "true", "STRSPC_REFS_EXCLUDE": "x/**", "STRSPC_CLI_VERSION": "1.40.0", "STRSPC_REQUIRE_EVALUATOR": "false", "STRSPC_RELEASE_BRANCH": "release"},
		branches:   []string{"main", "release"},
		prBranches: []string{"release"},
	}
	startFakeVarsAPI(t, f)
	if out, err := runGate(t, dir, "--check"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := runGate(t, dir, "--apply")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.writes) != 0 {
		t.Errorf("--apply wrote variables no file decides: %v", f.writes)
	}
	testutil.AssertContains(t, out, "already match")
}

// --apply refuses a plan that would turn every job of the gate off.
func TestCIGateApplyRefusesToUngate(t *testing.T) {
	f := &fakeVarsAPI{vars: map[string]string{}, branches: []string{"main"}}
	startFakeVarsAPI(t, f)
	_, err := runGate(t, t.TempDir(), "--apply")
	if err == nil || exitCodeOf(err) != exitConfig {
		t.Fatalf("want exit 2, got %v", err)
	}
	testutil.AssertContains(t, err.Error(), "would check nothing")
	if len(f.writes) != 0 {
		t.Errorf("wrote %v", f.writes)
	}
}

// STRSPC_RELEASE_BRANCH skips the lifecycle diff, so it is set only on
// --release-branch, and only once a pull_request rule covers the branch.
func TestCIGateReleaseBranch(t *testing.T) {
	dir := t.TempDir()
	writeGateRealm(t, dir)
	writeConfig(t, dir)
	newFake := func() *fakeVarsAPI {
		return &fakeVarsAPI{vars: map[string]string{}, branches: []string{"main", "develop", "next"}, prBranches: []string{"develop"}}
	}

	// Without the flag it is never written, even with develop and main.
	f := newFake()
	startFakeVarsAPI(t, f)
	out, err := runGate(t, dir, "--apply")
	if err != nil || len(f.writes) != 0 {
		t.Fatalf("writes %v, err %v\n%s", f.writes, err, out)
	}
	testutil.AssertContains(t, out, "--release-branch develop only if")
	if out, err := runGate(t, dir, "--check"); err != nil {
		t.Errorf("--check with the variable unset: %v\n%s", err, out)
	}

	// Covered: written.
	out, err = runGate(t, dir, "--apply", "--release-branch", "develop")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if fmt.Sprint(f.writes) != "[POST STRSPC_RELEASE_BRANCH=develop]" {
		t.Errorf("writes = %v", f.writes)
	}

	// Uncovered, missing, or rules the API can't give: refused, nothing written.
	for _, tc := range []struct {
		branch, want string
		rules        int
	}{
		{"next", "no pull_request rule covers next", 0},
		{"gone", "gone isn't a branch", 0},
		{"develop", "reading the rules of branch develop", http.StatusInternalServerError},
	} {
		f := newFake()
		f.rulesStatus = tc.rules
		startFakeVarsAPI(t, f)
		_, err := runGate(t, dir, "--apply", "--release-branch", tc.branch)
		if err == nil || exitCodeOf(err) != exitConfig {
			t.Errorf("%s: want exit 2, got %v", tc.branch, err)
			continue
		}
		testutil.AssertContains(t, err.Error(), tc.want)
		if len(f.writes) != 0 {
			t.Errorf("%s: wrote %v", tc.branch, f.writes)
		}
	}

	// --check: set, but no pull_request rule covers it.
	f = newFake()
	f.vars["STRSPC_RELEASE_BRANCH"] = "next"
	startFakeVarsAPI(t, f)
	out, err = runGate(t, dir, "--check")
	if err == nil || exitCodeOf(err) != exitViolations {
		t.Fatalf("want exit 1, got %v\n%s", err, out)
	}
	testutil.AssertContains(t, out, "STRSPC_RELEASE_BRANCH names next, which no pull_request rule covers")

	// --apply without the flag never deletes it, even uncovered.
	out, err = runGate(t, dir, "--apply")
	if err != nil || len(f.writes) != 0 {
		t.Errorf("writes %v, err %v\n%s", f.writes, err, out)
	}

	// A name that isn't a branch is refused before anything is read.
	for _, b := range []string{"-x", "a..b", "a b", "x.lock", "refs/heads/", ""} {
		if _, err := runGate(t, dir, "--release-branch", b); err == nil {
			t.Errorf("--release-branch %q was accepted", b)
		}
	}
}

// SEC-006: a realm.json that fails its schema is refused, not read for its ID.
func TestDeriveGateRefusesInvalidManifest(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules", "realm.json"), []byte(`{"realm": {"id": "`+coreRealmID+`"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := deriveGate(context.Background(), dir, branches(), ""); err == nil || !strings.Contains(err.Error(), "validating the realm manifest") {
		t.Errorf("err = %v", err)
	}
	_, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "gate", dir, "--repo", "acme/specs")
	if err == nil || exitCodeOf(err) != exitConfig {
		t.Errorf("want exit 2, got %v", err)
	}
}

// validGateManifest is a realm.json that matches its schema.
func validGateManifest(id string) string {
	return `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "` + id + `", "title": "T", "version": "1.0.0"}}`
}

// writeGateRealm writes a valid rules/realm.json under dir.
func writeGateRealm(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules", "realm.json"), []byte(validGateManifest("dev.example.app")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A schema error can quote the manifest. ci gate never writes it itself: it
// is returned, and Execute prints it through printableDiagnostic, so no raw
// control character reaches the terminal.
func TestCIGateManifestErrorIsPrintable(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"$schema": "./_schema/realm.v1.schema.json", "realm": {"id": "dev.x", "title": "T", "version": "\u001b[31m1.0"}}`
	if err := os.WriteFile(filepath.Join(dir, "rules", "realm.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.ExecuteCommand(NewRootCmd(), "ci", "gate", dir, "--repo", "acme/specs")
	if err == nil {
		t.Fatal("an invalid manifest was accepted")
	}
	if strings.ContainsRune(out, '\x1b') {
		t.Errorf("raw ESC on stdout: %q", out)
	}
	if shown := printableDiagnostic("Error: " + err.Error()); strings.ContainsRune(shown, '\x1b') {
		t.Errorf("raw ESC in the printed error: %q", shown)
	}
}

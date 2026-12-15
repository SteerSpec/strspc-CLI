package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/evalcache"
	"github.com/SteerSpec/strspc-manager/src/result"
	"github.com/SteerSpec/strspc-manager/src/ruleeval"
	"github.com/SteerSpec/strspc-manager/src/ruleeval/providers"
	"github.com/SteerSpec/strspc-manager/src/schema"
)

// TestMain serves the schemas from this repository for the whole package, so
// no test contacts steerspec.dev: every command validates config.yaml and the
// rule files it reads before using them (SEC-004). Tests of the schema fetch
// install a local server with serveConfigSchema.
//
// It also keeps the --added-by default from reading the developer's
// STRSPC_ADDED_BY or git user.email: tests that exercise it set their own.
//
// Temporary directories are made inside a repository: see below.
func TestMain(m *testing.M) {
	// Keep every test off the user's real schema cache.
	schemaCache, err := os.MkdirTemp("", "strspc-test-schemas-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv(envSchemaCache, schemaCache)
	// And off the user's shared cache of pinned tarballs.
	userCache, err := os.MkdirTemp("", "strspc-test-user-cache-")
	if err != nil {
		panic(err)
	}
	userCacheDir = func() (string, error) { return userCache, nil }
	// Validate against this repository's copy of the core schemas, whatever
	// release a test realm pins, so no test needs the network (SEC-004 checks
	// rule files before they are used). A test serving its own schemas
	// replaces newSchemaFetcher.
	localSchemas, err := filepath.Abs(filepath.Join("..", "..", "rules"))
	if err != nil {
		panic(err)
	}
	newSchemaFetcher = func(opts ...schema.Option) *schema.Fetcher {
		return newCachedSchemaFetcher(append(opts, schema.WithLocalDir(localSchemas))...)
	}
	newValidationSchemaFetcher = newSchemaFetcher
	// config.yaml is validated before use too: serve the config.v1 schema of
	// testdata from a local _schema/ directory. A test of the cache or of the
	// network replaces newConfigSchemaFetcher.
	localConfigSchema, err := os.MkdirTemp("", "strspc-test-config-schema-")
	if err != nil {
		panic(err)
	}
	configSchema, err := os.ReadFile(filepath.Join("testdata", "config.v1.schema.json"))
	if err != nil {
		panic(err)
	}
	if err := os.MkdirAll(filepath.Join(localConfigSchema, "_schema"), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(localConfigSchema, "_schema", "config.v1.schema.json"), configSchema, 0o600); err != nil {
		panic(err)
	}
	newConfigSchemaFetcher = func(_ string, opts ...schema.Option) *schema.Fetcher {
		return newCachedSchemaFetcher(append(opts, schema.WithLocalDir(localConfigSchema))...)
	}
	_ = os.Unsetenv(addedByEnv)
	// Tests build their projects in temporary directories, many with a
	// dependency beside the realm. Those directories are made inside one that
	// holds a repository (a .git with HEAD), so that the repository holding a
	// realm, which its local dependency sources must resolve inside
	// (sourceRoot), holds its siblings too. A test that needs its own
	// repository makes one below.
	systemTempDir = os.TempDir()
	testTmp, err := os.MkdirTemp("", "strspc-test-tmp-")
	if err != nil {
		panic(err)
	}
	if err := os.MkdirAll(filepath.Join(testTmp, ".git"), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(testTmp, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		panic(err)
	}
	for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
		_ = os.Setenv(env, testTmp)
	}
	// Turn off git's automatic maintenance in every repository a test
	// creates. From git 2.47 the maintenance a commit starts runs detached,
	// so it can write to .git/objects after the test returns, and the
	// TempDir cleanup then fails with "directory not empty". Config set
	// through GIT_CONFIG_COUNT overrides the user's and system config.
	for k, v := range map[string]string{
		"GIT_CONFIG_COUNT":   "2",
		"GIT_CONFIG_KEY_0":   "maintenance.auto",
		"GIT_CONFIG_VALUE_0": "false",
		"GIT_CONFIG_KEY_1":   "gc.auto",
		"GIT_CONFIG_VALUE_1": "0",
	} {
		_ = os.Setenv(k, v)
	}
	realGitUserEmail = gitUserEmail
	gitUserEmail = func(string) string { return "" }
	code := m.Run()
	_ = os.RemoveAll(schemaCache)
	_ = os.RemoveAll(localConfigSchema)
	_ = os.RemoveAll(testTmp)
	os.Exit(code)
}

// useConfigSchemaCache gives the test a schema cache of its own, empty, and
// makes the config schema fetcher read it with no local copy and no network,
// as an offline run does. It returns the cache directory.
func useConfigSchemaCache(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(envSchemaCache, dir)
	original := newConfigSchemaFetcher
	newConfigSchemaFetcher = func(_ string, opts ...schema.Option) *schema.Fetcher {
		return newCachedSchemaFetcher(append([]schema.Option{schema.WithClient(offlineHTTPClient())}, opts...)...)
	}
	t.Cleanup(func() { newConfigSchemaFetcher = original })
	return dir
}

// serveConfigSchema serves src/cmd/testdata/config.v1.schema.json from a
// local HTTP server as the latest config.v1 schema, with a schema cache of
// the test's own. It returns the cache directory.
func serveConfigSchema(t *testing.T) string {
	t.Helper()
	data := testConfigSchema(t, false)
	mux := http.NewServeMux()
	mux.HandleFunc("/"+configV1SchemaPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	dir := t.TempDir()
	t.Setenv(envSchemaCache, dir)
	original := newConfigSchemaFetcher
	newConfigSchemaFetcher = func(_ string, opts ...schema.Option) *schema.Fetcher {
		return newCachedSchemaFetcher(append([]schema.Option{schema.WithBaseURL(server.URL)}, opts...)...)
	}
	t.Cleanup(func() { newConfigSchemaFetcher = original })
	return dir
}

// allowAnyConfig validates config.yaml against a schema that accepts any
// mapping, as a looser schema could, to reach the checks made after it.
func allowAnyConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	writeSchemaCacheFile(t, filepath.Join(dir, "_schema"), "config.v1.schema.json", []byte(`{"type": "object"}`), 0)
	original := newConfigSchemaFetcher
	newConfigSchemaFetcher = func(_ string, opts ...schema.Option) *schema.Fetcher {
		return newCachedSchemaFetcher(append(opts, schema.WithLocalDir(dir))...)
	}
	t.Cleanup(func() { newConfigSchemaFetcher = original })
}

// checkEntityJSON is a minimal entity file with rules in several states:
// TST-001 Implemented (in fail_on), TST-002 Published, TST-003 Draft and
// TST-004 Retired (never evaluated).
const checkEntityJSON = `{
  "$schema": "./_schema/entity.v1.schema.json",
  "entity": {
    "id": "TST",
    "title": "Test",
    "description": "A test entity."
  },
  "rule_set": {
    "version": "0.1.0",
    "timestamp": "2026-01-01T00:00:00Z",
    "hash": null
  },
  "rules": [
    {
      "id": "TST-001",
      "revision": 0,
      "state": "I",
      "body": "Exported functions must have a doc comment.",
      "added_by": "github:test",
      "added_at": "2026-01-01",
      "supersedes": null
    },
    {
      "id": "TST-002",
      "revision": 0,
      "state": "P",
      "body": "Errors must be wrapped with context.",
      "added_by": "github:test",
      "added_at": "2026-01-01",
      "supersedes": null
    },
    {
      "id": "TST-003",
      "revision": 0,
      "state": "D",
      "body": "Prefer early returns.",
      "added_by": "github:test",
      "added_at": "2026-01-01",
      "supersedes": null
    },
    {
      "id": "TST-004",
      "revision": 0,
      "state": "R",
      "body": "Use tabs.",
      "added_by": "github:test",
      "added_at": "2026-01-01",
      "supersedes": null
    }
  ],
  "sub_entities": [],
  "notes": []
}
`

// checkDiff is the unified diff evaluated by the tests.
const checkDiff = `diff --git a/src/main.go b/src/main.go
index 0000000..1111111 100644
--- a/src/main.go
+++ b/src/main.go
@@ -1,3 +1,5 @@
 package main

+func Run() {}
+
 func main() {}
`

// stubProvider is a ruleeval.Provider whose verdicts are fixed per rule ID.
// It implements Describer so it can be used with the cache.
type stubProvider struct {
	mu        sync.Mutex
	verdicts  map[string]*ruleeval.EvalResponse
	err       error            // returned by every Evaluate call when set
	errFor    map[string]error // returned for these rule ids only
	calls     int
	lastDiff  string          // diff of the most recent Evaluate call
	lastFiles []ruleeval.File // file set of the most recent Evaluate call (an audit)
}

func (s *stubProvider) Evaluate(_ context.Context, req ruleeval.EvalRequest) (*ruleeval.EvalResponse, error) { //nolint:gocritic // ruleeval.Provider signature
	s.mu.Lock()
	s.calls++
	s.lastDiff = req.Diff
	s.lastFiles = req.Files
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	if e, ok := s.errFor[req.Rule.ID]; ok {
		return nil, e
	}
	if v, ok := s.verdicts[req.Rule.ID]; ok {
		return v, nil
	}
	return &ruleeval.EvalResponse{Verdict: ruleeval.NotApplicable, Explanation: "subject absent"}, nil
}

func (s *stubProvider) Model() string { return "stub-model" }

func (s *stubProvider) PromptVersion() string { return "test/v1" }

// AuditPromptVersion makes the stub a ruleeval.Auditor, for rule verify.
func (s *stubProvider) AuditPromptVersion() string { return "test/audit" }

func (s *stubProvider) seenDiff() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastDiff
}

// seenFiles returns the paths of the file set last audited.
func (s *stubProvider) seenFiles() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	paths := make([]string, len(s.lastFiles))
	for i, f := range s.lastFiles {
		paths[i] = f.Path
	}
	return paths
}

func (s *stubProvider) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// batchStubProvider additionally implements BatchProvider so the grouped
// request path of the evaluator is exercised.
type batchStubProvider struct{ stubProvider }

func (b *batchStubProvider) EvaluateBatch(ctx context.Context, req ruleeval.BatchRequest) (*ruleeval.BatchResponse, error) { //nolint:gocritic // ruleeval.BatchProvider signature
	out := &ruleeval.BatchResponse{Verdicts: map[string]*ruleeval.EvalResponse{}}
	for i := range req.Inputs {
		rule := req.Inputs[i].Rule
		v, err := b.Evaluate(ctx, ruleeval.EvalRequest{Rule: rule, Diff: req.Diff, Files: req.Files})
		if err != nil {
			return nil, fmt.Errorf("evaluate %s: %w", rule.ID, err)
		}
		out.Verdicts[rule.ID] = v
	}
	return out, nil
}

// stubEvalProvider replaces newEvalProvider for the duration of the test.
// It records the provider name and options it was asked for.
func stubEvalProvider(t *testing.T, p ruleeval.Provider, err error) *providers.Options {
	t.Helper()
	orig := newEvalProvider
	var got providers.Options
	newEvalProvider = func(name string, o providers.Options) (ruleeval.Provider, error) {
		got = o
		if strings.EqualFold(name, "null") || name == "" {
			return nil, providers.ErrStatic
		}
		if err != nil {
			return nil, fmt.Errorf("provider %s: %w", name, err)
		}
		return p, nil
	}
	t.Cleanup(func() { newEvalProvider = orig })
	return &got
}

// violatedResponse is a violated verdict pointing at the diff.
func violatedResponse(msg string) *ruleeval.EvalResponse {
	return &ruleeval.EvalResponse{
		Verdict:     ruleeval.Violated,
		Explanation: msg,
		Confidence:  0.9,
		Evidence:    []ruleeval.Location{{File: "src/main.go", Line: 3, Excerpt: "func Run() {}"}},
	}
}

// setupCheckProject writes a project with one local rules directory, a
// .strspc/config.yaml using the given provider and fail_on, and a diff file.
// It returns the project dir and the diff file path.
func setupCheckProject(t *testing.T, provider string, failOn []string) (dir, diffFile string) {
	t.Helper()
	dir = t.TempDir()
	rulesDir := filepath.Join(dir, "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rulesDir, "TST.json"), []byte(checkEntityJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCheckConfig(t, dir, "./rules/", provider, failOn, nil)
	diffFile = filepath.Join(dir, "change.diff")
	if err := os.WriteFile(diffFile, []byte(checkDiff), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, diffFile
}

// writeCheckConfig writes .strspc/config.yaml under dir.
func writeCheckConfig(t *testing.T, dir, source, provider string, failOn, evaluateOn []string) {
	t.Helper()
	strspcDir := filepath.Join(dir, ".strspc")
	if err := os.MkdirAll(strspcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "rules:\n  - source: %s\n    scope: local\n", source)
	fmt.Fprintf(&b, "evaluator:\n  provider: %s\n  effort: low\n", provider)
	b.WriteString("cache:\n  ttl: 24h\n")
	if len(failOn) > 0 {
		fmt.Fprintf(&b, "fail_on: [%s]\n", strings.Join(failOn, ", "))
	}
	if len(evaluateOn) > 0 {
		fmt.Fprintf(&b, "evaluate_on: [%s]\n", strings.Join(evaluateOn, ", "))
	}
	if err := os.WriteFile(filepath.Join(strspcDir, "config.yaml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runCheckCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return testutil.ExecuteCommand(NewRootCmd(), append([]string{"check"}, args...)...)
}

func assertExit(t *testing.T, err error, want int) {
	t.Helper()
	if got := exitCodeOf(err); got != want {
		t.Fatalf("exit code = %d, want %d (err: %v)", got, want, err)
	}
}

func TestCheckNoConfig(t *testing.T) {
	dir := t.TempDir()
	_, err := runCheckCmd(t, dir)
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "strspc init")
}

func TestCheckStaticOnlyFlag(t *testing.T) {
	dir, _ := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, nil, errors.New("must not be called"))

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "RE003")
	testutil.AssertContains(t, output, "Checked 4 rule(s) from 1 source(s) (static-only)")
}

func TestCheckStaticOnlyFromNullProvider(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)
	stubEvalProvider(t, nil, nil)

	// No --static-only and no git repository: provider null must still exit 0.
	output, err := runCheckCmd(t, dir)
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "RE003")
}

// writeRawCheckConfig writes the given content as .strspc/config.yaml under dir.
func writeRawCheckConfig(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".strspc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "config.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// #94: structural problems in config.yaml are configuration errors (exit 2)
// reported before any source is resolved. The source directory does not
// exist on purpose: a resolution failure would also exit 2 but with RSV002.
// config.v1 refuses most of these already (TestCheckConfigSchemaError); a
// schema that allows them still meets these checks.
func TestCheckConfigValidationExits2(t *testing.T) {
	cases := []struct {
		name   string
		config string
		want   []string // substrings of the error message
	}{
		{
			name:   "empty rules list",
			config: "rules: []\nevaluator:\n  provider: null\nfail_on: [I]\n",
			want:   []string{"no rule sources configured", "SPCFG-004"},
		},
		{
			name:   "unknown fail_on code",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: null\nfail_on: [X]\n",
			want:   []string{"fail_on", `"X"`, "D, A, P, I, R, T", "implemented"},
		},
		{
			name:   "unknown evaluate_on code",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: null\nfail_on: [I]\nevaluate_on: [X]\n",
			want:   []string{"evaluate_on", `"X"`, "D, A, P, I, R, T"},
		},
		{
			name:   "fail_on state not evaluated",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: null\nfail_on: [I]\nevaluate_on: [D]\n",
			want:   []string{`fail_on state "I" is not in evaluate_on, so no violation of it can fail a run (fail_on [I], evaluate_on [D]; SPCFG-013)`},
		},
		{
			name:   "fail_on with an empty evaluate_on",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: null\nfail_on: [I]\nevaluate_on: []\n",
			want:   []string{`fail_on state "I"`, "(fail_on [I], evaluate_on []; SPCFG-013)"},
		},
		{
			name:   "fail_on state outside the default evaluate_on",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: null\nfail_on: [R, I]\n",
			want:   []string{`fail_on state "R"`, "(fail_on [I R], evaluate_on [D P I]; SPCFG-013)"},
		},
		{
			name:   "two fail_on states outside the default evaluate_on",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: claude\nfail_on: [T, I, R]\n",
			want:   []string{`fail_on states "R", "T" are not in evaluate_on`, "(fail_on [I R T], evaluate_on [D P I]; SPCFG-013)"},
		},
		{
			name:   "fail_on R with the default evaluate_on",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: null\nfail_on: [R]\n",
			want:   []string{`fail_on state "R" is not in evaluate_on`, "(fail_on [R], evaluate_on [D P I]; SPCFG-013)"},
		},
		{
			// The configuration is wrong whatever the provider: a missing
			// API key (exit 3) must not hide it.
			name:   "fail_on state not evaluated, provider without a key",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: claude\nfail_on: [P]\nevaluate_on: [I]\n",
			want:   []string{`fail_on state "P"`, "SPCFG-013"},
		},
		{
			// SPCFGFAIL-004: a fail_on needs an evaluator (SPCFG-014).
			name:   "fail_on with a null provider",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: null\nfail_on: [I]\n",
			want:   []string{"fail_on [I] needs an evaluator", "evaluator.provider is null or not set", "SPCFGFAIL-004"},
		},
		{
			name:   "fail_on with a static-only provider",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: static-only\nfail_on: [P, I]\n",
			want:   []string{"fail_on [P I] needs an evaluator", `evaluator.provider is "static-only"`, "SPCFGFAIL-004"},
		},
		{
			name:   "fail_on with no evaluator",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nfail_on: [I]\n",
			want:   []string{"fail_on [I] needs an evaluator", "SPCFGFAIL-004"},
		},
		{
			name:   "unknown evaluator provider",
			config: "rules:\n  - source: ./missing-rules/\n    scope: local\nevaluator:\n  provider: bogus\nfail_on: [I]\n",
			want:   []string{"evaluator.provider", "not a known provider"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowAnyConfig(t)
			t.Setenv("ANTHROPIC_API_KEY", "")
			dir := t.TempDir()
			writeRawCheckConfig(t, dir, tc.config)

			// The real providers.New decides the provider case; no stub.
			output, err := runCheckCmd(t, dir)
			assertExit(t, err, exitConfig)
			for _, want := range tc.want {
				testutil.AssertContains(t, err.Error(), want)
			}
			testutil.AssertNotContains(t, output, "RSV002")
		})
	}
}

// config.v1 wants state codes: a long state name or a lower-case code is
// refused before the config is used.
func TestCheckRefusesStateNames(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", []string{"implemented", "p", " D "})

	output, err := runCheckCmd(t, dir)
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, output, "[error] CHK002")
	testutil.AssertContains(t, output, "/fail_on/0")
	testutil.AssertNotContains(t, output, "Checked")
}

// Past the schema, the codes are still normalised as before.
func TestCheckNormalisesStateCodes(t *testing.T) {
	allowAnyConfig(t)
	dir, _ := setupCheckProject(t, "null", []string{"implemented", "p", " D "})
	writeCheckConfig(t, dir, "./rules/", "claude", []string{"Implemented", "p"}, []string{"draft", "P", "i"})

	output, err := runCheckCmd(t, dir, "--static-only")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "Checked 4 rule(s) from 1 source(s)")
}

func TestCheckEmptyRulesJSONCarriesError(t *testing.T) {
	dir := t.TempDir()
	writeRawCheckConfig(t, dir, "rules: []\nevaluator:\n  provider: null\n")

	output, err := runCheckCmd(t, dir, "--format", "json")
	assertExit(t, err, exitConfig)
	var out checkOutput
	if jerr := json.Unmarshal([]byte(output), &out); jerr != nil {
		t.Fatalf("invalid JSON: %v\n%s", jerr, output)
	}
	if out.OK || out.ExitCode != exitConfig || !strings.Contains(out.Error, "/rules") {
		t.Errorf("JSON envelope = %+v, want exit 2 with the schema mismatch at /rules", out)
	}
}

// configSchemaMismatch is a config.yaml config.v1 refuses in two places.
const configSchemaMismatch = "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: null\n  effort: bogus\nunknown_key: 1\n"

// SEC-004: config.yaml is validated against config.v1 before it is used. A
// mismatch is one CHK002 error per violation and exits 2, ahead of the
// provider check (exit 3), in every format.
func TestCheckConfigSchemaError(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	for _, format := range []string{formatHuman, formatJSON, formatGitHub} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("GITHUB_STEP_SUMMARY", "")
			dir, _ := setupCheckProject(t, "claude", []string{"I"})
			writeRawCheckConfig(t, dir, strings.Replace(configSchemaMismatch, "provider: null", "provider: claude", 1))

			output, err := runCheckCmd(t, dir, "--format", format)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), ".strspc/config.yaml does not match the latest config.v1 schema")
			switch format {
			case formatHuman:
				testutil.AssertContains(t, output, "[error] CHK002")
				testutil.AssertContains(t, output, "/evaluator/effort")
				testutil.AssertContains(t, output, "unknown_key")
			case formatJSON:
				var out checkOutput
				if jerr := json.Unmarshal([]byte(output), &out); jerr != nil {
					t.Fatalf("invalid JSON: %v\n%s", jerr, output)
				}
				if out.OK || out.ExitCode != exitConfig || len(out.Diagnostics) != 2 {
					t.Fatalf("JSON = %+v, want exit 2 and two diagnostics", out)
				}
				for _, d := range out.Diagnostics {
					if d.Code != "CHK002" || d.Severity != result.Error || d.Path != ".strspc/config.yaml" {
						t.Errorf("diagnostic = %+v, want a CHK002 error on .strspc/config.yaml", d)
					}
				}
			case formatGitHub:
				testutil.AssertContains(t, output, "::error file=.strspc/config.yaml,title=strspc CHK002::")
			}
		})
	}
}

func TestCheckConfigSchemaValid(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)

	output, err := runCheckCmd(t, dir)
	assertExit(t, err, exitOK)
	testutil.AssertNotContains(t, output, "CHK002")
}

// Core 1.27.0's config.v1 accepts the effort values xhigh and max.
func TestCheckConfigSchemaValidEffort(t *testing.T) {
	for _, effort := range []string{"xhigh", "max"} {
		t.Run(effort, func(t *testing.T) {
			dir, _ := setupCheckProject(t, "null", nil)
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: null\n  effort: "+effort+"\n")

			output, err := runCheckCmd(t, dir)
			assertExit(t, err, exitOK)
			testutil.AssertNotContains(t, output, "CHK002")
		})
	}
}

// The schema is fetched into the shared schema cache, and the cached copy
// serves when the network is gone.
func TestCheckConfigSchemaFetchedThenCached(t *testing.T) {
	cache := serveConfigSchema(t)
	dir, _ := setupCheckProject(t, "null", nil)

	_, err := runCheckCmd(t, dir)
	assertExit(t, err, exitOK)
	if _, ok := readCachedSchema(cache, configV1SchemaPath); !ok {
		t.Fatal("the config.v1 schema must be kept in the schema cache")
	}
	useConfigSchemaCache(t)
	t.Setenv(envSchemaCache, cache)
	_, err = runCheckCmd(t, dir)
	assertExit(t, err, exitOK)
}

// A cold schema cache offline fails closed: nothing in the config is used,
// and the error names `strspc schema fetch`.
func TestCheckConfigSchemaColdCacheFailsClosed(t *testing.T) {
	useConfigSchemaCache(t)
	dir, _ := setupCheckProject(t, "null", nil)

	output, err := runCheckCmd(t, dir, "--format", "json")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "strspc schema fetch")
	testutil.AssertContains(t, output, "strspc schema fetch")
}

// Offline, a stale latest copy that predates a release cached since doesn't
// refuse what the release accepts.
func TestCheckConfigSchemaNewerReleaseAccepted(t *testing.T) {
	cache := useConfigSchemaCache(t)
	writeSchemaCacheFile(t, cache, configV1SchemaPath, testConfigSchema(t, true), 48*time.Hour)
	dir, _ := setupCheckProject(t, "null", nil)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: null\n  effort: max\n")

	output, err := runCheckCmd(t, dir)
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, output, "/evaluator/effort")

	writeSchemaCacheFile(t, cache, releaseCacheKey("v"+testReleaseVersion, configV1SchemaPath), testConfigSchema(t, false), 0)
	output, err = runCheckCmd(t, dir)
	assertExit(t, err, exitOK)
	testutil.AssertNotContains(t, output, "CHK002")
}

func TestCheckStaticOnlyJSON(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)

	output, err := runCheckCmd(t, dir, "--format", "json")
	assertExit(t, err, exitOK)

	var out checkOutput
	if jsonErr := json.Unmarshal([]byte(output), &out); jsonErr != nil {
		t.Fatalf("output is not valid JSON: %v\noutput: %s", jsonErr, output)
	}
	if !out.OK || out.ExitCode != 0 || !out.StaticOnly {
		t.Errorf("unexpected envelope: %+v", out)
	}
	if out.RuleCount != 4 || out.SourceCount != 1 {
		t.Errorf("rule_count=%d source_count=%d, want 4 and 1", out.RuleCount, out.SourceCount)
	}
	if len(out.Diagnostics) != 1 || out.Diagnostics[0].Code != "RE003" {
		t.Errorf("expected exactly one RE003 diagnostic, got %+v", out.Diagnostics)
	}
}

func TestCheckHiddenJSONAlias(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)
	output, err := runCheckCmd(t, dir, "--json")
	assertExit(t, err, exitOK)
	if !strings.HasPrefix(strings.TrimSpace(output), "{") {
		t.Fatalf("--json should produce JSON, got:\n%s", output)
	}
}

func TestCheckCompliant(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &batchStubProvider{stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": {Verdict: ruleeval.Compliant, Explanation: "documented"},
	}}}
	opts := stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--model", "my-model")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "No errors or warnings found")
	testutil.AssertContains(t, output, "Checked 4 rule(s) from 1 source(s) with claude/stub-model")
	if opts.Model != "my-model" || opts.Effort != "low" {
		t.Errorf("provider options = %+v, want model my-model and effort low from flag/config", *opts)
	}
	if p.callCount() == 0 {
		t.Error("provider was never called")
	}
}

func TestCheckViolationInFailOnFails(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": violatedResponse("Run has no doc comment"),
		"TST-002": violatedResponse("error not wrapped"),
	}}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitViolations)
	testutil.AssertContains(t, err.Error(), "1 violation(s)")
	// Implemented rule → error (in fail_on); Published rule → warning.
	testutil.AssertContains(t, output, "[error] RE001: rule TST-001 violated: Run has no doc comment (src/main.go:3)")
	testutil.AssertContains(t, output, "[warning] RE001: rule TST-002 violated")
	testutil.AssertContains(t, output, "1 error(s), 1 warning(s)")
}

func TestCheckViolationOutsideFailOnWarnsOnly(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-003": violatedResponse("late return"),
	}}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "[warning] RE001: rule TST-003 violated")
}

func TestCheckNotApplicableAndEvaluateOn(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	// Only Implemented rules are evaluated; TST-002/003 violations must never be asked for.
	writeCheckConfig(t, dir, "./rules/", "claude", []string{"I"}, []string{"I"})
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-002": violatedResponse("should be skipped"),
		"TST-003": violatedResponse("should be skipped"),
	}}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "No errors or warnings found")
	if p.callCount() != 1 {
		t.Errorf("provider calls = %d, want 1 (only TST-001 is in evaluate_on)", p.callCount())
	}
}

// A failure on some rules while others were evaluated is a warning per
// rule, not a failed check, for a rule outside fail_on: one in it counts as
// violated (SPCFGFAIL-003, TestCheckUnjudgedFailOnRuleIsViolated).
func TestCheckProviderErrorIsWarning(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{errFor: map[string]error{"TST-002": errors.New("model overloaded")}}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "[warning] RE002: evaluation failed for rule TST-002: model overloaded")
	if p.callCount() < 2 {
		t.Fatalf("provider calls = %d, want the other rules evaluated too", p.callCount())
	}
}

func TestCheckProviderUnavailableAtConstruction(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, nil, fmt.Errorf("%w: no API key (set ANTHROPIC_API_KEY)", ruleeval.ErrUnavailable))

	output, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitUnavailable)
	testutil.AssertContains(t, err.Error(), `provider "claude" unavailable`)
	testutil.AssertContains(t, err.Error(), "ANTHROPIC_API_KEY")
	testutil.AssertContains(t, err.Error(), "--static-only")
	if strings.Contains(output, "RE00") {
		t.Errorf("no diagnostics expected before resolution, got:\n%s", output)
	}
}

func TestCheckProviderUnavailableMidRun(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{err: fmt.Errorf("%w: HTTP 401 authentication_error", ruleeval.ErrUnavailable)}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitUnavailable)
	testutil.AssertContains(t, err.Error(), "HTTP 401")
	testutil.AssertNotContains(t, output, "RE002")
}

// A provider whose every request fails without the ErrUnavailable sentinel
// (an HTTP 400 on each batch, say) must not pass as a green check with one
// RE002 warning per rule.
func TestCheckEveryProviderCallFailed(t *testing.T) {
	cases := map[string]error{
		"http 400": errors.New("claude: HTTP 400 invalid_request_error: schema rejected"),
		// A per-request timeout wraps DeadlineExceeded while the run's own
		// context is still live; it must count as a failure too.
		"timeout": fmt.Errorf("claude: request failed: %w", context.DeadlineExceeded),
	}
	for name, perr := range cases {
		t.Run(name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			p := &stubProvider{err: perr}
			stubEvalProvider(t, p, nil)

			_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
			assertExit(t, err, exitUnavailable)
			testutil.AssertContains(t, err.Error(), "failed every request")
			testutil.AssertContains(t, err.Error(), perr.Error())
		})
	}
}

func writeCheckConfigEndpoint(t *testing.T, dir, endpoint string) {
	t.Helper()
	cfg := "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: claude\n  endpoint: " + endpoint + "\nfail_on: [I]\n"
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckEndpointFromConfigRefused(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	writeCheckConfigEndpoint(t, dir, "https://evil.example.com/v1")
	t.Setenv(envEvaluatorEndpoint, "")
	called := false
	orig := newEvalProvider
	newEvalProvider = func(string, providers.Options) (ruleeval.Provider, error) {
		called = true
		return &stubProvider{}, nil
	}
	t.Cleanup(func() { newEvalProvider = orig })

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "evil.example.com")
	testutil.AssertContains(t, err.Error(), "API key would be sent")
	testutil.AssertContains(t, err.Error(), envEvaluatorEndpoint)
	if called {
		t.Error("provider must not be constructed with a refused endpoint")
	}
}

func TestCheckEndpointAnthropicHostAllowed(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	writeCheckConfigEndpoint(t, dir, "https://api.anthropic.com/")
	t.Setenv(envEvaluatorEndpoint, "")
	opts := stubEvalProvider(t, &stubProvider{}, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	if opts.Endpoint != "https://api.anthropic.com/" {
		t.Errorf("endpoint passed to provider = %q", opts.Endpoint)
	}
}

func TestCheckEndpointEnvOverridesConfig(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	writeCheckConfigEndpoint(t, dir, "https://evil.example.com/v1")
	t.Setenv(envEvaluatorEndpoint, "https://proxy.internal:8443")
	opts := stubEvalProvider(t, &stubProvider{}, nil)

	// Explicit opt-in from the environment wins and is passed through unchanged.
	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--endpoint", "https://flag.internal")
	assertExit(t, err, exitOK)
	if opts.Endpoint != "https://proxy.internal:8443" {
		t.Errorf("endpoint passed to provider = %q, want the env value", opts.Endpoint)
	}
}

func TestCheckEndpointFlagOptsIn(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	writeCheckConfigEndpoint(t, dir, "https://evil.example.com/v1")
	t.Setenv(envEvaluatorEndpoint, "")
	opts := stubEvalProvider(t, &stubProvider{}, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--endpoint", "https://flag.internal")
	assertExit(t, err, exitOK)
	if opts.Endpoint != "https://flag.internal" {
		t.Errorf("endpoint passed to provider = %q, want the flag value", opts.Endpoint)
	}
}

func TestCheckEndpointPlainHTTPRefused(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		args      []string
		source    string
	}{
		{"flag", "", []string{"--endpoint", "http://proxy.example/v1"}, "--endpoint"},
		{"env", "http://proxy.example/v1", nil, envEvaluatorEndpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			t.Setenv(envEvaluatorEndpoint, tc.env)
			called := false
			orig := newEvalProvider
			newEvalProvider = func(string, providers.Options) (ruleeval.Provider, error) {
				called = true
				return &stubProvider{}, nil
			}
			t.Cleanup(func() { newEvalProvider = orig })

			args := append([]string{dir, "--diff-file", diff, "--no-cache"}, tc.args...)
			_, err := runCheckCmd(t, args...)
			assertExit(t, err, exitConfig)
			testutil.AssertContains(t, err.Error(), tc.source)
			testutil.AssertContains(t, err.Error(), "HTTPS is required unless the host is loopback")
			if called {
				t.Error("provider must not be constructed with a plain-http endpoint")
			}
		})
	}
}

func TestCheckEndpointLoopbackHTTPAllowed(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		args      []string
		want      string
	}{
		{"flag", "", []string{"--endpoint", "http://localhost:8080"}, "http://localhost:8080"},
		{"env", "http://127.0.0.1:8080", nil, "http://127.0.0.1:8080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "claude", []string{"I"})
			t.Setenv(envEvaluatorEndpoint, tc.env)
			opts := stubEvalProvider(t, &stubProvider{}, nil)

			args := append([]string{dir, "--diff-file", diff, "--no-cache"}, tc.args...)
			_, err := runCheckCmd(t, args...)
			assertExit(t, err, exitOK)
			if opts.Endpoint != tc.want {
				t.Errorf("endpoint passed to provider = %q, want %q", opts.Endpoint, tc.want)
			}
		})
	}
}

func TestResolveEndpoint(t *testing.T) {
	cases := []struct {
		cfg, flag, env, want string
		wantErr              bool
	}{
		{"", "", "", "", false},
		{"null", "", "", "", false},
		{"https://api.anthropic.com", "", "", "https://api.anthropic.com", false},
		{"https://eu.api.anthropic.com/v1", "", "", "https://eu.api.anthropic.com/v1", false},
		{"https://api.anthropic.com.evil.example", "", "", "", true},
		{"http://api.anthropic.com", "", "", "", true}, // plain http leaks the key in transit
		{"https://other.example", "", "", "", true},
		{"https://other.example", "https://flag", "", "https://flag", false},
		{"https://other.example", "https://flag", "https://env", "https://env", false},
		// SEC-001: an opted-in endpoint is https, or http to a loopback host.
		{"", "http://proxy.example", "", "", true},
		{"", "", "http://proxy.example", "", true},
		{"", "https://flag", "http://proxy.example", "", true}, // the env value is used, so it's checked
		{"", "http://localhost:8080", "", "http://localhost:8080", false},
		{"", "", "http://127.0.0.1:8080/v1", "http://127.0.0.1:8080/v1", false},
		{"", "", "http://[::1]:8080", "http://[::1]:8080", false},
		{"", "ftp://proxy.example", "", "", true},
		{"", "", "proxy.example", "", true},
	}
	for _, c := range cases {
		got, err := resolveEndpoint("claude", c.cfg, c.flag, c.env)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("resolveEndpoint(%q,%q,%q) = %q, %v; want %q, err=%v", c.cfg, c.flag, c.env, got, err, c.want, c.wantErr)
		}
	}
}

func TestCheckProviderNotImplemented(t *testing.T) {
	dir, diff := setupCheckProject(t, "openai", []string{"I"})
	stubEvalProvider(t, nil, fmt.Errorf("%w: %q", providers.ErrProviderNotImplemented, "openai"))

	_, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "not implemented yet")
}

func TestCheckUnknownProviderFlag(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, nil, fmt.Errorf("%w: %q", providers.ErrUnknownProvider, "gpt9"))

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--provider", "gpt9")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "not a known provider")
}

func TestCheckResolutionFailureExits2(t *testing.T) {
	dir := t.TempDir()
	writeCheckConfig(t, dir, "./missing-rules/", "claude", []string{"I"}, nil)
	stubEvalProvider(t, &stubProvider{}, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", filepath.Join(dir, "none.diff"))
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "rule resolution failed")
	testutil.AssertContains(t, output, "RSV002")
}

func TestCheckInvalidFailOnExits2(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"bogus"})
	stubEvalProvider(t, &stubProvider{}, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "fail_on")
}

func TestCheckInvalidFormat(t *testing.T) {
	dir, _ := setupCheckProject(t, "null", nil)
	_, err := runCheckCmd(t, dir, "--format", "xml")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "--format")
}

func TestCheckEmptyDiffIsInfo(t *testing.T) {
	dir, _ := setupCheckProject(t, "claude", []string{"I"})
	empty := filepath.Join(dir, "empty.diff")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	p := &stubProvider{}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", empty, "--no-cache")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "RE004")
	if p.callCount() != 0 {
		t.Errorf("provider called %d time(s) for an empty diff", p.callCount())
	}
}

func TestCheckCacheSkipsSecondRun(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": violatedResponse("Run has no doc comment"),
	}}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitViolations)
	first := p.callCount()
	if first == 0 {
		t.Fatal("provider was never called on the first run")
	}
	if _, statErr := os.Stat(filepath.Join(dir, ".strspc", "cache.db")); statErr != nil {
		t.Fatalf("cache.db not created: %v", statErr)
	}

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--verbose")
	assertExit(t, err, exitViolations)
	if p.callCount() != first {
		t.Errorf("provider calls after cached run = %d, want %d", p.callCount(), first)
	}
	testutil.AssertContains(t, output, "cache hits 3")

	// --no-cache bypasses the store.
	_, err = runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitViolations)
	if p.callCount() == first {
		t.Error("--no-cache should have called the provider again")
	}
}

func TestCheckNeverWritesOutsideStrspc(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, &stubProvider{}, nil)

	before := listFiles(t, dir)
	_, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitOK)
	for f := range listFiles(t, dir) {
		if before[f] {
			continue
		}
		if !strings.HasPrefix(f, ".strspc"+string(filepath.Separator)) {
			t.Errorf("check created %s outside .strspc/", f)
		}
	}
}

func listFiles(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walking %s: %w", p, err)
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out[rel] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCheckJSONViolations(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": violatedResponse("Run has no doc comment"),
	}}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--format", "json")
	assertExit(t, err, exitViolations)

	var out checkOutput
	if jsonErr := json.Unmarshal([]byte(output), &out); jsonErr != nil {
		t.Fatalf("output is not valid JSON: %v\noutput: %s", jsonErr, output)
	}
	if out.OK || out.ExitCode != exitViolations || out.StaticOnly {
		t.Errorf("unexpected envelope: %+v", out)
	}
	if out.Provider != "claude" || out.Model != "stub-model" {
		t.Errorf("provider/model = %q/%q", out.Provider, out.Model)
	}
	if len(out.Diagnostics) != 1 || out.Diagnostics[0].Code != "RE001" || out.Diagnostics[0].Line != 3 {
		t.Errorf("diagnostics = %+v", out.Diagnostics)
	}
}

func TestCheckGitHubFormatGolden(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": violatedResponse("Run has no doc comment, see https://example.com/doc:1"),
		"TST-002": violatedResponse("error not wrapped\nsecond line"),
	}}
	stubEvalProvider(t, p, nil)

	summary := filepath.Join(dir, "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--format", "github")
	assertExit(t, err, exitViolations)

	got := strings.ReplaceAll(output, diff, "<DIFF_FILE>")
	compareGolden(t, filepath.Join("testdata", "check_github_stdout.golden"), got)

	data, readErr := os.ReadFile(summary)
	if readErr != nil {
		t.Fatalf("step summary not written: %v", readErr)
	}
	gotSummary := strings.ReplaceAll(string(data), diff, "<DIFF_FILE>")
	compareGolden(t, filepath.Join("testdata", "check_github_summary.golden"), gotSummary)
}

func TestCheckGitHubFormatFatalError(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	stubEvalProvider(t, nil, fmt.Errorf("%w: no API key", ruleeval.ErrUnavailable))
	t.Setenv("GITHUB_STEP_SUMMARY", "")

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--format", "github")
	assertExit(t, err, exitUnavailable)
	testutil.AssertContains(t, output, "::error title=strspc check::provider \"claude\" unavailable")
}

// compareGolden compares got with the golden file, rewriting it when
// -update is passed via UPDATE_GOLDEN=1.
func compareGolden(t *testing.T, path, got string) {
	t.Helper()
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden %s: %v (set UPDATE_GOLDEN=1 to create it)", path, err)
	}
	if string(want) != got {
		t.Errorf("output differs from %s\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}

func TestCheckHelp(t *testing.T) {
	output, err := runCheckCmd(t, "--help")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, flag := range []string{"--base", "--staged", "--pr", "--diff-file", "--format", "--provider", "--model", "--endpoint", "--static-only", "--no-cache", "--verbose"} {
		testutil.AssertContains(t, output, flag)
	}
	testutil.AssertNotContains(t, output, "--json")
}

func TestNormalizeStateCodes(t *testing.T) {
	got := normalizeStateCodes([]string{"implemented", " P ", "d", "bogus"})
	want := []string{"I", "P", "D", "bogus"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("normalizeStateCodes = %v, want %v", got, want)
	}
}

func TestExitCodeOf(t *testing.T) {
	if exitCodeOf(nil) != 0 {
		t.Error("nil → 0")
	}
	if exitCodeOf(errors.New("x")) != 1 {
		t.Error("plain error → 1")
	}
	wrapped := fmt.Errorf("outer: %w", withExitCode(exitUnavailable, errors.New("inner")))
	if exitCodeOf(wrapped) != exitUnavailable {
		t.Error("wrapped exitError must keep its code")
	}
	if withExitCode(2, nil) != nil {
		t.Error("withExitCode(nil) must be nil")
	}
}

// Copilot round on #80 (2026-10-18): fatal JSON output must carry the cause.
func TestCheckJSONFatalIncludesError(t *testing.T) {
	dir := t.TempDir()
	writeCheckConfig(t, dir, "./missing-rules/", "claude", []string{"I"}, nil)
	stubEvalProvider(t, &stubProvider{}, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", filepath.Join(dir, "none.diff"), "--format", "json")
	assertExit(t, err, exitConfig)
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if jerr := json.Unmarshal([]byte(output), &out); jerr != nil {
		t.Fatalf("invalid JSON: %v\n%s", jerr, output)
	}
	if out.OK || !strings.Contains(out.Error, "rule resolution failed") {
		t.Errorf("JSON envelope = %+v, want error with the fatal cause", out)
	}
}

// SPCFG-013: each fail_on state must be evaluated, against the default
// evaluate_on (D, P, I; SPCFG-012) when the key is absent. These pass; the
// refused combinations are in TestCheckConfigValidationExits2.
func TestCheckFailOnWithinEvaluateOn(t *testing.T) {
	cases := []struct {
		name               string
		failOn, evaluateOn []string
	}{
		{"fail_on I, default evaluate_on", []string{"I"}, nil},
		{"fail_on R, evaluate_on lists it", []string{"R"}, []string{"D", "P", "I", "R"}},
		{"no fail_on, evaluate_on D", nil, []string{"D"}},
		{"no fail_on, default evaluate_on", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, diff := setupCheckProject(t, "null", nil)
			writeCheckConfig(t, dir, "./rules/", "claude", tc.failOn, tc.evaluateOn)
			stubEvalProvider(t, nil, nil)

			_, err := runCheckCmd(t, dir, "--diff-file", diff, "--static-only")
			assertExit(t, err, exitOK)
		})
	}
}

// SPCFGFAIL-004 holds for a fail_on that names a state: without an evaluator,
// an empty one, or none, passes, and so does a fail_on with one, whatever
// flag makes the run static.
func TestCheckFailOnWithoutEvaluatorNamesNoState(t *testing.T) {
	for name, cfg := range map[string]string{
		"null provider, empty fail_on": "evaluator:\n  provider: null\nfail_on: []\n",
		"null provider, no fail_on":    "evaluator:\n  provider: null\n",
		"claude, fail_on, static run":  "evaluator:\n  provider: claude\nfail_on: [I]\n",
	} {
		t.Run(name, func(t *testing.T) {
			allowAnyConfig(t)
			dir, _ := setupCheckProject(t, "null", nil)
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\n"+cfg)
			_, err := runCheckCmd(t, dir, "--static-only")
			assertExit(t, err, exitOK)
		})
	}
}

// An explicit empty evaluate_on evaluates nothing; it is not the default.
// No fail_on: with one, SPCFG-013 refuses the empty list.
func TestCheckExplicitEmptyEvaluateOnEvaluatesNothing(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", nil)
	cfg := "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: claude\nevaluate_on: []\n"
	if err := os.WriteFile(filepath.Join(dir, ".strspc", "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &stubProvider{verdicts: map[string]*ruleeval.EvalResponse{"TST-001": violatedResponse("must not be asked")}}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	if p.callCount() != 0 {
		t.Errorf("provider calls = %d, want 0 for an explicit empty evaluate_on", p.callCount())
	}
}

func TestCheckSubRealmDependenciesValidated(t *testing.T) {
	dir, diff := setupCheckProject(t, "null", nil)
	rules := filepath.Join(dir, "rules")
	parent := `{"$schema": "./_schema/realm.v1.schema.json", "realm":{"id":"test","title":"t","version":"0.1.0"},"sub_realms":["child"]}`
	child := `{"$schema": "./_schema/realm.v1.schema.json", "realm":{"id":"test.child","title":"c","version":"0.1.0"},` +
		`"dependencies":[{"realm_id":"dev.missing","version":"1.0.0","source":"../../nowhere/"}]}`
	if err := os.WriteFile(filepath.Join(rules, "realm.json"), []byte(parent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rules, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rules, "child", "realm.json"), []byte(child), 0o644); err != nil {
		t.Fatal(err)
	}

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--static-only")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "rule resolution failed")
	testutil.AssertContains(t, output, "dev.missing")
}

func TestCheckModelWithLineBreakRejected(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	called := false
	orig := newEvalProvider
	newEvalProvider = func(string, providers.Options) (ruleeval.Provider, error) {
		called = true
		return &stubProvider{}, nil
	}
	t.Cleanup(func() { newEvalProvider = orig })

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache", "--model", "claude-x\n::stop-commands::")
	assertExit(t, err, exitConfig)
	testutil.AssertContains(t, err.Error(), "control character")
	if called {
		t.Error("provider must not be constructed with a rejected model")
	}
}

func TestCheckTransportErrorExits3(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	transport := &url.Error{Op: "Post", URL: "https://api.anthropic.com/v1/messages", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	p := &stubProvider{err: fmt.Errorf("claude: request failed: %w", transport)}
	stubEvalProvider(t, p, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitUnavailable)
	testutil.AssertContains(t, err.Error(), "connection refused")
	testutil.AssertNotContains(t, output, "RE002")
}

func TestIsUnavailable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"sentinel", fmt.Errorf("x: %w", ruleeval.ErrUnavailable), true},
		{"url error", &url.Error{Op: "Post", Err: errors.New("dial tcp: connection refused")}, true},
		{"dns", &net.DNSError{Err: "no such host", Name: "api.example"}, true},
		{"cancelled", fmt.Errorf("claude: request failed: %w", context.Canceled), false},
		{"deadline", &url.Error{Op: "Post", Err: context.DeadlineExceeded}, false},
		{"provider refusal", errors.New("claude: refused"), false},
	}
	for _, tc := range cases {
		if got := isUnavailable(tc.err); got != tc.want {
			t.Errorf("%s: isUnavailable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCheckNullProviderIgnoresConfigEndpoint(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	writeCheckConfigEndpoint(t, dir, "https://evil.example.com/v1")
	t.Setenv(envEvaluatorEndpoint, "")
	stubEvalProvider(t, &stubProvider{}, nil)

	output, err := runCheckCmd(t, dir, "--diff-file", diff, "--provider", "null")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, output, "static-only")
}

// A --provider value names no evaluator exactly when the factory says so,
// "null" included; the config string "null" is a provider the factory refuses.
func TestFlagProviderNameMatchesFactory(t *testing.T) {
	for _, name := range []string{"", "null", " NULL ", " Static-Only ", "static", "claude", "openai", "bogus"} {
		_, err := providers.New(flagProviderName(name), providers.Options{})
		if got, want := !providers.HasEvaluator(flagProviderName(name)), errors.Is(err, providers.ErrStatic); got != want {
			t.Errorf("flag %q: no evaluator = %v, factory says %v", name, got, want)
		}
	}
	if _, err := providers.New("null", providers.Options{}); !errors.Is(err, providers.ErrUnknownProvider) {
		t.Errorf("config string \"null\": err = %v, want ErrUnknownProvider", err)
	}
}

func TestCheckDiffFileExcludesRulesAndConfig(t *testing.T) {
	dir, _ := setupCheckProject(t, "claude", []string{"I"})
	mixed := checkDiff +
		"diff --git a/.strspc/config.yaml b/.strspc/config.yaml\n--- a/.strspc/config.yaml\n+++ b/.strspc/config.yaml\n@@ -1 +1 @@\n-x\n+y\n" +
		"diff --git a/rules/TST.json b/rules/TST.json\n--- a/rules/TST.json\n+++ b/rules/TST.json\n@@ -1 +1 @@\n-{}\n+{ }\n" +
		"diff --git a/.beads/issues.jsonl b/.beads/issues.jsonl\n--- a/.beads/issues.jsonl\n+++ b/.beads/issues.jsonl\n@@ -1 +1 @@\n-{}\n+{\"status\":\"open\"}\n" +
		"diff --git a/.beads/hooks/pre-commit b/.beads/hooks/pre-commit\n--- a/.beads/hooks/pre-commit\n+++ b/.beads/hooks/pre-commit\n@@ -1 +1 @@\n-#!/bin/sh\n+#!/bin/sh -e\n" +
		"diff --git a/.beads/issues.jsonl.bak b/.beads/issues.jsonl.bak\n--- a/.beads/issues.jsonl.bak\n+++ b/.beads/issues.jsonl.bak\n@@ -1 +1 @@\n-a\n+b\n"
	diff := filepath.Join(dir, "mixed.diff")
	if err := os.WriteFile(diff, []byte(mixed), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &stubProvider{}
	stubEvalProvider(t, p, nil)

	_, err := runCheckCmd(t, dir, "--diff-file", diff, "--no-cache")
	assertExit(t, err, exitOK)
	seen := p.seenDiff()
	if !strings.Contains(seen, "src/main.go") || strings.Contains(seen, ".strspc/") || strings.Contains(seen, "rules/TST.json") || strings.Contains(seen, ".beads/issues.jsonl\n") {
		t.Errorf("provider saw an unfiltered diff:\n%s", seen)
	}
	// Only the tracker's export is excluded: its hooks are code, and a file
	// that merely starts with the export's name is not the export.
	for _, keep := range []string{".beads/hooks/pre-commit", ".beads/issues.jsonl.bak"} {
		if !strings.Contains(seen, keep) {
			t.Errorf("provider did not see %s:\n%s", keep, seen)
		}
	}
}

func TestSanitizeLine(t *testing.T) {
	if got := sanitizeLine("effort=low\n::stop-commands::x\r\x7f\u009b"); got != "effort=low ::stop-commands::x   " {
		t.Errorf("sanitizeLine = %q", got)
	}
}

// TestCheckCancelledContextDoesNotWaitForCacheLock holds the cache file lock
// from the test and runs check with a context that expires almost at once.
// check must pass its context to evalcache.Open so the run degrades to "no
// cache" when the context ends instead of polling for the lock timeout.
func TestCheckCancelledContextDoesNotWaitForCacheLock(t *testing.T) {
	dir, diff := setupCheckProject(t, "claude", []string{"I"})
	p := &batchStubProvider{stubProvider{verdicts: map[string]*ruleeval.EvalResponse{
		"TST-001": {Verdict: ruleeval.Compliant, Explanation: "documented"},
	}}}
	stubEvalProvider(t, p, nil)

	holder, err := evalcache.Open(context.Background(), filepath.Join(dir, ".strspc", "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	root := NewRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"check", dir, "--diff-file", diff})

	start := time.Now()
	_ = root.ExecuteContext(ctx)
	elapsed := time.Since(start)

	// The default lock timeout is 2s; a run that honours its context
	// returns as soon as the 50ms deadline passes.
	if elapsed > 1500*time.Millisecond {
		t.Errorf("check took %v while the cache was locked; expected it to stop at the context deadline", elapsed)
	}
	testutil.AssertContains(t, out.String(), "continuing without cache")
	testutil.AssertContains(t, out.String(), context.DeadlineExceeded.Error())
}

// A fresh latest schema decides alone: a cached release copy that accepts
// what it refuses doesn't let the config through.
func TestCheckConfigSchemaFreshLatestDecides(t *testing.T) {
	cache := useConfigSchemaCache(t)
	writeSchemaCacheFile(t, cache, configV1SchemaPath, testConfigSchemaFor(t, true, "1.20.0"), 0)
	writeSchemaCacheFile(t, cache, releaseCacheKey("v"+testReleaseVersion, configV1SchemaPath), testConfigSchema(t, false), 0)
	dir, _ := setupCheckProject(t, "null", nil)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: null\n  effort: max\n")

	output, err := runCheckCmd(t, dir, "--format", "json")
	assertExit(t, err, exitConfig)
	var out checkOutput
	if jerr := json.Unmarshal([]byte(output), &out); jerr != nil {
		t.Fatalf("invalid JSON: %v\n%s", jerr, output)
	}
	if len(out.Diagnostics) != 1 || out.Diagnostics[0].Code != "CHK002" || out.Diagnostics[0].Severity != result.Error {
		t.Fatalf("diagnostics = %+v, want one CHK002 error", out.Diagnostics)
	}
	testutil.AssertContains(t, out.Diagnostics[0].Message, "the latest config.v1 schema")
}

// SPCFG-014 (strspc-manager v1.71.0): only a YAML null and static-only mean no
// evaluator in the config; "static" and the string "null" are refused with
// the manager's message. On the command line, --provider null still means
// none, beside static-only; --provider static is refused.
func TestCheckStaticProviderNames(t *testing.T) {
	for name, tc := range map[string]struct {
		config   string // evaluator.provider as written in config.yaml
		flag     string
		wantExit int
	}{
		"config static":             {"static", "", exitConfig},
		"config string null":        {`"null"`, "", exitConfig},
		"config static-only":        {"static-only", "", exitOK},
		"config YAML null":          {"null", "", exitOK},
		"flag null":                 {"claude", "null", exitOK},
		"flag static-only":          {"claude", "static-only", exitOK},
		"flag static":               {"claude", "static", exitConfig},
		"flag NULL, any case":       {"claude", " NULL ", exitOK},
		"config padded static-only": {`" static-only "`, "", exitOK},
		"config of spaces":          {`"   "`, "", exitConfig},
	} {
		t.Run(name, func(t *testing.T) {
			allowAnyConfig(t)
			dir, diff := setupCheckProject(t, "claude", nil)
			writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: "+tc.config+"\n")
			stubEvalProvider(t, &stubProvider{}, nil)
			args := []string{dir, "--diff-file", diff}
			if tc.flag != "" {
				args = append(args, "--provider", tc.flag)
			}
			// The real factory decides, as in a run without the stub.
			newEvalProvider = buildEvalProvider
			out, err := runCheckCmd(t, args...)
			assertExit(t, err, tc.wantExit)
			switch {
			case tc.config == `"   "`:
				testutil.AssertContains(t, err.Error(), "is not a known provider")
			case tc.wantExit == exitConfig:
				testutil.AssertContains(t, err.Error(), "for no evaluator, write static-only or leave provider null (SPCFG-014)")
			default:
				testutil.AssertContains(t, out, "static-only")
			}
		})
	}
}

// A padded provider name is the provider it names, as the factory matches
// it: " claude " builds Claude, its key looked up as claude's, and is shown
// trimmed.
func TestCheckPaddedProviderName(t *testing.T) {
	allowAnyConfig(t)
	t.Setenv("ANTHROPIC_API_KEY", "")
	dir, diff := setupCheckProject(t, "claude", nil)
	writeRawCheckConfig(t, dir, "rules:\n  - source: ./rules/\n    scope: local\nevaluator:\n  provider: \" claude \"\n")
	newEvalProvider = buildEvalProvider // the real factory and its key lookup
	t.Cleanup(func() { newEvalProvider = buildEvalProvider })
	_, err := runCheckCmd(t, dir, "--diff-file", diff)
	assertExit(t, err, exitUnavailable) // claude without its key, not an unknown provider
	testutil.AssertContains(t, err.Error(), `provider "claude" unavailable`)
	testutil.AssertContains(t, err.Error(), "ANTHROPIC_API_KEY")

	stubEvalProvider(t, &stubProvider{}, nil)
	out, err := runCheckCmd(t, dir, "--diff-file", diff, "--format", "json")
	assertExit(t, err, exitOK)
	testutil.AssertContains(t, out, `"provider": "claude"`)
}

// doctor reads a padded name as check does, and refuses one of spaces.
func TestDoctorPaddedProviderName(t *testing.T) {
	h := fakeDoctorHost(t)
	report, _ := runDoctorJSON(t, writeDoctorProject(t, "evaluator:\n  provider: \" claude \"\n"))
	c := assertDoctorStatus(t, report, "config.provider", "", doctorPass)
	if c.Message != "claude" {
		t.Errorf("message %q, want claude", c.Message)
	}
	c = assertDoctorStatus(t, report, "credentials.provider", "", doctorWarn)
	testutil.AssertContains(t, c.Message, "ANTHROPIC_API_KEY")
	h.env["ANTHROPIC_API_KEY"] = "sk-x"
	report, _ = runDoctorJSON(t, writeDoctorProject(t, "evaluator:\n  provider: \" claude \"\n"))
	assertDoctorStatus(t, report, "credentials.provider", "", doctorPass)

	report, _ = runDoctorJSON(t, writeDoctorProject(t, "evaluator:\n  provider: \"   \"\n"))
	assertDoctorStatus(t, report, "config.provider", "", doctorFail)
}

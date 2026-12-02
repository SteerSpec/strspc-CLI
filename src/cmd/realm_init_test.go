package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SteerSpec/strspc-CLI/src/internal/testutil"
	"github.com/SteerSpec/strspc-manager/src/entity"
	"github.com/SteerSpec/strspc-manager/src/remote"
)

// setupSchemaServer starts a test HTTP server that serves fake schema files
// and sets schemaBaseURL to point to it, registering cleanup via t.Cleanup.
//
// The latest release is stubbed as testLatestCoreTag; the returned slice holds
// the core tag of every schema request, in order.
func setupSchemaServer(t *testing.T) *[]string {
	t.Helper()
	var tags []string
	mux := http.NewServeMux()
	for _, sf := range schemaFiles {
		contentCopy := fmt.Sprintf(`{"$id": "test-%s"}`, sf.local)
		mux.HandleFunc("/{tag}/"+schemaPath+"/"+sf.local, func(w http.ResponseWriter, r *http.Request) {
			tags = append(tags, r.PathValue("tag"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(contentCopy))
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	original := schemaBaseURL
	schemaBaseURL = server.URL
	t.Cleanup(func() { schemaBaseURL = original })
	// realm init caches what it fetches: a cache of its own keeps each test's
	// requests from depending on what another test cached.
	t.Setenv(envSchemaCache, t.TempDir())

	latest := latestReleaseTag
	latestReleaseTag = func(context.Context, remote.Ref, string) (string, error) { return testLatestCoreTag, nil }
	t.Cleanup(func() { latestReleaseTag = latest })
	return &tags
}

const testLatestCoreTag = "v9.9.9"

// TestRealmInitFetchesSchemasFromPinnedCoreTag also checks the files are
// written verbatim: RM015 requires _schema/ to match core's copies.
func TestRealmInitFetchesSchemasFromPinnedCoreTag(t *testing.T) {
	tags := setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")

	if _, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo", "--core-version", "1.17.1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*tags) != len(schemaFiles) {
		t.Errorf("got %d schema requests, want %d", len(*tags), len(schemaFiles))
	}
	for _, sf := range schemaFiles {
		got, err := os.ReadFile(filepath.Join(target, "_schema", sf.local))
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf(`{"$id": "test-%s"}`, sf.local); string(got) != want {
			t.Errorf("%s = %q, want upstream bytes %q", sf.local, got, want)
		}
	}
	for _, tag := range *tags {
		if tag != "v1.17.1" {
			t.Errorf("fetched from tag %q, want v1.17.1", tag)
		}
	}
}

func TestRealmInitSchemaTagFromCoreDependency(t *testing.T) {
	tags := setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")

	if _, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo", "--dependency", "dev.steerspec.core@1.2.3"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*tags) == 0 || (*tags)[0] != "v1.2.3" {
		t.Errorf("tags = %v, want v1.2.3 from the core dependency", *tags)
	}
}

func TestRealmInitSchemaTagDefaultsToLatestRelease(t *testing.T) {
	tags := setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")

	if _, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*tags) == 0 || (*tags)[0] != testLatestCoreTag {
		t.Errorf("tags = %v, want %s", *tags, testLatestCoreTag)
	}
}

func TestRealmInitRejectsBadCoreVersion(t *testing.T) {
	// 1.2.3-01: leading zero in a numeric prerelease, which semverPattern lets through.
	for _, v := range []string{"../evil", "1.2", "1.2.3-01", "v1.2.3/../x"} {
		tags := setupSchemaServer(t)
		target := filepath.Join(t.TempDir(), "rules")

		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo", "--core-version", v)
		if err == nil {
			t.Fatalf("--core-version %q: expected an error for a non-SemVer version", v)
		}
		testutil.AssertContains(t, err.Error(), "invalid core version")
		if len(*tags) != 0 {
			t.Errorf("--core-version %q: fetched schemas despite the error", v)
		}
	}
}

func TestRealmInitRejectsDuplicateCoreDependency(t *testing.T) {
	tags := setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo",
		"--core-version", "1.19.0", "--dependency", "dev.steerspec.core@1.19.0", "--dependency", "dev.steerspec.core@1.18.0")
	if err == nil {
		t.Fatal("expected an error for two core dependencies")
	}
	testutil.AssertContains(t, err.Error(), "duplicate dependency")
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("target directory was created despite the duplicate (stat err = %v)", statErr)
	}
	if len(*tags) != 0 {
		t.Errorf("fetched schemas despite the duplicate: %v", *tags)
	}
}

func TestRealmInitCoreDependencySourceTagMustMatchVersion(t *testing.T) {
	const src = "github://SteerSpec/strspc-rules@%s/rules/core"
	tags := setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo",
		"--dependency", "dev.steerspec.core@1.18.0="+fmt.Sprintf(src, "v1.19.0"))
	if err == nil {
		t.Fatal("expected an error for a source tag that differs from the version")
	}
	testutil.AssertContains(t, err.Error(), "does not match its source tag v1.19.0")
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("target directory was created despite the mismatch (stat err = %v)", statErr)
	}
	if len(*tags) != 0 {
		t.Errorf("fetched schemas despite the mismatch: %v", *tags)
	}

	// A release tag with build metadata is still a release tag, so it is compared.
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", filepath.Join(t.TempDir(), "rules"), "--id", "com.test.demo",
		"--dependency", "dev.steerspec.core@1.18.0="+fmt.Sprintf(src, "v1.18.0+build.5")); err == nil {
		t.Error("expected an error for a source tag with build metadata that differs from the version")
	}

	// Refs that name no release can't be compared and are accepted, and so is
	// a mismatch on a dependency other than core.
	for name, args := range map[string][]string{
		"same tag":    {"--dependency", "dev.steerspec.core@1.18.0=" + fmt.Sprintf(src, "v1.18.0")},
		"latest":      {"--dependency", "dev.steerspec.core@1.18.0=" + fmt.Sprintf(src, "latest")},
		"commit SHA":  {"--dependency", "dev.steerspec.core@1.18.0=" + fmt.Sprintf(src, "0123456789abcdef0123456789abcdef01234567")},
		"other realm": {"--core-version", "1.18.0", "--dependency", "com.acme.shared@1.0.0=github://acme/shared@v2.0.0/rules"},
	} {
		dir := filepath.Join(t.TempDir(), "rules")
		full := append([]string{"realm", "init", "--dir", dir, "--id", "com.test.demo"}, args...)
		if _, err := testutil.ExecuteCommand(NewRootCmd(), full...); err != nil {
			t.Errorf("%s: unexpected error: %v", name, err)
		}
	}
}

func TestRealmInitCoreVersionMustMatchCoreDependency(t *testing.T) {
	tags := setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo",
		"--core-version", "1.18.0", "--dependency", "dev.steerspec.core@1.19.0")
	if err == nil {
		t.Fatal("expected an error for conflicting --core-version and core dependency")
	}
	testutil.AssertContains(t, err.Error(), "conflicts")
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("target directory was created despite the conflict (stat err = %v)", statErr)
	}
	if len(*tags) != 0 {
		t.Errorf("fetched schemas despite the conflict: %v", *tags)
	}

	// The same release, spelled with and without the leading v, is not a conflict.
	if _, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo",
		"--core-version", "v1.19.0", "--dependency", "dev.steerspec.core@1.19.0"); err != nil {
		t.Fatalf("matching versions: %v", err)
	}
	for _, tag := range *tags {
		if tag != "v1.19.0" {
			t.Errorf("fetched from %q, want v1.19.0", tag)
		}
	}
}

func TestRealmInitCreatesRealm(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "rules")

	output, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.demo", "--title", "Demo Realm")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	testutil.AssertContains(t, output, "Initialized Realm")
	testutil.AssertContains(t, output, "com.test.demo")

	// Check realm.json exists and is valid.
	realmPath := filepath.Join(target, "realm.json")
	data, err := os.ReadFile(realmPath)
	if err != nil {
		t.Fatalf("reading realm.json: %v", err)
	}

	var realm realmJSON
	if err := json.Unmarshal(data, &realm); err != nil {
		t.Fatalf("parsing realm.json: %v", err)
	}

	if realm.Realm.ID != "com.test.demo" {
		t.Errorf("realm ID = %q, want %q", realm.Realm.ID, "com.test.demo")
	}
	if realm.Realm.Title != "Demo Realm" {
		t.Errorf("realm title = %q, want %q", realm.Realm.Title, "Demo Realm")
	}
	if realm.Realm.Version != "0.1.0" {
		t.Errorf("realm version = %q, want %q", realm.Realm.Version, "0.1.0")
	}
	if realm.Schema != "./_schema/realm.v1.schema.json" {
		t.Errorf("$schema = %q, want %q", realm.Schema, "./_schema/realm.v1.schema.json")
	}

	// Check _schema/ files exist.
	for _, sf := range schemaFiles {
		path := filepath.Join(target, "_schema", sf.local)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("expected schema file %s to exist", sf.local)
		}
	}
}

func TestRealmInitDefaultID(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "myrealm")

	output, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	testutil.AssertContains(t, output, "myrealm")

	data, err := os.ReadFile(filepath.Join(target, "realm.json"))
	if err != nil {
		t.Fatal(err)
	}
	var realm realmJSON
	if err := json.Unmarshal(data, &realm); err != nil {
		t.Fatal(err)
	}
	if realm.Realm.ID != "myrealm" {
		t.Errorf("realm ID = %q, want %q", realm.Realm.ID, "myrealm")
	}
}

func TestRealmInitInvalidID(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "INVALID ID!")
	if err == nil {
		t.Fatal("expected error for invalid realm ID, got nil")
	}
	testutil.AssertContains(t, err.Error(), "invalid realm ID")
}

func TestRealmInitAlreadyExists(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "rules")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "realm.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target)
	if err == nil {
		t.Fatal("expected error for existing realm, got nil")
	}
	testutil.AssertContains(t, err.Error(), "realm already initialized")
}

func TestRealmInitForce(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "rules")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "realm.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--id", "com.test.force", "--force")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(target, "realm.json"))
	if err != nil {
		t.Fatal(err)
	}
	var realm realmJSON
	if err := json.Unmarshal(data, &realm); err != nil {
		t.Fatal(err)
	}
	if realm.Realm.ID != "com.test.force" {
		t.Errorf("realm ID = %q, want %q", realm.Realm.ID, "com.test.force")
	}
}

func TestRealmInitSchemaFetchError(t *testing.T) {
	// Point to a server that returns 404.
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	original := schemaBaseURL
	schemaBaseURL = server.URL
	t.Cleanup(func() { schemaBaseURL = original })
	t.Setenv(envSchemaCache, t.TempDir()) // nothing cached for this release

	dir := t.TempDir()
	target := filepath.Join(dir, "rules")

	// A pinned version keeps the test off the network (no latest-release lookup).
	out, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target, "--core-version", "1.0.0")
	if err == nil {
		t.Fatal("expected error for schema fetch failure, got nil")
	}
	testutil.AssertContains(t, err.Error(), "fetching schema")
	testutil.AssertContains(t, err.Error(), "@v1.0.0")
	// CMD-002: errors must not trigger cobra's usage dump or duplicate error print.
	testutil.AssertNotContains(t, out, "Usage:")
	testutil.AssertNotContains(t, out, "Error:")
}

func TestRealmInitDetectsConfig(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()

	// Create .strspc/config.yaml without referencing the realm dir.
	strspcDir := filepath.Join(dir, ".strspc")
	if err := os.MkdirAll(strspcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(strspcDir, "config.yaml"), []byte("rules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "rules")

	// Run from inside dir so printConfigSuggestion finds .strspc/config.yaml.
	origWd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(origWd) })
	_ = os.Chdir(dir)

	output, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	testutil.AssertContains(t, output, "Tip: Add this under")
}

func TestRealmInitConfigAlreadyReferenced(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()

	target := filepath.Join(dir, "rules")

	// Create .strspc/config.yaml that already references the realm dir.
	strspcDir := filepath.Join(dir, ".strspc")
	if err := os.MkdirAll(strspcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configContent := fmt.Sprintf("rules:\n  - source: %s\n    scope: global\n", target)
	if err := os.WriteFile(filepath.Join(strspcDir, "config.yaml"), []byte(configContent), 0o644); err != nil {
		t.Fatal(err)
	}

	origWd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(origWd) })
	_ = os.Chdir(dir)

	output, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	testutil.AssertNotContains(t, output, "Tip: Add this under")
}

func TestRealmInitWithDependency(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init",
		"--dir", target,
		"--id", "dev.test.spec",
		"--dependency", "dev.steerspec.core@0.1.0",
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(target, "realm.json"))
	if err != nil {
		t.Fatal(err)
	}

	var realm realmJSON
	if err := json.Unmarshal(data, &realm); err != nil {
		t.Fatal(err)
	}

	if len(realm.Dependencies) != 1 {
		t.Fatalf("expected 1 dependency, got %d", len(realm.Dependencies))
	}
	if realm.Dependencies[0].RealmID != "dev.steerspec.core" {
		t.Errorf("dep realm_id = %q, want %q", realm.Dependencies[0].RealmID, "dev.steerspec.core")
	}
	if realm.Dependencies[0].Version != "0.1.0" {
		t.Errorf("dep version = %q, want %q", realm.Dependencies[0].Version, "0.1.0")
	}

	// Verify JSON key shape to protect on-disk schema.
	if !strings.Contains(string(data), `"realm_id"`) {
		t.Error("expected realm_id key in realm.json output")
	}
}

func TestRealmInitDependencyWithSource(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init",
		"--dir", target,
		"--id", "dev.test.spec",
		"--dependency", "dev.steerspec.core@0.1.0=github://SteerSpec/strspc-rules@latest/rules/core",
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(target, "realm.json"))
	if err != nil {
		t.Fatal(err)
	}

	var realm realmJSON
	if err := json.Unmarshal(data, &realm); err != nil {
		t.Fatal(err)
	}

	if len(realm.Dependencies) != 1 {
		t.Fatalf("expected 1 dependency, got %d", len(realm.Dependencies))
	}
	dep := realm.Dependencies[0]
	if dep.RealmID != "dev.steerspec.core" {
		t.Errorf("dep realm_id = %q, want %q", dep.RealmID, "dev.steerspec.core")
	}
	if dep.Source != "github://SteerSpec/strspc-rules@latest/rules/core" {
		t.Errorf("dep source = %q, want github://...", dep.Source)
	}

	// Verify source appears in JSON output.
	if !strings.Contains(string(data), `"source"`) {
		t.Error("expected source field in realm.json output")
	}
}

func TestRealmInitDependencyParseError(t *testing.T) {
	setupSchemaServer(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init",
		"--dir", target,
		"--dependency", "invalid-no-version",
	)
	if err == nil {
		t.Fatal("expected error for invalid dependency format, got nil")
	}
	testutil.AssertContains(t, err.Error(), "invalid dependency format")
}

func TestRealmInitHelp(t *testing.T) {
	output, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--help")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	testutil.AssertContains(t, output, "--id")
	testutil.AssertContains(t, output, "--title")
	testutil.AssertContains(t, output, "--dir")
	testutil.AssertContains(t, output, "--force")
	testutil.AssertContains(t, output, "--dependency")
}

func TestParseDependencyVersion(t *testing.T) {
	valid := []string{
		"dev.steerspec.core@0.1.0",
		"dev.steerspec.core@1.2.3-rc.1",
		"dev.steerspec.core@1.0.0+build.5",
		"dev.steerspec.core@0.1.0=github://SteerSpec/strspc-rules@latest/rules/core",
	}
	for _, in := range valid {
		if _, err := parseDependency(in); err != nil {
			t.Errorf("parseDependency(%q): unexpected error: %v", in, err)
		}
	}

	invalid := []string{
		"dev.steerspec.core@latest",
		"dev.steerspec.core@v1.0.0",
		"dev.steerspec.core@1.0",
		"dev.steerspec.core@01.0.0",
	}
	for _, in := range invalid {
		_, err := parseDependency(in)
		if err == nil {
			t.Errorf("parseDependency(%q): expected error", in)
			continue
		}
		if !strings.Contains(err.Error(), "must be SemVer") {
			t.Errorf("parseDependency(%q): error %q lacks SemVer hint", in, err)
		}
	}

	if _, err := parseDependency("dev.steerspec.core@v1.0.0"); err == nil || !strings.Contains(err.Error(), "leading") {
		t.Errorf("expected leading-v hint, got %v", err)
	}
}

func TestParseDependencyEmptySource(t *testing.T) {
	_, err := parseDependency("dev.lib@1.0.0=  ")
	if err == nil || !strings.Contains(err.Error(), "source must not be empty") {
		t.Errorf("error = %v, want source must not be empty", err)
	}
}

func TestResolveSchemaTagErrors(t *testing.T) {
	origTag := latestReleaseTag
	t.Cleanup(func() { latestReleaseTag = origTag })
	latestReleaseTag = func(context.Context, remote.Ref, string) (string, error) {
		return "", fmt.Errorf("rate limited")
	}

	_, err := resolveSchemaTag(context.Background(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "pass --core-version to pin one") || !strings.Contains(err.Error(), "rate limited") {
		t.Errorf("latest lookup failure: error = %v", err)
	}
	_, err = resolveSchemaTag(context.Background(), "", []entity.RealmDep{{RealmID: coreRealmID, Version: "one"}})
	if err == nil {
		t.Error("a core dependency without a SemVer version: want an error, got none")
	}

	// A nil context is taken for context.Background().
	var noCtx context.Context
	if tag, err := resolveSchemaTag(noCtx, "1.2.3", nil); err != nil || tag != "v1.2.3" {
		t.Errorf("explicit version with a nil context: got %q, %v", tag, err)
	}
}

func TestFetchSchemaErrors(t *testing.T) {
	t.Run("transport error", func(t *testing.T) {
		original := schemaBaseURL
		t.Cleanup(func() { schemaBaseURL = original })
		schemaBaseURL = "http://[::1"
		t.Setenv(envSchemaCache, t.TempDir())
		err := fetchSchema(t.TempDir(), "v1.0.0", schemaFiles[0].local)
		if err == nil || !strings.Contains(err.Error(), "fetching schema "+schemaFiles[0].local+"@v1.0.0") {
			t.Errorf("error = %v, want a fetch error", err)
		}
	})

	t.Run("truncated body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"$id"`))
		}))
		t.Cleanup(server.Close)
		original := schemaBaseURL
		t.Cleanup(func() { schemaBaseURL = original })
		schemaBaseURL = server.URL
		t.Setenv(envSchemaCache, t.TempDir())
		dir := t.TempDir()
		err := fetchSchema(dir, "v1.0.0", schemaFiles[0].local)
		if err == nil || !strings.Contains(err.Error(), "fetching schema "+schemaFiles[0].local+"@v1.0.0: reading the response") {
			t.Errorf("error = %v, want a read error", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, schemaFiles[0].local)); statErr == nil {
			t.Error("a truncated schema was written")
		}
	})
}

// TestRealmInitFilesystemErrors covers a --dir that can't hold the realm.
func TestRealmInitFilesystemErrors(t *testing.T) {
	setupSchemaServer(t)

	t.Run("under a regular file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", filepath.Join(file, "rules"), "--id", "dev.test.spec", "--core-version", "1.0.0")
		if err == nil || !strings.Contains(err.Error(), "creating directory") {
			t.Fatalf("error = %v, want creating directory", err)
		}
	})

	t.Run("_schema is a file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "_schema"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", dir, "--id", "dev.test.spec", "--core-version", "1.0.0")
		if err == nil || !strings.Contains(err.Error(), "creating _schema/") {
			t.Fatalf("error = %v, want creating _schema/", err)
		}
	})

	t.Run("realm.json is a directory, with --force", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "realm.json"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", dir, "--id", "dev.test.spec", "--core-version", "1.0.0", "--force")
		if err == nil || !strings.Contains(err.Error(), "writing realm.json") {
			t.Fatalf("error = %v, want writing realm.json", err)
		}
	})
}

func TestRealmInitRejectsNonSemVerDependency(t *testing.T) {
	setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "rules")

	_, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init",
		"--dir", target, "--id", "dev.test.spec",
		"--dependency", "dev.steerspec.core@latest",
	)
	if err == nil {
		t.Fatal("expected error for non-SemVer dependency version")
	}
	if _, statErr := os.Stat(filepath.Join(target, "realm.json")); statErr == nil {
		t.Error("realm.json must not be written when validation fails")
	}
}

// TestRealmInitForceReplacesLink replaces a realm.json that is a symbolic link
// with a regular file, and leaves the link's target alone.
func TestRealmInitForceReplacesLink(t *testing.T) {
	setupSchemaServer(t)
	target := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(target, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "realm.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if _, err := testutil.ExecuteCommand(NewRootCmd(), "realm", "init", "--dir", dir, "--id", "com.test.force", "--force"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if isLink, err := isLinkPath(link); err != nil || isLink {
		t.Errorf("realm.json is still a link (err %v)", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "{}" {
		t.Errorf("the link's target was written: %q (err %v)", data, err)
	}
}
